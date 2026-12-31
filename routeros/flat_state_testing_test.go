package routeros

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// These helpers plan, apply and read a declaration with internal/schema, as the Framework does. They describe a state as a
// flat map: "name", "list.#", "list.0", "block.0.name", "map.%" and "map.key". A set has the keys of a list. An absent key
// is null.

type InstanceState struct {
	ID         string
	Attributes map[string]string
	RawConfig  cty.Value // the configuration for flatData, and for a Diff whose own one has no CtyValue
}

type InstanceDiff struct {
	Attributes map[string]*ResourceAttrDiff
	Destroy    bool
	Planned    cty.Value
	RawConfig  cty.Value
}

type ResourceAttrDiff struct {
	Old, New    string
	NewComputed bool // unknown until the apply
	NewRemoved  bool
	RequiresNew bool
}

// ResourceConfig has the configuration as a map, or as the value that Terraform sends, which wins.
type ResourceConfig struct {
	raw      map[string]any
	CtyValue cty.Value
}

func NewResourceConfigRaw(raw map[string]any) *ResourceConfig { return &ResourceConfig{raw: raw} }

func (d *InstanceDiff) Empty() bool { return d == nil || !d.Destroy && len(d.Attributes) == 0 }

func (d *InstanceDiff) RequiresNew() bool {
	if d != nil {
		for _, attribute := range d.Attributes {
			if attribute.RequiresNew {
				return true
			}
		}
	}
	return false
}

type flatResource struct{ *schema.Resource }

func flat(r *schema.Resource) flatResource { return flatResource{r} }

// Diff returns nil if the plan changes nothing. A state without an ID is none, so the plan is a create.
func (r flatResource) Diff(ctx context.Context, state *InstanceState, config *ResourceConfig, meta any) (*InstanceDiff, error) {
	prior, configured := r.prior(state), config.CtyValue
	if configured == cty.NilVal && state != nil {
		configured = state.RawConfig
	}
	if configured == cty.NilVal {
		configured = r.config(config.raw)
	}
	plan, err := r.Plan(ctx, prior, configured, meta)
	if err != nil || plan.Unchanged {
		return nil, err
	}

	replace := map[string]bool{}
	for _, path := range plan.RequiresReplace {
		replace[path[0].(cty.GetAttrStep).Name] = true
	}
	diff := &InstanceDiff{Attributes: map[string]*ResourceAttrDiff{}, Planned: plan.Planned, RawConfig: configured}
	for name := range plan.Planned.Type().AttributeTypes() {
		before, after := map[string]string{}, map[string]string{}
		if !prior.IsNull() {
			flatten(before, name, prior.GetAttr(name))
		}
		flatten(after, name, plan.Planned.GetAttr(name))
		keys := maps.Clone(before)
		maps.Copy(keys, after)
		for key := range keys {
			change := &ResourceAttrDiff{Old: before[key], New: after[key], NewComputed: after[key] == flatUnknown, RequiresNew: replace[name]}
			if _, ok := after[key]; !ok {
				change.NewRemoved = true
			}
			if change.NewComputed {
				change.New = ""
			}
			if change.Old != change.New || change.NewComputed {
				diff.Attributes[key] = change
			}
		}
	}
	return diff, nil
}

// Apply returns nil for an object that is gone.
func (r flatResource) Apply(ctx context.Context, state *InstanceState, diff *InstanceDiff, meta any) (*InstanceState, diag.Diagnostics) {
	prior := r.prior(state)
	if diff.Destroy {
		return flatResult(r.Destroy(ctx, schema.Values{State: prior}, meta))
	}
	if !prior.IsNull() && diff.RequiresNew() {
		panic("Terraform replaces the object, so this is no update")
	}
	return flatResult(reportsThePlan(r.Resource).Apply(ctx, schema.Values{State: prior, Plan: diff.Planned, Config: diff.RawConfig}, meta))
}

// reportsThePlan makes a create or an update fail if it reports another value than the planned one. The state gets the planned
// value either way, and so hides it.
func reportsThePlan(r *schema.Resource) *schema.Resource { return checkReports(r, false) }

// reportsPlanOrRouter is reportsThePlan for a test with a router of its own: the value can also be what a read finds there.
func reportsPlanOrRouter(r *schema.Resource) *schema.Resource { return checkReports(r, true) }

