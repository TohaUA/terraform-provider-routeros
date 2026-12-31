package routeros

import (
	"errors"
	"maps"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"sync"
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

func sameReadOnly(t *testing.T, at string, sdk cty.Value, framework *life) {
	t.Helper()
	fresh := newAttributes(t, framework.name, framework.r)
	for name, s := range framework.r.Schema {
		if a, b := framework.state.GetAttr(name), sdk.GetAttr(name); s.ReadOnly() && !a.RawEquals(b) && !slices.Contains(fresh, name) {
			t.Errorf("%s: %s is %#v, SDK %#v", at, name, a, b)
		}
	}
}

type commandInput struct {
	At     string         `json:"at"`
	Round  int            `json:"round"` // see reportedValues
	Fail   bool           `json:"fail,omitempty"`
	Config recordedObject `json:"config"`
}

type commandOutput struct {
	Action string         `json:"action"`
	Error  string         `json:"error,omitempty"`
	Writes int            `json:"writes"`
	State  recordedObject `json:"state"`
}

// command is the life of a command, whose router only answers.
type command struct {
	*life
	client  *failingClient
	planned cty.Value
}

func newCommand(t *testing.T, name, transport string, framework bool) *command {
	c := &command{life: newComparedLife(t, name, transport, framework), client: &failingClient{recorder726: device726()}}
	c.client.transport = c.server.provider.Meta().(Client).GetTransport()
	c.server.provider.SetMeta(c.client)
	return c
}

func (c *command) run(in commandInput) (out commandOutput) {
	c.client.rows, c.client.fail, c.client.writes = []MikrotikItem{reportedValues(recordedDeclaration(c.t, c.name, c.r), in.Round)}, in.Fail, nil
	config := argumentsOf(c.t, c.name, c.r, in.Config)
	action, planned, private, err := c.plan(config)
	if c.planned = planned; err == nil && action != "nothing" {
		err = c.apply(planned, private, config)
	}
	state := toRecord(c.state)
	if id, _ := state["id"].(string); strings.HasPrefix(id, "terraform-") {
		state["id"] = "terraform-1" // a generated ID, which has the time in it
	}
	return commandOutput{action, errorText(err), len(c.client.writes), state}
}

const ofSDKState = "the state of the SDK"

// A command that runs again has another result, and no read ever corrects the state.
func TestCommandsSaveTheResultOfEachRun(t *testing.T) {
	testClearProviderEnv(t)
	commands := 0
	for name, declared := range comparedProvider().ResourcesMap {
		if declared.Schema["result_json"] == nil || !isCompared(name) {
			continue
		}
		commands++
		for _, transport := range testNames {
			t.Run(name+"/"+transport, func(t *testing.T) {
				arguments := map[string]cty.Value{}
				for attribute, s := range declared.Schema {
					if s.Required {
						arguments[attribute], _, _ = samples(s, s.AttributeType())
					}
				}
				triggers := func(value string) map[string]cty.Value {
					return map[string]cty.Value{"triggers": stringMap(map[string]string{"run": value})}
				}
				framework := newCommand(t, name, transport, true)
				sdk := sync.OnceValue(func() *command { return newCommand(t, name, transport, false) })
				cases := sdkCases(t, "commands "+transport, name, func(in commandInput) commandOutput { return sdk().run(in) }, func(run func(commandInput) commandOutput) {
					recorded := framework.asRecorded()
					step := func(at string, round int, fail bool, more map[string]cty.Value) {
						all := maps.Clone(arguments)
						maps.DeleteFunc(all, func(attribute string, _ cty.Value) bool { return recorded.r.Schema[attribute] == nil })
						maps.Copy(all, more)
						run(commandInput{at, round, fail, toRecord(recorded.config(all))})
					}
					step("create", 0, false, triggers("1"))
					step("no change", 1, false, triggers("1"))
					step(ofSDKState, 1, false, triggers("1"))
					step("an empty argument", 1, false, map[string]cty.Value{"triggers": triggers("1")["triggers"], "arguments": cty.MapValEmpty(cty.String)})
					step("again", 1, false, triggers("2"))
					step("failed", 0, true, triggers("3"))
				})

				wanted := map[string]string{
					"create": "create", "no change": "nothing", ofSDKState: "nothing", "an empty argument": "nothing", "again": "update", "failed": "update",
				}
				l := framework.life
				var last MikrotikItem // the reply of the last run that worked
				before := cty.NullVal(l.r.ImpliedType())
				for _, c := range cases {
					own, at := l.state, c.In.At
					if at == ofSDKState {
						l.state = before
					}
					if at == "again" {
						unknown := maps.Clone(arguments)
						unknown["triggers"] = cty.UnknownVal(cty.Map(cty.String))
						if action, planned, _, err := l.plan(l.config(unknown)); err != nil || action != "update" || planned.GetAttr("result_json").IsKnown() {
							t.Errorf("an unknown trigger: %s, result %#v, error %v", action, planned.GetAttr("result_json"), err)
						}
					}
					for i, out := range []commandOutput{c.Out, framework.run(c.In)} {
						if out.Action != wanted[at] || (out.Error != "") != c.In.Fail {
							t.Fatalf("%s: framework %v plans %s, error %q, want %s", at, i == 1, out.Action, out.Error, wanted[at])
						}
						if writes := map[bool]int{true: 1}[out.Action != "nothing" && !c.In.Fail]; out.Writes != writes {
							t.Errorf("%s: framework %v ran the command %d times", at, i == 1, out.Writes)
						}
					}
					if wanted[at] != "nothing" {
						if result := framework.planned.GetAttr("result_json"); result.IsKnown() {
							t.Errorf("%s: the plan promises the result %#v", at, result)
						}
						if !c.In.Fail {
							last = reportedValues(declared, c.In.Round)
						}
					}
					state := stateOfRecord(t, l.name, l.r, c.Out.State)
					before = state
					for attribute, s := range declared.Schema {
						// SDKv2 keeps the first set for ever, because it saves the planned one. The Framework saves the reply.
						if s.ReadOnly() && s.Type == schema.TypeSet {
							state = withAttribute(state, attribute, textSet(last[wireName(declared.Schema, attribute)]))
						}
					}
					sameReadOnly(t, at, state, l)
					if a, b := l.state.GetAttr("triggers"), state.GetAttr("triggers"); !a.RawEquals(b) {
						t.Errorf("%s: triggers is %#v, SDK %#v", at, a, b)
					}
					if at == ofSDKState {
						l.state = own
					}
				}

				for _, attribute := range slices.Sorted(maps.Keys(declared.Schema)) {
					s := declared.Schema[attribute]
					if s.ReadOnly() || strings.HasPrefix(attribute, "___") {
						continue
					}
					config := maps.Clone(arguments)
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
	if commands == 0 && !sdkIsPart {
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
	p := comparedProvider()
	for _, name := range comparedResources(p) {
		if isCommand(p.ResourcesMap[name]) || slices.Contains(notInLifeTest, name) ||
			maps.Equal(reportedValues(recordedDeclaration(t, name, p.ResourcesMap[name]), 0), reportedValues(recordedDeclaration(t, name, p.ResourcesMap[name]), 1)) {
			continue
		}
		r := p.ResourcesMap[name]
		t.Run(name, func(t *testing.T) {
			sdkChanges := func(out readOnlyOutput) (changes int) {
				before, after := fromRecord(t, map[string]any(out.Created), r.ImpliedType()), fromRecord(t, map[string]any(out.Updated), r.ImpliedType())
				reported := reportedValues(r, 1)
				for attribute := range r.Schema {
					if reported[wireName(r.Schema, attribute)] != "" && !before.GetAttr(attribute).RawEquals(after.GetAttr(attribute)) {
						changes++
					}
				}
				return changes
			}
			cases := sdkCases(t, "read-only attributes", name, func(in lifeInput) readOnlyOutput {
				_, out := settle(t, name, in, false)
				return out
			}, func(run func(lifeInput) readOnlyOutput) {
				recorded := recordedDeclaration(t, name, r)
				for seed, changes := 0, 0; seed < 40 && (seed < 4 || changes == 0); seed++ {
					random := rand.New(rand.NewSource(int64(seed)))
					config := randomConfig(random, recorded, cty.NilVal)
					out := run(lifeInput{testNames[seed%2], seed/2%2 == 1, []recordedObject{toRecord(config), toRecord(randomConfig(random, recorded, config))}})
					if out.Updated != nil {
						changes += sdkChanges(out)
					}
				}
			})

			changes := 0
			for _, c := range cases {
				l, out := settle(t, name, c.In, true)
				if c.Out.Updated == nil || out.Updated == nil {
					continue
				}
				changes += sdkChanges(c.Out)
				sameReadOnly(t, name, fromRecord(t, map[string]any(c.Out.Updated), r.ImpliedType()), l)
				if _, sets := l.withoutNew(nil, out.Sets); !reflect.DeepEqual(sets, c.Out.Sets) {
					t.Errorf("%s: sent %v, SDK %v", name, sets, c.Out.Sets)
				}
			}
			if known := slices.Contains(noReadOnlyChange, name); changes == 0 != known && !t.Failed() {
				t.Errorf("%d changed attributes, in noReadOnlyChange: %v", changes, known)
			}
		})
	}
}

type readOnlyOutput struct {
	Created recordedObject `json:"created,omitempty"`
	Updated recordedObject `json:"updated,omitempty"` // missing if the update did not work
	Sets    []MikrotikItem `json:"sets,omitempty"`
}

// settle creates and changes an object while the router reports other values each time.
func settle(t *testing.T, name string, in lifeInput, framework bool) (*life, readOnlyOutput) {
	l := newComparedLife(t, name, in.Transport, framework)
	if in.Reset {
		l.resetRemoved()
	}
	var out readOnlyOutput
	for round, recorded := range in.Configs {
		config := argumentsOf(t, l.name, l.r, recorded)
		l.router.always, l.router.sets = reportedValues(l.r, round), nil
		for attribute, s := range l.r.Schema { // a default of the router
			if s.Optional && s.Computed && s.Type == schema.TypeString {
				l.router.always[wireName(l.r.Schema, attribute)] = "11"
			}
		}
		if err := l.read(); err != nil {
			break
		}
		action, planned, private, err := l.plan(config)
		if err != nil || action != []string{"create", "update"}[round] || l.apply(planned, private, config) != nil {
			break
		}
		applied := l.state
		if round == 0 {
			out.Created = toRecord(applied)
		}
		if l.read() == nil && !l.state.IsNull() {
			if round == 1 {
				out.Updated = toRecord(l.state)
			}
			for attribute, s := range l.r.Schema {
				a, b := applied.GetAttr(attribute), l.state.GetAttr(attribute)
				if s.ReadOnly() && !planned.GetAttr(attribute).IsKnown() && !a.RawEquals(b) {
					t.Errorf("%s: %s is %#v after the %s, %#v after a read", name, attribute, a, action, b)
				}
			}
		}
	}
	out.Sets = l.router.sets
	return l, out
}
