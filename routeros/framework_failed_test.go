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
	for _, name := range slices.Sorted(maps.Keys(r.Schema)) {
		s := r.Schema[name]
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
			for _, nestedName := range slices.Sorted(maps.Keys(block.Schema)) {
				nested := block.Schema[nestedName]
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

// failures are what can go wrong with an update.
var failures = map[string]func(router *unsetRouter){
	"rejected": func(router *unsetRouter) { router.reject = true },
	"no reply": func(router *unsetRouter) { router.lost = true },
}

// After a failed update the next one has to leave the same on the router with both libraries, also without a refresh. The Framework
// may do better: SDKv2 forgets a removed text, so without a refresh it stays on the router. This tries every fourth change,
// with one transport and setting. FAILED=each tries all of them, also with a refresh, which
// needs SDK=live.
func TestFailedUpdatesAreTheSame(t *testing.T) {
	testClearProviderEnv(t)
	defer log.SetOutput(log.Writer())
	log.SetOutput(io.Discard)
	if os.Getenv("FAILED") == "each" && sdkMode != "live" {
		t.Fatal("FAILED=each needs SDK=live")
	}

	var mu sync.Mutex
	found, compared := map[string]string{}, map[string]int{}
	var wait sync.WaitGroup
	free := make(chan struct{}, min(4, runtime.GOMAXPROCS(0)))
	p := comparedProvider()
	for _, name := range comparedResources(p) {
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
		if !sdkIsPart && compared[failure] == 0 {
			t.Errorf("no update is compared for: %s", failure)
		}
	}
	t.Logf("compared %v", compared)
}

type failedInput struct {
	Change    string         `json:"change"`
	Transport string         `json:"transport"`
	Reset     bool           `json:"reset"`
	Before    recordedObject `json:"before"`
	After     recordedObject `json:"after"`
}

type failedOutput struct {
	// SDKv2 plans an update of some resources each time, so there a retry shows nothing.
	Always bool                     `json:"always,omitempty"`
	After  map[string]removalOutput `json:"after,omitempty"` // by the failure
}

func compareFailed(t *testing.T, name, transport string, reset bool, report func(what, failure, difference string)) {
	each := os.Getenv("FAILED") == "each"
	start := func(framework bool) *life {
		l := newComparedLife(t, name, transport, framework)
		if reset {
			l.resetRemoved()
		}
		return l
	}
	inputs := func(r *schema.Resource, run func(failedCase)) {
		combination := uint32(slices.Index(testNames, transport)) * 2
		if reset {
			combination++
		}
		for _, c := range failedCases(r) {
			hash := fnv.New32a()
			_, _ = hash.Write([]byte(name + c.name))
			if each || hash.Sum32()%16 == combination {
				run(c)
			}
		}
	}
	// first makes the change without a failure.
	first := func(l *life, before, after cty.Value) (always bool, wanted map[string]MikrotikItem) {
		if l.start(); l.step(before) != nil || l.read() != nil {
			return false, nil
		}
		action, _, _, err := l.plan(before)
		if l.step(after) == nil {
			wanted = l.router.rows
		}
		return err == nil && action != "nothing", wanted
	}
	afterFailures := func(l *life, before, after cty.Value) map[string]removalOutput {
		results := map[string]removalOutput{}
		for failure, fail := range failures {
			for _, refresh := range []bool{false, true} {
				if refresh && !each {
					continue
				}
				l.start()
				err := l.failedLife(before, after, fail, refresh)
				results[fmt.Sprintf("%s, refresh %v", failure, refresh)] = removalOutput{errorText(err), l.router.sets, l.router.rows}
			}
		}
		return results
	}

	l := start(true)
	sdk := sync.OnceValue(func() *life { return start(false) })
	cases := sdkCases(t, fmt.Sprintf("failed updates %s, reset %v", transport, reset), name, func(in failedInput) (out failedOutput) {
		l := sdk()
		before, after := argumentsOf(t, l.name, l.r, in.Before), argumentsOf(t, l.name, l.r, in.After)
		if out.Always, _ = first(l, before, after); !out.Always {
			out.After = afterFailures(l, before, after)
		}
		return out
	}, func(run func(failedInput) failedOutput) {
		recorded := l.asRecorded()
		inputs(recorded.r, func(c failedCase) {
			run(failedInput{c.name, transport, reset, toRecord(recorded.failedConfig(c.before)), toRecord(recorded.failedConfig(c.after))})
		})
	})

	for _, c := range cases {
		if c.Out.Always {
			continue
		}
		before, after := argumentsOf(t, l.name, l.r, c.In.Before), argumentsOf(t, l.name, l.r, c.In.After)
		_, wanted := first(l, before, after)
		wanted, _ = l.withoutNew(wanted, nil)
		for at, got := range afterFailures(l, before, after) {
			failure, _, _ := strings.Cut(at, ",")
			got.Rows, got.Sets = l.withoutNew(got.Rows, got.Sets)
			want, ok := c.Out.After[at]
			if !ok {
				report(c.In.Change, failure, at+": the record of SDKv2 has no result for it")
				continue
			}
			if want.Error == "" && got.Error == errNoFailure.Error() { // SDKv2 can plan an update that changes nothing
				got.Error = ""
			}
			switch {
			case (want.Error == "") != (got.Error == ""):
				report(c.In.Change, failure, fmt.Sprintf("%s: SDK error %q, Framework %q", at, want.Error, got.Error))
			case want.Error == "" && !reflect.DeepEqual(want.Rows, got.Rows) && !reflect.DeepEqual(got.Rows, wanted):
				report(c.In.Change, failure, at+": the last update of "+sentDifference(want.Sets, got.Sets))
			case want.Error == "":
				report(c.In.Change, failure, "")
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

// errNotRefused reads the same in the record, and says that there was an update.
var errNotRefused = errors.New(errNoFailure.Error())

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
	l.router.reject, l.router.lost = false, false
	if err == nil {
		return errNotRefused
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

// The update to another entry fails, so the next one has to make it. The state must not have the ID of one entry and the name of
// the other.
func TestRefusedChangeOfTheRowIsTriedAgain(t *testing.T) {
	testClearProviderEnv(t)
	for name, r := range NewProvider().ResourcesMap {
		selector, ok := rowSelectors[resourceMenu(r)]
		if !ok {
			continue
		}
		for _, transport := range testNames {
			for _, framework := range []bool{false, true} {
				for failure, fail := range failures {
					for _, refresh := range []bool{false, true} {
						t.Run(fmt.Sprintf("%s/%s/framework=%t/%s/refresh=%t", name, transport, framework, failure, refresh), func(t *testing.T) {
							l := newLife(t, name, transport, framework)
							l.twoRows()
							for _, row := range l.router.rows {
								delete(row, "numbers") // only a command has it, and it names the entry
							}
							l.router.hook = func(_ string, args map[string]string) (string, bool) {
								for id, row := range l.router.rows {
									if args["numbers"] == row[KeyName] {
										args[".id"] = id
										delete(args, "numbers")
									}
								}
								return "", false
							}
							arguments := map[string]cty.Value{}
							for attribute, s := range l.r.Schema {
								if s.Required {
									arguments[attribute], _, _ = samples(s, s.AttributeType())
								}
							}
							config := func(row string) cty.Value {
								arguments[selector] = cty.StringVal(row)
								return l.config(arguments)
							}
							if err := l.failedLife(config("a"), config("b"), fail, refresh); err != nil {
								t.Fatal(err)
							}
							if id := l.state.GetAttr("id"); !id.RawEquals(cty.StringVal("*2")) {
								t.Errorf("the state has the entry %#v, want *2", id)
							}
							if len(l.router.sets) != 1 || l.router.sets[0][".id"] != "*2" {
								t.Errorf("the next apply sent %v, want one update of *2", l.router.sets)
							}
							// SDKv2 plans an update of some of these each time, also if nothing has failed.
							if action, _, _, err := l.plan(config("b")); framework && (err != nil || action != "nothing") {
								t.Errorf("the plan after it: %s, %v", action, err)
							}
						})
					}
				}
			}
		}
	}
}