func checkReports(r *schema.Resource, hasRouter bool) *schema.Resource {
	checked := *r
	wrap := func(f func(context.Context, *schema.ResourceData, any) diag.Diagnostics) func(context.Context, *schema.ResourceData, any) diag.Diagnostics {
		return func(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
			diags := f(ctx, d, m)
			if diags.HasError() || d.Id() == "" || strings.Contains(fmt.Sprintf("%T", d.Backend), "sdkadapter") {
				return diags
			}
			planned, reported := d.GetRawPlan(), r.State(d).State
			for name, s := range r.Schema {
				want, got := planned.GetAttr(name), reported.GetAttr(name)
				if s.WriteOnly || !want.IsWhollyKnown() || got.RawEquals(want) || schema.IsZero(got) && schema.IsZero(want) {
					continue
				}
				if hasRouter {
					// Over the native API, an update of a route answers without the entry, which reads as no blackhole.
					if path := resourceMenu(r); name == "blackhole" && (path == "/ip/route" || path == "/ipv6/route") &&
						!d.IsNewResource() && want.RawEquals(cty.True) && m.(Client).GetTransport() == TransportAPI {
						continue
					}
					before := reported
					if _, isBlock := s.Elem.(*schema.Resource); !isBlock && !s.Computed {
						// A read keeps what the router does not print. For a block or a Computed one it can still agree with a wrong report.
						before = withAttribute(before, name, want)
					}
					read := r.Read(ctx, schema.Values{State: before}, m)
					if read.Diagnostics.HasError() || read.State.IsNull() || read.State.GetAttr(name).RawEquals(got) {
						continue
					}
				}
				if s.Computed && want.IsNull() { // the plan of a create or a command does not know it yet
					continue
				}
				if configured := d.GetRawConfig(); !configured.IsNull() && configured.GetAttr(name).IsNull() && s.Default != nil {
					diags = append(diags, diag.Errorf("%s: %s", wrongReport, name)...) // DiffSuppressFunc can take any value for the same
					continue
				}
				if want.Type() == cty.String && !got.IsNull() && !want.IsNull() &&
					(sameValue(r, d, name, got, want) || s.StateFunc != nil && s.StateFunc(want.AsString()) == got.AsString()) {
					continue
				}
				diags = append(diags, diag.Errorf("%s: %s", wrongReport, name)...)
			}
			return diags
		}
	}
	if r.CreateContext != nil {
		checked.CreateContext = wrap(r.CreateContext)
	}
	if r.UpdateContext != nil {
		checked.UpdateContext = wrap(r.UpdateContext)
	}
	return &checked
}

const wrongReport = "the function reports another value than the plan has"

// isWrongReport is for a test that wants another error.
func isWrongReport(diags diag.Diagnostics) bool {
	return slices.ContainsFunc(diags, func(d diag.Diagnostic) bool { return strings.HasPrefix(d.Summary, wrongReport) })
}

func (r flatResource) Refresh(ctx context.Context, state *InstanceState, meta any) (*InstanceState, diag.Diagnostics) {
	return flatResult(r.Read(ctx, schema.Values{State: r.prior(state)}, meta))
}

func (r flatResource) Validate(config *ResourceConfig) diag.Diagnostics {
	return r.Resource.Validate(context.Background(), r.config(config.raw))
}

func (r flatResource) prior(state *InstanceState) cty.Value {
	if state == nil || state.ID == "" {
		return cty.NullVal(r.ImpliedType())
	}
	return r.object(state)
}

func (r flatResource) object(state *InstanceState) cty.Value {
	values := map[string]cty.Value{}
	for name, ty := range r.ImpliedType().AttributeTypes() {
		values[name] = unflatten(state.Attributes, name, ty)
		if s := r.Schema[name]; s != nil {
			if _, isBlock := s.Block(); isBlock && values[name].IsNull() {
				values[name] = unflatten(map[string]string{name + ".#": "0"}, name, ty) // Terraform has no null for a block
			}
		}
	}
	if state.ID != "" {
		values["id"] = cty.StringVal(state.ID)
	}
	return cty.ObjectVal(values)
}

type panics struct{}

func (panics) Helper()           {}
func (panics) Fatal(args ...any) { panic(fmt.Sprint(args...)) }

func (r flatResource) config(raw map[string]any) cty.Value {
	for name := range raw {
		if r.Schema[name] == nil {
			panic("the resource has no attribute " + name)
		}
	}
	values := schema.TestResourceDataRaw(panics{}, r.Schema, raw).GetRawConfig().AsValueMap()
	for name, ty := range r.ImpliedType().AttributeTypes() {
		if _, ok := values[name]; !ok {
			values[name] = cty.NullVal(ty)
		}
	}
	return cty.ObjectVal(values)
}

