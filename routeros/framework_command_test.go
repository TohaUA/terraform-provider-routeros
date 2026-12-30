package routeros

import (
	"errors"
	"maps"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

type failingClient struct {
	*recorder726
	fail bool
}

func (c *failingClient) SendRequest(method crudMethod, url *URL, item MikrotikItem, result interface{}) error {
	if c.fail {
		return errors.New("rejected by the test")
	}
	return c.recorder726.SendRequest(method, url, item, result)
}

// reportedValues has a value for each read-only attribute. The values of two rounds differ.
func reportedValues(r *schema.Resource, round int) MikrotikItem {
	row := MikrotikItem{}
	for name, s := range r.Schema {
		if !s.ReadOnly() || strings.HasPrefix(name, "___") || name == "id" || name == "result_json" {
			continue
		}
		switch {
		case name == "dynamic" || name == "dhcp": // the provider does not manage such an entry
			row[name] = "false"
		case s.Type == schema.TypeBool:
			row[wireName(r.Schema, name)] = []string{"false", "true"}[round]
		default:
			row[wireName(r.Schema, name)] = []string{"11", "22"}[round]
		}
	}
	return row
}

func withAttribute(object cty.Value, name string, value cty.Value) cty.Value {
	attributes := object.AsValueMap()
	attributes[name] = value
	return cty.ObjectVal(attributes)
}

func sameReadOnly(t *testing.T, at string, sdk, framework *life) {
	t.Helper()
	for name, s := range sdk.r.Schema {
		if a, b := framework.state.GetAttr(name), sdk.state.GetAttr(name); s.ReadOnly() && !a.RawEquals(b) {
			t.Errorf("%s: %s is %#v, SDK %#v", at, name, a, b)
		}
	}
}

// A command that runs again has another result, and no read ever corrects the state.
func TestCommandsSaveTheResultOfEachRun(t *testing.T) {
	testClearProviderEnv(t)
	commands := 0
	for name, declared := range NewProvider().ResourcesMap {
		if declared.Schema["result_json"] == nil {
			continue
		}
		commands++
		for _, transport := range testNames {
			t.Run(name+"/"+transport, func(t *testing.T) {
				lives := []*life{newLife(t, name, transport, false), newLife(t, name, transport, true)}
				clients := []*failingClient{{recorder726: device726()}, {recorder726: device726()}}
				for _, c := range clients {
					c.transport = lives[0].server.provider.Meta().(Client).GetTransport()
				}
				arguments := map[string]cty.Value{}
				for attribute, s := range declared.Schema {
					if s.Required {
						arguments[attribute], _, _ = samples(s, s.AttributeType())
					}
				}
				var last MikrotikItem // the reply of the last run that worked
				run := func(at, action string, round int, fail bool, more map[string]cty.Value) {
					t.Helper()
					for i, l := range lives {
						l.server.provider.SetMeta(clients[i])
						clients[i].rows, clients[i].fail, clients[i].writes = []MikrotikItem{reportedValues(l.r, round)}, fail, nil
						all := maps.Clone(arguments)
						maps.Copy(all, more)
						config := l.config(all)
						got, planned, private, err := l.plan(config)
						if err != nil || got != action {
							t.Fatalf("%s: framework %v plans %s, error %v, want %s", at, i == 1, got, err, action)
						}
						if action == "nothing" {
							continue
						}
						if result := planned.GetAttr("result_json"); i == 1 && result.IsKnown() {
							t.Errorf("%s: the plan promises the result %#v", at, result)
						}
						if err := l.apply(planned, private, config); (err != nil) != fail {
							t.Fatalf("%s: framework %v: error %v", at, i == 1, err)
						}
						if !fail && len(clients[i].writes) != 1 {
							t.Errorf("%s: framework %v ran the command %d times", at, i == 1, len(clients[i].writes))
						}
					}
					if action != "nothing" && !fail {
						last = reportedValues(declared, round)
					}
					for attribute, s := range declared.Schema {
						// SDKv2 keeps the first set for ever, because it saves the planned one. The Framework saves the reply.
						if s.ReadOnly() && s.Type == schema.TypeSet {
							lives[0].state = withAttribute(lives[0].state, attribute, textSet(last[wireName(declared.Schema, attribute)]))
						}
					}
					sameReadOnly(t, at, lives[0], lives[1])
					if a, b := lives[1].state.GetAttr("triggers"), lives[0].state.GetAttr("triggers"); !a.RawEquals(b) {
						t.Errorf("%s: triggers is %#v, SDK %#v", at, a, b)
					}
				}
				triggers := func(value string) map[string]cty.Value {
					return map[string]cty.Value{"triggers": stringMap(map[string]string{"run": value})}
				}
				run("create", "create", 0, false, triggers("1"))
				run("no change", "nothing", 1, false, triggers("1"))
				own := lives[1].state
				lives[1].state = lives[0].state
				run("the state of the SDK", "nothing", 1, false, triggers("1"))
				lives[1].state = own
				run("an empty argument", "nothing", 1, false, map[string]cty.Value{"triggers": triggers("1")["triggers"], "arguments": cty.MapValEmpty(cty.String)})
				unknown := maps.Clone(arguments)
				unknown["triggers"] = cty.UnknownVal(cty.Map(cty.String))
				if action, planned, _, err := lives[1].plan(lives[1].config(unknown)); err != nil || action != "update" || planned.GetAttr("result_json").IsKnown() {
					t.Errorf("an unknown trigger: %s, result %#v, error %v", action, planned.GetAttr("result_json"), err)
				}
				run("again", "update", 1, false, triggers("2"))
				run("failed", "update", 0, true, triggers("3"))

				for _, attribute := range slices.Sorted(maps.Keys(declared.Schema)) {
					s := declared.Schema[attribute]
					if s.ReadOnly() || strings.HasPrefix(attribute, "___") {
						continue
					}
					l, config := lives[1], maps.Clone(arguments)
					config["triggers"] = triggers("3")["triggers"]
					a, b, _ := samples(s, s.AttributeType())
					if config[attribute] = a; s.Required {
						config[attribute] = b
					}
					action, planned, _, err := l.plan(l.config(config))
					if err != nil && strings.Contains(err.Error(), "configured twice") {
						continue
					}
					if err != nil || action != "update" || planned.GetAttr("result_json").IsKnown() {
						t.Errorf("a change of %s: %s, result %#v, error %v", attribute, action, planned.GetAttr("result_json"), err)
					}
				}
			})
		}
	}
	if commands == 0 {
		t.Error("no command")
	}
}

// The router of the tests refuses or does not need an update of these.
var noReadOnlyChange = []string{
	"routeros_interface_ethernet", "routeros_ip_hotspot_service_port", "routeros_ip_ssh_known_hosts",
	"routeros_system_certificate_acme",
}

// An update can change what the router reports. The Framework may show it one read later, but not never.
func TestReadOnlyAttributesSettle(t *testing.T) {
	testClearProviderEnv(t)
	stale := schema.Stale
	schema.Stale = nil // that is what happens here
	defer func() { schema.Stale = stale }()
	p := NewProvider()
	for _, name := range everything(p).resources {
		if isCommand(p.ResourcesMap[name]) || slices.Contains(notInLifeTest, name) ||
			maps.Equal(reportedValues(p.ResourcesMap[name], 0), reportedValues(p.ResourcesMap[name], 1)) {
			continue
		}
		t.Run(name, func(t *testing.T) {
			changes := 0
			for seed := 0; seed < 40 && (seed < 4 || changes == 0); seed++ {
				lives := []*life{newLife(t, name, testNames[seed%2], false), newLife(t, name, testNames[seed%2], true)}
				if seed/2%2 == 1 {
					lives[0].resetRemoved()
					lives[1].resetRemoved()
				}
				random := rand.New(rand.NewSource(int64(seed)))
				config := randomConfig(random, lives[0].r, cty.NilVal)
				changed := randomConfig(random, lives[0].r, config)
				done, before := 0, cty.NilVal
				for _, l := range lives {
					for round, c := range []cty.Value{config, changed} {
						l.router.always, l.router.sets = reportedValues(l.r, round), nil
						for attribute, s := range l.r.Schema { // a default of the router
							if s.Optional && s.Computed && s.Type == schema.TypeString {
								l.router.always[wireName(l.r.Schema, attribute)] = "11"
							}
						}
						if err := l.read(); err != nil {
							break
						}
						action, planned, private, err := l.plan(c)
						if err != nil || action != []string{"create", "update"}[round] || l.apply(planned, private, c) != nil {
							break
						}
						applied := l.state
						if round == 0 && before == cty.NilVal {
							before = l.state
						}
						if l.read() == nil && !l.state.IsNull() {
							done += round
							for attribute, s := range l.r.Schema {
								a, b := applied.GetAttr(attribute), l.state.GetAttr(attribute)
								if s.ReadOnly() && !planned.GetAttr(attribute).IsKnown() && !a.RawEquals(b) {
									t.Errorf("%s: %s is %#v after the %s, %#v after a read", name, attribute, a, action, b)
								}
							}
						}
					}
				}
				if done == 2 {
					sameReadOnly(t, name, lives[0], lives[1])
					if a, b := lives[1].router.sets, lives[0].router.sets; !reflect.DeepEqual(a, b) {
						t.Errorf("%s: sent %v, SDK %v", name, a, b)
					}
					for attribute := range lives[0].r.Schema {
						if row := reportedValues(lives[0].r, 1); row[wireName(lives[0].r.Schema, attribute)] != "" && !before.GetAttr(attribute).RawEquals(lives[0].state.GetAttr(attribute)) {
							changes++
						}
					}
				}
			}
			if known := slices.Contains(noReadOnlyChange, name); changes == 0 != known && !t.Failed() {
				t.Errorf("%d changed attributes, in noReadOnlyChange: %v", changes, known)
			}
		})
	}
}
