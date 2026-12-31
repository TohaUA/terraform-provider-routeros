package routeros

import (
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"maps"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/go-cty/cty"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

type failedCase struct {
	name          string // the attribute and what changes
	before, after map[string]cty.Value
}

// failedCases removes and changes each argument, also one element of it, and each argument of a block.
func failedCases(r *schema.Resource) (cases []failedCase) {
	base := map[string]cty.Value{}
	for name, s := range r.Schema {
		if s.Required {
			base[name], _, _ = samples(s, s.AttributeType())
		}
	}
	add := func(what, name string, before, after cty.Value) {
		c := failedCase{what, maps.Clone(base), maps.Clone(base)}
		c.before[name], c.after[name] = before, after
		if after == cty.NilVal {
			delete(c.after, name)
		}
		cases = append(cases, c)
	}
	for name, s := range r.Schema {
		if s.ReadOnly() || strings.HasPrefix(name, "___") {
			continue
		}
		a, b, _ := samples(s, s.AttributeType())
		if s.Optional {
			add(name+" removed", name, a, cty.NilVal)
			if s.Type == schema.TypeBool { // the default can be true
				add(name+" = false removed", name, b, cty.NilVal)
			}
			if s.Type == schema.TypeMap {
				add(name+" emptied", name, a, cty.MapValEmpty(a.Type().ElementType()))
			}
			add(name+" added", name, cty.NullVal(s.AttributeType()), a)
			if isConfigurableBlock(s) {
				_, _, none := samples(s, s.AttributeType())
				cases[len(cases)-1].before[name] = none
			}
		}
		add(name+" changed", name, a, b)
		switch block, isBlock := s.Elem.(*schema.Resource); {
		case s.Type == schema.TypeMap:
			add(name+" element removed", name, pickExtra(a, b, a, a), a)
		case isBlock:
			for nestedName, nested := range block.Schema {
				if !nested.Optional || nested.WriteOnly {
					continue
				}
				inside := a.AsValueSlice()[0].AsValueMap()
				inside[nestedName] = cty.NullVal(nested.AttributeType())
				list := cty.ListVal([]cty.Value{cty.ObjectVal(inside)})
				if s.Type == schema.TypeSet {
					list = cty.SetVal([]cty.Value{cty.ObjectVal(inside)})
				}
				add(name+"."+nestedName+" removed", name, a, list)
			}
		case s.Type == schema.TypeList:
			add(name+" element removed", name, cty.ListVal(append(a.AsValueSlice(), b.AsValueSlice()...)), a)
		case s.Type == schema.TypeSet:
			add(name+" element removed", name, cty.SetVal(append(a.AsValueSlice(), b.AsValueSlice()...)), a)
		}
	}
	return cases
}

// secondRejected happens only with the few resources that send more than one command.
const secondRejected = "second command rejected"

// failures are what can go wrong with an update.
var failures = map[string]func(router *unsetRouter){
	"rejected": func(router *unsetRouter) { router.reject = true },
	"no reply": func(router *unsetRouter) { router.lost = true },
	secondRejected: func(router *unsetRouter) {
		sets := 0
		router.hook = func(command string, _ map[string]string) (string, bool) {
			if command == "set" {
				sets++
			}
			return "failure: rejected by the test", command == "set" && sets > 1
		}
	},
}

// After a failed update the next one has to leave the same on the router with both libraries, also without a refresh. The Framework
// may do better: SDKv2 forgets a removed text, so without a refresh it stays on the router. This tries every fourth change,
// with one transport and setting. FAILED=each tries all of them, also with a refresh.
func TestFailedUpdatesAreTheSame(t *testing.T) {
	testClearProviderEnv(t)
	defer log.SetOutput(log.Writer())
	log.SetOutput(io.Discard)

	var mu sync.Mutex
	found, compared := map[string]string{}, map[string]int{}
	var wait sync.WaitGroup
	free := make(chan struct{}, min(4, runtime.GOMAXPROCS(0)))
	p := NewProvider()
	for _, name := range everything(p).resources {
		if isCommand(p.ResourcesMap[name]) || slices.Contains(notInLifeTest, name) || slices.Contains(noUpdateInLifeTest, name) {
			continue
		}
		for _, transport := range testNames {
			for _, reset := range []bool{false, true} {
				wait.Add(1)
				free <- struct{}{}
				go func() {
					defer func() { <-free; wait.Done() }()
					compareFailed(t, name, transport, reset, func(what, failure, difference string) {
						mu.Lock()
						defer mu.Unlock()
						compared[failure]++
						if at := name + " " + what; difference != "" && found[at] == "" {
							found[at] = fmt.Sprintf("%s, reset %v, %s, %s", transport, reset, failure, difference)
						}
					})
				}()
			}
		}
	}
	wait.Wait()

	for _, at := range slices.Sorted(maps.Keys(found)) {
		t.Errorf("%s: %s", at, found[at])
	}
	for failure := range failures {
		if compared[failure] == 0 && failure != secondRejected {
			t.Errorf("no update is compared for: %s", failure)
		}
	}
	t.Logf("compared %v", compared)
}

func compareFailed(t *testing.T, name, transport string, reset bool, report func(what, failure, difference string)) {
	lives := []*life{newLife(t, name, transport, false), newLife(t, name, transport, true)}
	if reset {
		lives[0].resetRemoved()
		lives[1].resetRemoved()
	}
	each := os.Getenv("FAILED") == "each"
	turn := func(name string, combination uint32) bool {
		hash := fnv.New32a()
		_, _ = hash.Write([]byte(lives[0].name + name))
		return each || hash.Sum32()%16 == combination
	}
	combination := uint32(slices.Index(testNames, transport)) * 2
	if reset {
		combination++
	}
	for _, c := range failedCases(lives[0].r) {
		if !turn(c.name, combination) {
			continue
		}
		// SDKv2 plans an update of some resources each time, so there a retry shows nothing.
		always, wanted := false, map[string]MikrotikItem{}
		for i, l := range lives {
			if l.start(); l.step(l.failedConfig(c.before)) != nil || l.read() != nil {
				continue
			}
			action, _, _, err := l.plan(l.failedConfig(c.before))
			always = always || i == 0 && err == nil && action != "nothing"
			if l.step(l.failedConfig(c.after)) == nil {
				wanted = l.router.rows
			}
		}
		if always {
			continue
		}
		for failure, fail := range failures {
			if failure == secondRejected && !each {
				continue
			}
			for _, refresh := range []bool{false, true} {
				if refresh && !each {
					continue
				}
				var errs [2]error
				for i, l := range lives {
					l.start()
					errs[i] = l.failedLife(l.failedConfig(c.before), l.failedConfig(c.after), fail, refresh)
				}
				at := fmt.Sprintf("%s, refresh %v", failure, refresh)
				if errs[0] == nil && errors.Is(errs[1], errNoFailure) { // SDKv2 can plan an update that changes nothing
					errs[1] = nil
				}
				switch sdk, framework := lives[0].router, lives[1].router; {
				case (errs[0] == nil) != (errs[1] == nil):
					report(c.name, failure, fmt.Sprintf("%s: SDK error %v, Framework %v", at, errs[0], errs[1]))
				case errs[0] == nil && !reflect.DeepEqual(sdk.rows, framework.rows) && !reflect.DeepEqual(framework.rows, wanted):
					report(c.name, failure, at+": the last update of "+sentDifference(sdk.sets, framework.sets))
				case errs[0] == nil:
					report(c.name, failure, "")
				}
			}
		}
	}
}

func (l *life) failedConfig(arguments map[string]cty.Value) cty.Value {
	config := l.config(arguments)
	if selector := rowSelectors[resourceMenu(l.r)]; selector != "" {
		return withAttribute(config, selector, cty.StringVal("a"))
	}
	return config
}

var errNoFailure = errors.New("the update did not fail")

// failedLife makes the update fail, and tries it again.
func (l *life) failedLife(before, after cty.Value, fail func(*unsetRouter), refresh bool) error {
	if err := l.step(before); err != nil {
		return err
	}
	if err := l.read(); err != nil {
		return err
	}
	action, planned, private, err := l.plan(after)
	if err != nil {
		return err
	}
	if action != "update" {
		return errNoFailure
	}
	fail(l.router)
	err = l.apply(planned, private, after)
	l.router.reject, l.router.lost, l.router.hook = false, false, nil
	if err == nil {
		return errNoFailure
	}
	l.router.sets = nil
	if refresh {
		return l.step(after)
	}
	if action, planned, private, err = l.plan(after); err != nil || action == "nothing" {
		return err
	}
	if action == "replace" {
		return errReplaced
	}
	return l.apply(planned, private, after)
}

// The router refuses the removal, so the old value is still there. Without a refresh the next plan has to remove it again.
func TestRefusedRemovalStaysInTheState(t *testing.T) {
	testClearProviderEnv(t)
	channel := func(keys ...string) cty.Value {
		elements := map[string]cty.Value{}
		for _, key := range keys {
			elements[key] = cty.StringVal("7")
		}
		return cty.MapVal(elements)
	}
	for what, tc := range map[string]struct {
		attribute     string
		before, after cty.Value
		sdkForgets    bool
	}{
		"an element of a map": {"channel", channel("band", "frequency"), channel("band"), false},
		"a map":               {"channel", channel("band"), cty.NullVal(cty.Map(cty.String)), false},
		"a number":            {"max_clients", cty.NumberIntVal(7), cty.NullVal(cty.Number), false},
		"a bool":              {"hide_ssid", cty.True, cty.NullVal(cty.Bool), false},
		"all of a map":        {"channel", channel("band"), cty.MapValEmpty(cty.String), false},
		"a text":              {"comment", cty.StringVal("7"), cty.NullVal(cty.String), true},
	} {
		for _, transport := range testNames {
			for _, framework := range []bool{false, true} {
				if tc.sdkForgets && !framework {
					continue
				}
				t.Run(fmt.Sprintf("%s/%s/framework=%t", what, transport, framework), func(t *testing.T) {
					l := newLife(t, "routeros_wifi_configuration", transport, framework)
					config := func(value cty.Value) cty.Value {
						return l.config(map[string]cty.Value{"name": cty.StringVal("a"), tc.attribute: value})
					}
					l.start()
					if err := l.failedLife(config(tc.before), config(tc.after), failures["rejected"], false); err != nil {
						t.Fatal(err)
					}
					if len(l.router.sets) != 1 {
						t.Errorf("the next apply sent %d updates, want 1", len(l.router.sets))
					}
					if action, _, _, err := l.plan(config(tc.after)); err != nil || action != "nothing" {
						t.Errorf("the plan after it: %s, %v", action, err)
					}
				})
			}
		}
	}
}