// flatData returns the data of a resource that has the state.
func flatData(r *schema.Resource, state *InstanceState) *schema.ResourceData {
	if state == nil {
		return r.TestResourceData()
	}
	return r.NewData(schema.Values{State: flat(r).object(state), Config: state.RawConfig})
}

// dataOfDiff returns the data that an update with the plan gets.
func dataOfDiff(t *testing.T, r *schema.Resource, state *InstanceState, diff *InstanceDiff) (data *schema.ResourceData) {
	t.Helper()
	update := *r
	update.ReadContext = nil
	update.UpdateContext = func(_ context.Context, d *schema.ResourceData, _ any) diag.Diagnostics {
		data = d
		return nil
	}
	if _, diags := flat(&update).Apply(context.Background(), state, diff, nil); diags.HasError() {
		t.Fatal(diags)
	}
	return data
}

// stateOf returns the state that the data leads to.
func stateOf(d *schema.ResourceData) *InstanceState {
	if d.Id() == "" {
		return nil
	}
	state, _ := flatResult((&schema.Resource{}).State(d))
	return state
}

func flatResult(result schema.Result) (*InstanceState, diag.Diagnostics) {
	if result.State.IsNull() {
		return nil, result.Diagnostics
	}
	state := &InstanceState{Attributes: map[string]string{}}
	for name, value := range result.State.AsValueMap() {
		flatten(state.Attributes, name, value)
	}
	state.ID = state.Attributes["id"]
	return state, result.Diagnostics
}

const flatUnknown = "(known after apply)"

func flatten(attributes map[string]string, key string, value cty.Value) {
	ty := value.Type()
	switch {
	case value.IsNull():
	case !value.IsKnown():
		attributes[key] = flatUnknown
	case ty == cty.String:
		attributes[key] = value.AsString()
	case ty == cty.Bool:
		attributes[key] = strconv.FormatBool(value.True())
	case ty == cty.Number:
		attributes[key] = value.AsBigFloat().Text('f', -1)
	case ty.IsObjectType(), ty.IsMapType():
		if ty.IsMapType() {
			attributes[key+".%"] = strconv.Itoa(value.LengthInt())
		}
		for name, element := range value.AsValueMap() {
			flatten(attributes, key+"."+name, element)
		}
	default:
		attributes[key+".#"] = strconv.Itoa(value.LengthInt())
		for i, element := range value.AsValueSlice() {
			flatten(attributes, fmt.Sprintf("%s.%d", key, i), element)
		}
	}
}

func unflatten(attributes map[string]string, key string, ty cty.Type) cty.Value {
	text, ok := attributes[key]
	switch {
	case ty == cty.String && ok:
		return cty.StringVal(text)
	case ty == cty.Bool && text != "":
		on, err := strconv.ParseBool(text)
		if err != nil {
			panic(key + ": " + err.Error())
		}
		return cty.BoolVal(on)
	case ty == cty.Number && text != "":
		return cty.MustParseNumberVal(text)
	case ty.IsObjectType():
		values := map[string]cty.Value{}
		for name, attributeType := range ty.AttributeTypes() {
			values[name] = unflatten(attributes, key+"."+name, attributeType)
		}
		return cty.ObjectVal(values)
	case ty.IsMapType():
		elements := map[string]cty.Value{}
		for name := range attributes {
			if element, ok := strings.CutPrefix(name, key+"."); ok && element != "%" {
				elements[element] = unflatten(attributes, name, ty.ElementType())
			}
		}
		if len(elements) != 0 {
			return cty.MapVal(elements)
		}
		if attributes[key+".%"] == "0" {
			return cty.MapValEmpty(ty.ElementType())
		}
	case ty.IsCollectionType() && attributes[key+".#"] != "":
		count, err := strconv.Atoi(attributes[key+".#"])
		if err != nil {
			panic(key + ": " + err.Error())
		}
		var elements []cty.Value
		for i := range count {
			elements = append(elements, unflatten(attributes, fmt.Sprintf("%s.%d", key, i), ty.ElementType()))
		}
		switch {
		case ty.IsSetType() && count == 0:
			return cty.SetValEmpty(ty.ElementType())
		case ty.IsSetType():
			return cty.SetVal(elements)
		case count == 0:
			return cty.ListValEmpty(ty.ElementType())
		}
		return cty.ListVal(elements)
	}
	return cty.NullVal(ty)
}
