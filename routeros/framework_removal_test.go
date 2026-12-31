package routeros

import (
	"errors"
	"fmt"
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

// removalDiffers has a reason for each attribute whose removal leaves another value on the router than with SDKv2:
// "resource attribute" or "resource block.attribute".
var removalDiffers = map[string]string{
	"routeros_interface_ethernet_switch_rule mirror_ports":  "SDKv2 plans the removal and sends the old value again",
	"routeros_interface_ethernet_switch_rule new_dst_ports": "the same; the switch drops the packets for an empty value, so the resource must leave the property out when it moves",
}

// removalNotReached are resources, or "resource attribute", that the router of the tests cannot create or update like this:
// it has no commands for certificates, and no other rule for the anchor.
var removalNotReached = []string{"routeros_system_certificate", "routeros_system_certificate_acme", "routeros_routing_rule place_before"}

// errReplaced says that nothing was sent, because the plan replaces the object.
var errReplaced = errors.New("a replacement")

// start forgets the object, so that one server can serve many lives.
func (l *life) start() {
	l.state, l.private = cty.NullVal(l.r.ImpliedType()), nil
	l.router.rows, l.router.sets = map[string]MikrotikItem{"*1": {".id": "*1", "name": "7", "default-name": "7", "interface-type": "Atheros AR9300"}}, nil
	if _, ok := rowSelectors[resourceMenu(l.r)]; ok {
		l.twoRows()
	}
}

func (l *life) step(config cty.Value) error {
	if err := l.read(); err != nil {
		return err
	}
	action, planned, private, err := l.plan(config)
	if err != nil || action == "nothing" {
		return err
	}
	if action == "replace" {
		return errReplaced
	}
	return l.apply(planned, private, config)
}

// toRemove returns the values to remove. One value of a bool can be the default, so that a missing reset would not show.
func toRemove(s *schema.Schema) []cty.Value {
	a, b, _ := samples(s, s.AttributeType())
	if s.Type == schema.TypeBool {
		return []cty.Value{a, b}
	}
	return []cty.Value{a}
}

// removals returns the configurations with and without each optional attribute, also of the blocks.
func removals(r *schema.Resource) map[string][][2]map[string]cty.Value {
	required := func(s map[string]*schema.Schema) map[string]cty.Value {
		values := map[string]cty.Value{}
		for name, attribute := range s {
			values[name] = cty.NullVal(attribute.AttributeType())
			if attribute.Required {
				values[name], _, _ = samples(attribute, attribute.AttributeType())
			}
		}
		return values
	}
	with := func(values map[string]cty.Value, name string, value cty.Value) map[string]cty.Value {
		all := maps.Clone(values)
		all[name] = value
		return all
	}
	cases := map[string][][2]map[string]cty.Value{}
	base := required(r.Schema)
	for name, s := range r.Schema {
		if !s.Optional || strings.HasPrefix(name, "___") {
			continue
		}
		for _, value := range toRemove(s) {
			cases[name] = append(cases[name], [2]map[string]cty.Value{with(base, name, value), base})
		}
		block, ok := s.Elem.(*schema.Resource)
		if !ok {
			continue
		}
		inside := required(block.Schema)
		list := func(values map[string]cty.Value) cty.Value {
			if s.Type == schema.TypeSet {
				return cty.SetVal([]cty.Value{cty.ObjectVal(values)})
			}
			return cty.ListVal([]cty.Value{cty.ObjectVal(values)})
		}
		for nestedName, nested := range block.Schema {
			if !nested.Optional {
				continue
			}
			for _, value := range toRemove(nested) {
				key := name + "." + nestedName
				cases[key] = append(cases[key], [2]map[string]cty.Value{with(base, name, list(with(inside, nestedName, value))), with(base, name, list(inside))})
			}
		}
	}
	return cases
}

// together removes all the attributes at once: first with their blocks, then only what is in the blocks.
func together(cases map[string][][2]map[string]cty.Value) (all [][2]map[string]cty.Value) {
	for value := range 2 {
		var before, base, inside map[string]cty.Value
		for key, configs := range cases {
			if !strings.Contains(key, ".") {
				base = configs[0][1]
			}
		}
		before, inside = maps.Clone(base), maps.Clone(base)
		for key, configs := range cases {
			name, _, isNested := strings.Cut(key, ".")
			config := configs[min(value, len(configs)-1)]
			if isNested {
				inside[name] = config[1][name]
			} else {
				before[name] = config[0][name]
			}
		}
		all = append(all, [2]map[string]cty.Value{before, base}, [2]map[string]cty.Value{before, inside})
	}
	return all
}

// The removal of an attribute from the configuration has to leave the same on the router with both libraries, or for a reason.
// All attributes of a resource go at once, and one by one only if that fails or differs. REMOVALS=each always does the latter.
func TestRemovalsAreTheSame(t *testing.T) {
	testClearProviderEnv(t)
	defer log.SetOutput(log.Writer())
	log.SetOutput(io.Discard) // SDKv2 writes so much that it takes most of the time

	var mu sync.Mutex
	found, reached, failed, compared := map[string]string{}, map[string]bool{}, map[string]error{}, 0
	var wait sync.WaitGroup
	free := make(chan struct{}, min(4, runtime.GOMAXPROCS(0))) // each provider needs memory
	p := NewProvider()
	for _, name := range everything(p).resources {
		if isCommand(p.ResourcesMap[name]) || slices.Contains(notInLifeTest, name) {
			continue
		}
		for _, transport := range testNames {
			for _, reset := range []bool{false, true} {
				wait.Add(1)
				free <- struct{}{}
				go func() {
					defer func() { <-free; wait.Done() }()
					compareRemovals(t, name, transport, reset, func(attribute, difference string, err error) {
						mu.Lock()
						defer mu.Unlock()
						at := name + " " + attribute
						if difference != "" {
							found[at] = fmt.Sprintf("%s, reset %v, %s", transport, reset, difference)
						}
						if err != nil {
							failed[at] = err
						}
						if reached[at] = reached[at] || err == nil; err == nil {
							compared++
						}
					})
				}()
			}
		}
	}
	wait.Wait()

	for _, at := range slices.Sorted(maps.Keys(found)) {
		if removalDiffers[at] == "" {
			t.Errorf("%s: %s", at, found[at])
		}
	}
	for at := range removalDiffers {
		if found[at] == "" {
			t.Errorf("%s is in removalDiffers, but the libraries do the same", at)
		}
	}
	if !reached["routeros_interface_bridge_port hw with disabled"] {
		t.Error("no removal together with a change that makes the value unknown is compared")
	}
	notReached, used := map[string]bool{}, map[string]bool{}
	for at, ok := range reached {
		if !ok {
			name, _, _ := strings.Cut(at, " ")
			used[at], used[name] = true, true
			if notReached[at] = true; !slices.Contains(removalNotReached, at) && !slices.Contains(removalNotReached, name) {
				t.Errorf("%s: its removal is not compared: %v", at, failed[at])
			}
		} else if failed[at] != nil {
			t.Logf("%s: not compared for each value, transport and reset: %v", at, failed[at])
		}
	}
	for _, at := range removalNotReached {
		if !used[at] {
			t.Errorf("%s is in removalNotReached, but its removal is compared", at)
		}
	}
	t.Logf("%d removals with each library, with those that replace the object, %d of %d attributes not reached", compared, len(notReached), len(reached))
}

func compareRemovals(t *testing.T, name, transport string, reset bool, report func(attribute, difference string, err error)) {
	lives := []*life{newLife(t, name, transport, false), newLife(t, name, transport, true)}
	if reset {
		lives[0].resetRemoved()
		lives[1].resetRemoved()
	}
	if name == "routeros_interface_bridge_port" { // an attribute that both libraries can reset, so the loop below has a case
		for _, l := range lives {
			hw := *l.r.Schema["hw"]
			hw.ComputedWhen = []string{"disabled"}
			l.r.Schema["hw"] = &hw
		}
	}
	selector := rowSelectors[resourceMenu(lives[0].r)]
	rows := []string{""}
	if selector != "" {
		rows = []string{"a", "b"} // the removal alone, and together with a change to the other row
	}
	compare := func(config [2]map[string]cty.Value) (difference string, err error) {
		for _, row := range rows {
			var errs [2]error
			for i, l := range lives {
				l.start()
				before, after := l.config(config[0]), l.config(config[1])
				if selector != "" {
					before, after = withAttribute(before, selector, cty.StringVal("a")), withAttribute(after, selector, cty.StringVal(row))
				}
				if errs[i] = l.step(before); errs[i] == nil {
					l.router.sets = nil
					errs[i] = l.step(after)
				}
			}
			switch sdk, framework := lives[0].router, lives[1].router; {
			case (errs[0] == nil) != (errs[1] == nil), (errs[0] == errReplaced) != (errs[1] == errReplaced):
				return fmt.Sprintf("SDK error %v, Framework %v", errs[0], errs[1]), errors.Join(errs[:]...)
			case errs[0] != nil:
				return "", errs[0]
			case !reflect.DeepEqual(sdk.rows, framework.rows):
				return fmt.Sprintf("row %q: %s", row, sentDifference(sdk.sets, framework.sets)), nil
			}
		}
		return "", nil
	}

	// A change that makes the removed value unknown must not hide its removal.
	for name, s := range lives[0].r.Schema {
		for _, trigger := range s.ComputedWhen {
			if !s.Optional {
				break
			}
			config := func(value cty.Value, changed bool) map[string]cty.Value {
				all := map[string]cty.Value{}
				for required, r := range lives[0].r.Schema {
					if r.Required {
						all[required], _, _ = samples(r, r.AttributeType())
					}
				}
				if value != cty.NilVal {
					all[name] = value
				}
				by := lives[0].r.Schema[trigger]
				if a, b, _ := samples(by, by.AttributeType()); changed {
					all[trigger] = b
				} else {
					all[trigger] = a
				}
				return all
			}
			for _, value := range toRemove(s) {
				difference, err := compare([2]map[string]cty.Value{config(value, false), config(cty.NilVal, true)})
				report(name+" with "+trigger, difference, err)
			}
		}
	}

	cases := removals(lives[0].r)
	if len(cases) != 0 && os.Getenv("REMOVALS") != "each" && !slices.ContainsFunc(together(cases), func(config [2]map[string]cty.Value) bool {
		difference, err := compare(config)
		return difference != "" || err != nil
	}) {
		for attribute := range cases {
			report(attribute, "", nil)
		}
		return
	}
	for attribute, configs := range cases {
		for _, config := range configs {
			difference, err := compare(config)
			if err == errReplaced && difference == "" { //nolint:errorlint // both libraries replace the object, so there is nothing to send
				err = nil
			}
			report(attribute, difference, err)
		}
	}
}

func sentDifference(sdk, framework []MikrotikItem) string {
	a, b := MikrotikItem{}, MikrotikItem{}
	for _, item := range sdk {
		maps.Copy(a, item)
	}
	for _, item := range framework {
		maps.Copy(b, item)
	}
	maps.DeleteFunc(a, func(name, value string) bool {
		other, ok := b[name]
		if ok && other == value {
			delete(b, name)
			return true
		}
		return false
	})
	return fmt.Sprintf("SDK sends %v, Framework %v", a, b)
}
