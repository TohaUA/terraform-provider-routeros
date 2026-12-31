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
// "resource attribute", "resource block.attribute" or "resource all attributes".
var removalDiffers = map[string]string{
	// ipsec_secret has no reset, so it stays, and the reset sets allow_fast_path = true. The update function refuses the two
	// together. With SDKv2 it does not see the reset, and sends them.
	"routeros_interface_ipip " + allAttributes: "the reset of allow_fast_path with an ipsec_secret that stays is refused",

	"routeros_system_user_group " + allAttributes: "SDKv2 takes the policies from the group as soon as something else changes too",
	// RouterOS switches add-mac-cookie on again when it gets a timeout.
	"routeros_ip_hotspot_user_profile " + allAttributes: "the timeout is not sent together with add_mac_cookie = false",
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

// The removal of an attribute from the configuration has to leave the same on the router as with SDKv2, or differ for a reason.
// All attributes of a resource go at once, and one by one only if that fails or differs. REMOVALS=each always does the latter. The
// record has both.
func TestRemovalsAreTheSame(t *testing.T) {
	testClearProviderEnv(t)
	defer log.SetOutput(log.Writer())
	log.SetOutput(io.Discard) // SDKv2 writes so much that it takes most of the time

	var mu sync.Mutex
	found, reached, failed, compared := map[string]string{}, map[string]bool{}, map[string]error{}, 0
	var wait sync.WaitGroup
	free := make(chan struct{}, min(4, runtime.GOMAXPROCS(0))) // each provider needs memory
	p := comparedProvider()
	for _, name := range comparedResources(p) {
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
			t.Errorf("%s is in removalDiffers, but its removal does the same as with SDKv2", at)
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
	t.Logf("%d removals, with those that replace the object, %d of %d attributes not reached", compared, len(notReached), len(reached))
}

type removalInput struct {
	Attribute string         `json:"attribute"` // allAttributes, or the one that is removed
	Before    recordedObject `json:"before"`
	After     recordedObject `json:"after"`
}

type removalOutput struct {
	Error string                  `json:"error,omitempty"`
	Sets  []MikrotikItem          `json:"sets,omitempty"`
	Rows  map[string]MikrotikItem `json:"rows"`
}

const allAttributes = "all attributes"

func removalLife(t *testing.T, name, transport string, reset bool) *life {
	l := newComparedLife(t, name, transport)
	if reset {
		l.resetRemoved()
	}
	if name == "routeros_interface_bridge_port" { // an attribute that can be reset, so withComputedWhen has a case
		hw := *l.r.Schema["hw"]
		hw.ComputedWhen = []string{"disabled"}
		l.r.Schema["hw"] = &hw
	}
	return l
}

func (l *life) remove(in removalInput) removalOutput {
	l.start()
	err := l.step(argumentsOf(l.t, l.name, l.r, in.Before))
	if err == nil {
		l.router.sets = nil
		err = l.step(argumentsOf(l.t, l.name, l.r, in.After))
	}
	return removalOutput{errorText(err), l.router.sets, l.router.rows}
}

// withComputedWhen removes an argument together with a change that makes it unknown, which must not hide the removal.
func (l *life) withComputedWhen(run func(attribute string, config [2]map[string]cty.Value)) {
	for _, name := range slices.Sorted(maps.Keys(l.r.Schema)) {
		s := l.r.Schema[name]
		for _, trigger := range s.ComputedWhen {
			if !s.Optional {
				break
			}
			config := func(value cty.Value, changed bool) map[string]cty.Value {
				all := map[string]cty.Value{}
				for required, r := range l.r.Schema {
					if r.Required {
						all[required], _, _ = samples(r, r.AttributeType())
					}
				}
				if value != cty.NilVal {
					all[name] = value
				}
				by := l.r.Schema[trigger]
				if a, b, _ := samples(by, by.AttributeType()); changed {
					all[trigger] = b
				} else {
					all[trigger] = a
				}
				return all
			}
			for _, value := range toRemove(s) {
				run(name+" with "+trigger, [2]map[string]cty.Value{config(value, false), config(cty.NilVal, true)})
			}
		}
	}
}

func compareRemovals(t *testing.T, name, transport string, reset bool, report func(attribute, difference string, err error)) {
	framework := removalLife(t, name, transport, reset)
	inputs := framework.asRecorded()
	attributes := removals(inputs.r)
	selector := rowSelectors[resourceMenu(framework.r)]
	cases := sdkCases(t, fmt.Sprintf("removals %s, reset %v", transport, reset), name,
		func(run func(removalInput) removalOutput) {
			rows := []string{""}
			if selector != "" {
				rows = []string{"a", "b"} // the removal alone, and together with a change to the other row
			}
			each := func(attribute string, config [2]map[string]cty.Value) {
				for _, row := range rows {
					before, after := inputs.config(config[0]), inputs.config(config[1])
					if selector != "" {
						before, after = withAttribute(before, selector, cty.StringVal("a")), withAttribute(after, selector, cty.StringVal(row))
					}
					run(removalInput{attribute, toRecord(before), toRecord(after)})
				}
			}
			inputs.withComputedWhen(each)
			if len(attributes) != 0 {
				for _, config := range together(attributes) {
					each(allAttributes, config)
				}
			}
			for _, attribute := range slices.Sorted(maps.Keys(attributes)) {
				for _, config := range attributes[attribute] {
					each(attribute, config)
				}
			}
		})

	compare := func(c sdkCase[removalInput, removalOutput]) (difference string, err error) {
		got := framework.remove(c.In)
		got.Rows, got.Sets = framework.withoutNew(got.Rows, got.Sets)
		replaced := errReplaced.Error()
		switch {
		case (c.Out.Error == "") != (got.Error == ""), (c.Out.Error == replaced) != (got.Error == replaced):
			return fmt.Sprintf("SDK error %q, Framework %q", c.Out.Error, got.Error), nil
		case c.Out.Error == replaced:
			return "", errReplaced
		case c.Out.Error != "":
			return "", errors.New(c.Out.Error)
		case !reflect.DeepEqual(c.Out.Rows, got.Rows):
			difference := sentDifference(c.Out.Sets, got.Sets)
			if selector != "" {
				difference = fmt.Sprintf("row %q: %s", c.In.After[selector], difference)
			}
			return difference, nil
		}
		return "", nil
	}
	alone := os.Getenv("REMOVALS") == "each"
	for _, c := range cases {
		if c.In.Attribute == allAttributes {
			difference, err := compare(c)
			if alone = alone || difference != "" || err != nil; difference != "" {
				report(allAttributes, difference, nil)
			}
		}
	}
	for _, c := range cases {
		if isAlone := !strings.Contains(c.In.Attribute, " with "); c.In.Attribute == allAttributes || isAlone && !alone {
			continue
		}
		difference, err := compare(c)
		if err == errReplaced { //nolint:errorlint // SDKv2 replaced the object too, so there is nothing to send
			err = nil
		}
		report(c.In.Attribute, difference, err)
	}
	if !alone {
		fresh := newAttributes(t, name, framework.r)
		for attribute := range attributes {
			if !slices.Contains(fresh, attribute) {
				report(attribute, "", nil)
			}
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
