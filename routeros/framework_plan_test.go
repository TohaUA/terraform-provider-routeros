package routeros

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/go-cty/cty/msgpack"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// planOf asks one library for a plan, as Terraform does: the proposed state has the prior value of a Computed attribute that
// is not configured.
func planOf(t *testing.T, server tfprotov6.ProviderServer, announced *tfprotov6.SchemaBlock, name string, r *schema.Resource, prior, config cty.Value) (action string, planned cty.Value) {
	t.Helper()
	pack := func(value cty.Value) *tfprotov6.DynamicValue {
		packed, err := msgpack.Marshal(value, r.ImpliedType())
		if err != nil {
			t.Fatal(err)
		}
		return &tfprotov6.DynamicValue{MsgPack: packed}
	}
	proposed := config.AsValueMap()
	for _, a := range announced.Attributes {
		if a.Computed && proposed[a.Name].IsNull() {
			if prior.IsNull() {
				proposed[a.Name] = cty.UnknownVal(proposed[a.Name].Type())
			} else {
				proposed[a.Name] = prior.GetAttr(a.Name)
			}
		}
	}
	resp, err := server.PlanResourceChange(context.Background(), &tfprotov6.PlanResourceChangeRequest{
		TypeName: name, PriorState: pack(prior), Config: pack(config), ProposedNewState: pack(cty.ObjectVal(proposed)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if testHasErrorDiagnostic(resp.Diagnostics) {
		return "error " + resp.Diagnostics[0].Summary, cty.NullVal(r.ImpliedType())
	}
	planned, err = msgpack.Unmarshal(resp.PlannedState.MsgPack, r.ImpliedType())
	if err != nil {
		t.Fatal(err)
	}
	if !resp.UnsafeToUseLegacyTypeSystem { //nolint:staticcheck // SDKv2 sets it
		for _, refused := range refusedPlan(announced, prior, config, planned) {
			t.Errorf("Terraform refuses the plan of %s: %s", name, refused)
		}
	} else if s, ok := server.(*routerServer); ok && s.framework[name] {
		for _, lost := range flagged(r, announced, prior, config, planned) {
			t.Errorf("the plan of %s: %s", name, lost)
		}
	}
	switch {
	case prior.IsNull():
		return "create", planned
	case len(resp.RequiresReplace) != 0:
		return "replace", planned
	case planned.RawEquals(prior):
		return "nothing", planned
	}
	return "update", planned
}

// changedNames says what an update is about.
func changedNames(prior, planned cty.Value) string {
	if prior.IsNull() || planned.IsNull() {
		return ""
	}
	var names []string
	for name, value := range planned.AsValueMap() {
		if before := prior.GetAttr(name); !before.RawEquals(value) {
			names = append(names, fmt.Sprintf("%s %#v -> %#v", name, before, value))
		}
	}
	slices.Sort(names)
	return fmt.Sprint(names[:min(len(names), 3)])
}

// samples returns two values and the zero value of an attribute.
func samples(s *schema.Schema, t cty.Type) (a, b, zero cty.Value) {
	switch {
	case t == cty.String:
		return cty.StringVal("7"), cty.StringVal("8"), cty.StringVal("")
	case t == cty.Bool:
		return cty.True, cty.False, cty.False
	case t == cty.Number:
		return cty.NumberIntVal(7), cty.NumberIntVal(8), cty.NumberIntVal(0)
	case t.IsMapType():
		a, b, _ := samples(nil, t.ElementType())
		return cty.MapVal(map[string]cty.Value{"k": a}), cty.MapVal(map[string]cty.Value{"k": b}), cty.MapValEmpty(t.ElementType())
	case t.IsListType():
		a, b, _ := samples(s, t.ElementType())
		return cty.ListVal([]cty.Value{a}), cty.ListVal([]cty.Value{b}), cty.ListValEmpty(t.ElementType())
	case t.IsSetType():
		a, b, _ := samples(s, t.ElementType())
		return cty.SetVal([]cty.Value{a}), cty.SetVal([]cty.Value{b}), cty.SetValEmpty(t.ElementType())
	}
	first, second, empty := map[string]cty.Value{}, map[string]cty.Value{}, map[string]cty.Value{}
	for name, nested := range t.AttributeTypes() {
		first[name], second[name], empty[name] = samples(nil, nested)
		if s != nil {
			if block, ok := s.Elem.(*schema.Resource); ok && block.Schema[name].WriteOnly { // it is never in a state
				null := cty.NullVal(nested)
				first[name], second[name], empty[name] = null, null, null
			}
		}
	}
	return cty.ObjectVal(first), cty.ObjectVal(second), cty.ObjectVal(empty)
}

func pickExtra(a, b, _, _ cty.Value) cty.Value {
	if a.Type().IsMapType() {
		return cty.MapVal(map[string]cty.Value{"k": a.AsValueMap()["k"], "r": b.AsValueMap()["k"]})
	}
	return a
}

type planCase struct {
	name          string
	prior, config func(a, b, zero, null cty.Value) cty.Value // a nil prior is a create
}

func pickA(a, _, _, _ cty.Value) cty.Value       { return a }
func pickB(_, b, _, _ cty.Value) cty.Value       { return b }
func pickZero(_, _, zero, _ cty.Value) cty.Value { return zero }
func pickNull(_, _, _, null cty.Value) cty.Value { return null }

// A null element of a map is none, for example from a variable that has no value.
func pickNullElement(_, _, _, null cty.Value) cty.Value {
	if null.Type().IsMapType() {
		return cty.MapVal(map[string]cty.Value{"n": cty.NullVal(null.Type().ElementType())})
	}
	return null
}

func pickExtraNull(a, _, _, _ cty.Value) cty.Value {
	if a.Type().IsMapType() {
		return cty.MapVal(map[string]cty.Value{"k": a.AsValueMap()["k"], "n": cty.NullVal(a.Type().ElementType())})
	}
	return a
}

var planCases = []planCase{
	{"new", nil, pickA},
	{"new zero", nil, pickZero},
	{"new null", nil, pickNull},
	{"kept", pickA, pickA},
	{"changed", pickA, pickB},
	{"removed", pickA, pickNull},
	{"zeroed", pickA, pickZero},
	{"kept zero", pickZero, pickZero},
	{"zero to null", pickZero, pickNull},
	{"null to zero", pickNull, pickZero},
	{"added", pickNull, pickA},
	{"kept null", pickNull, pickNull},
	{"null to null element", pickNull, pickNullElement},
	{"zero to null element", pickZero, pickNullElement},
	{"null element removed", pickNullElement, pickNull},
	{"null element added", pickA, pickExtraNull},
	{"null element dropped", pickExtraNull, pickA},
	{"null element beside one of the router", pickExtra, pickExtraNull},
}

// planDifferences are the cases that differ between the libraries for a known reason. The key is the case, or the path of an
// attribute and the case.
var planDifferences = map[string]string{
	// The write-only value in the configuration makes the SDK plan an update, which then shows null -> false too. That is no
	// change on the router, and the Framework plans nothing.
	"routeros_interface_sstp_client.add_default_route,add_sni,authentication null to zero": "write-only value",
	"routeros_tool_romon.enabled,romon_id,secrets_wo_version null to zero":                 "write-only value",

	// AlwaysPresentNotUserProvided hides the elements that the router reports. For an empty map the SDK still plans to
	// remove them, although the serializer skips an empty map, so the plan comes back. The Framework plans nothing. The
	// elements that a configuration did have are in the record of resource_unset_removed.go, the same for both libraries.
	"routeros_capsman_configuration.channel zeroed":   "empty inline map",
	"routeros_capsman_configuration.datapath zeroed":  "empty inline map",
	"routeros_capsman_configuration.rates zeroed":     "empty inline map",
	"routeros_capsman_configuration.security zeroed":  "empty inline map",
	"routeros_capsman_interface.channel zeroed":       "empty inline map",
	"routeros_capsman_interface.configuration zeroed": "empty inline map",
	"routeros_capsman_interface.datapath zeroed":      "empty inline map",
	"routeros_capsman_interface.rates zeroed":         "empty inline map",
	"routeros_capsman_interface.security zeroed":      "empty inline map",

	// The router computes raw_value from value, which is removed too. The SDK plans to keep the old one.
	"routeros_ip_dhcp_client_option.raw_value removed": "the router changes it with value",
	// This test removes from_pool as well. The router takes the prefix from it, so the address is unknown then. The SDK has no
	// ComputedWhen and plans to keep the old one.
	"routeros_ipv6_address.address removed": "the router changes it with from_pool",
}

// The plans of both libraries for every attribute of every resource: the same action, and for a configured value the same
// plan. A value of the router that is not known yet can be null in the plan of the SDK, which is not bound to it.
func TestPlansAreTheSame(t *testing.T) {
	testClearProviderEnv(t)
	p := comparedProvider()
	serve := func(served servedNames) (tfprotov6.ProviderServer, map[string]*tfprotov6.Schema) {
		server, err := newRouterServer(context.Background(), p, served)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := server.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return server, resp.ResourceSchemas
	}
	framework, ofFramework := serve(everything(p))
	onSDK := sync.OnceValue(func() func(name string, prior, config cty.Value) (string, cty.Value) {
		server, announced := serve(servedNames{})
		return func(name string, prior, config cty.Value) (string, cty.Value) {
			return planOf(t, server, announced[name].Block, name, p.ResourcesMap[name], prior, config)
		}
	})

	count, found := 0, map[string][]string{}
	for _, name := range comparedResources(p) {
		r := p.ResourcesMap[name]
		types := r.ImpliedType().AttributeTypes()
		cases := sdkCases(t, "plans", name, func(in planInput) planOutput {
			action, planned := onSDK()(name, stateOfRecord(t, name, r, in.Prior), argumentsOf(t, name, r, in.Config))
			return planOutput{action, toRecord(planned)}
		}, func(run func(planInput) planOutput) {
			planInputs(recordedDeclaration(t, name, r), func(in planInput) { run(in) })
		})
		for _, c := range cases {
			state, configured, tested := stateOfRecord(t, name, r, c.In.Prior), argumentsOf(t, name, r, c.In.Config), c.In.Tested
			want := cty.NullVal(r.ImpliedType())
			if c.Out.Planned != nil {
				want = fromRecord(t, map[string]any(c.Out.Planned), r.ImpliedType())
			}
			wantAction, config := c.Out.Action, configured.AsValueMap()
			count++
			for block := range blocksAsAttributes { // an attribute without blocks is null
				if resourceName, attribute, _ := strings.Cut(block, "."); resourceName == name && config[attribute].LengthInt() == 0 {
					config[attribute] = cty.NullVal(types[attribute])
				}
			}
			gotAction, got := planOf(t, framework, ofFramework[name].Block, name, r, state, cty.ObjectVal(config))
			if name == "routeros_routing_bgp_template" || name == "routeros_routing_bgp_connection" { // or it is an empty list
				explicit := maps.Clone(config)
				for _, attribute := range tested {
					if _, ok := blocksAsAttributes[name+"."+attribute]; ok && config[attribute].IsNull() {
						explicit[attribute] = cty.ListValEmpty(types[attribute].ElementType())
					}
				}
				if action, _ := planOf(t, framework, ofFramework[name].Block, name, r, state, cty.ObjectVal(explicit)); action != wantAction {
					t.Errorf("%s: %s with an empty list, SDK %s", c.In.Case, action, wantAction)
				}
			}
			note := func(path, difference string) {
				if planDifferences[c.In.Case] == "" && planDifferences[path+" "+c.In.Case] == "" {
					key := c.In.Case + ": " + difference
					found[key] = append(found[key], path)
				}
			}
			if gotAction != wantAction {
				note(name+"."+strings.Join(tested[:min(3, len(tested))], ","), fmt.Sprintf("%s %s, SDK %s %s", gotAction, changedNames(state, got), wantAction, changedNames(state, want)))
			}
			if got.IsNull() || want.IsNull() || gotAction == "nothing" && wantAction == "nothing" {
				continue
			}
			for _, attribute := range tested {
				if g, w := got.GetAttr(attribute), want.GetAttr(attribute); !samePlan(g, w) {
					note(name+"."+attribute, fmt.Sprintf("%s with %#v, SDK %#v", gotAction, g, w))
				}
			}
		}
	}
	t.Logf("%d plans of each library", count)
	for _, difference := range slices.Sorted(maps.Keys(found)) {
		paths := found[difference]
		t.Errorf("%s: %d attributes, such as %v", difference, len(paths), paths[:min(20, len(paths))])
	}
}

type planInput struct {
	Case   string         `json:"case"`
	Tested []string       `json:"tested"`
	Prior  recordedObject `json:"prior"`
	Config recordedObject `json:"config"`
}

type planOutput struct {
	Action  string         `json:"action"`
	Planned recordedObject `json:"planned"`
}

// planInputs has the planCases for all attributes together, and for those on their own that cannot be together.
func planInputs(r *schema.Resource, run func(planInput)) {
	types := r.ImpliedType().AttributeTypes()
	empty, required, stored := map[string]cty.Value{}, map[string]cty.Value{}, map[string]cty.Value{}
	var together []string
	var groups [][]string
	for _, attribute := range slices.Sorted(maps.Keys(types)) {
		attributeType := types[attribute]
		empty[attribute] = cty.NullVal(attributeType)
		s := r.Schema[attribute]
		if s == nil {
			continue
		}
		if isConfigurableBlock(s) {
			_, _, empty[attribute] = samples(s, attributeType)
		}
		if s.Required {
			required[attribute], _, _ = samples(s, attributeType)
		}
		if s.Computed && attributeType.IsCollectionType() { // the SDK stores no null here after a read
			_, _, stored[attribute] = samples(s, attributeType)
		}
		switch {
		case s.ReadOnly() || attribute == "id" || strings.HasPrefix(attribute, "___"):
		case s.ForceNew, // a replacement plans every attribute anew
			len(s.ConflictsWith)+len(s.ExactlyOneOf) != 0: // no configuration has both
			groups = append(groups, []string{attribute})
		default:
			together = append(together, attribute)
		}
	}
	groups = append(groups, together)

	for _, attributes := range groups {
		for _, c := range planCases {
			config, prior := maps.Clone(empty), maps.Clone(empty)
			maps.Copy(config, required)
			maps.Copy(prior, stored)
			for name, value := range required {
				if !r.Schema[name].WriteOnly {
					prior[name] = value
				}
			}
			prior["id"] = cty.StringVal("*1")
			for other, o := range r.Schema { // a state of v2.24.0 has the defaults
				if o.Default != nil && !strings.HasPrefix(other, "___") {
					prior[other] = defaultOf(o, types[other])
				}
			}
			var tested []string
			for _, attribute := range attributes {
				s := r.Schema[attribute]
				a, b, zero := samples(s, types[attribute])
				null := cty.NullVal(types[attribute])
				if isConfigurableBlock(s) {
					null = zero
				}
				configured := c.config(a, b, zero, null)
				if s.WriteOnly && c.prior != nil || s.Required && configured.IsNull() { // no such state, no such configuration
					continue
				}
				config[attribute] = configured
				if c.prior != nil {
					prior[attribute] = c.prior(a, b, zero, null)
					if empty, ok := stored[attribute]; ok && prior[attribute].IsNull() {
						prior[attribute] = empty
					}
				}
				tested = append(tested, attribute)
			}
			if len(tested) == 0 {
				continue
			}
			state := cty.NullVal(r.ImpliedType())
			if c.prior != nil {
				state = cty.ObjectVal(prior)
			}
			run(planInput{c.name, tested, toRecord(state), toRecord(cty.ObjectVal(config))})
		}
	}
}

func isConfigurableBlock(s *schema.Schema) bool {
	_, ok := s.Elem.(*schema.Resource)
	return ok && !s.ReadOnly()
}

func defaultOf(s *schema.Schema, t cty.Type) cty.Value {
	switch value := s.Default.(type) {
	case string:
		return cty.StringVal(value)
	case bool:
		return cty.BoolVal(value)
	case int:
		return cty.NumberIntVal(int64(value))
	case float64:
		return cty.NumberFloatVal(value)
	}
	return cty.NullVal(t)
}

// samePlan takes null, a zero value and, in the plan of the Framework, an unknown value for the same: "nothing is set".
func samePlan(got, want cty.Value) bool {
	if got.RawEquals(want) {
		return true
	}
	return nothingSet(got) && nothingSet(want)
}

func nothingSet(value cty.Value) bool {
	switch {
	case !value.IsKnown() || value.IsNull():
		return true
	case value.Type() == cty.String:
		return value.AsString() == ""
	case value.Type() == cty.Bool:
		return value.False()
	case value.Type() == cty.Number:
		return value.Equals(cty.Zero).True()
	case value.Type().IsObjectType():
		return false
	case value.Type().IsMapType():
		return !slices.ContainsFunc(slices.Collect(maps.Values(value.AsValueMap())), func(element cty.Value) bool { return !element.IsNull() })
	}
	return value.LengthInt() == 0
}
