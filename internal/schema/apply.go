package schema

import (
	"context"
	"fmt"
	"maps"
	"strings"

	"github.com/hashicorp/go-cty/cty"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
)

// Result is the outcome of an operation. State is null if the object is gone.
type Result struct {
	State       cty.Value
	Identity    map[string]string
	Diagnostics diag.Diagnostics
}

func (r *Resource) result(d *values, state cty.Value, diags diag.Diagnostics) Result {
	return Result{State: state, Identity: d.identityValues(), Diagnostics: diags}
}

func (r *Resource) run(ctx context.Context, d *values, operation string, f func(context.Context, *ResourceData, any) diag.Diagnostics, meta any) diag.Diagnostics {
	ctx, cancel := context.WithTimeout(ctx, d.timeouts[operation])
	defer cancel()
	return f(ctx, &ResourceData{Backend: d}, meta)
}

// Read returns the state of the object now. After an error it is the prior one.
func (r *Resource) Read(ctx context.Context, v Values, meta any) Result {
	d := r.newValues(Values{State: v.State, Identity: v.Identity})
	diags := r.run(ctx, d, TimeoutRead, r.ReadContext, meta)
	switch {
	case diags.HasError():
		return r.result(d, v.State, diags)
	case d.id == "":
		return r.result(d, cty.NullVal(r.ImpliedType()), diags)
	}

	state := d.object(v.State)
	for name, s := range r.Schema {
		prior, value := attribute(v.State, name), state.GetAttr(name)
		if prior == cty.NilVal || value.RawEquals(prior) {
			continue
		}
		emptied := value.Type().IsCollectionType() && value.IsNull() && IsZero(prior)
		if emptied || s.DiffSuppressOnRefresh && !prior.IsNull() && !value.IsNull() &&
			(&planner{d: r.NewData(Values{State: v.State})}).suppressed(s, name, value, prior) {
			state = withAttr(state, name, prior)
		} else {
			state = withAttr(state, name, s.asEmptyAs(value, prior))
		}
	}

	return r.result(d, state, diags)
}

// Apply creates or updates the object.
func (r *Resource) Apply(ctx context.Context, v Values, meta any) Result {
	planned := v.Plan
	v.Plan = r.effective(v.State, planned, v.Config, v.Removed)
	d := r.newValues(v)
	operation, f := TimeoutUpdate, r.UpdateContext
	if !isObject(v.State) {
		d.id, d.isNew = "", true
		operation, f = TimeoutCreate, r.CreateContext
	}
	if f == nil {
		return r.result(d, v.State, diag.Errorf("the resource does not support this change"))
	}

	diags := r.run(ctx, d, operation, f, meta)
	switch {
	case d.id == "":
		if !diags.HasError() {
			diags = append(diags, diag.Errorf("the object is gone after the %s", operation)...)
		}
		return r.result(d, cty.NullVal(r.ImpliedType()), diags)
	case d.partial && diags.HasError() && !d.isNew:
		return r.result(d, v.State, diags)
	}

	state := d.object(v.Plan)
	if diags.HasError() && !d.isNew {
		state = r.keepRemoved(v.State, state, v.Config, d.set)
	}
	if !diags.HasError() {
		if !d.isNew {
			state, diags = r.readUnset(ctx, d, state, planned, diags, meta)
		}
		reported := state
		state = r.keepPlanned(state, planned)
		for name, s := range r.Schema {
			if Stale != nil && !d.isNew && s.Computed && v.Config.GetAttr(name).IsNull() &&
				sameValue(attribute(v.State, name), planned.GetAttr(name)) && !sameValue(state.GetAttr(name), reported.GetAttr(name)) {
				Stale(r, name)
			}
		}
	}

	return r.result(d, state, diags)
}

// keepRemoved puts back what a failed update should have removed or reset: what the configuration does not have. The router can
// still have it, and a plan without a refresh has to remove it again. What the function has set stays.
func (r *Resource) keepRemoved(prior, state, config cty.Value, set map[string]cty.Value) cty.Value {
	for name, s := range r.Schema {
		before, configured := attribute(prior, name), config.GetAttr(name)
		if _, ok := set[name]; ok || s.WriteOnly || before == cty.NilVal {
			continue
		}
		_, isBlock := s.Block()
		switch {
		case configured.IsNull() || isBlock && IsZero(configured):
			state = withAttr(state, name, before)
		case s.Type == TypeMap:
			elements, wanted := map[string]cty.Value{}, elementsOf(configured, nil)
			maps.Copy(elements, elementsOf(state.GetAttr(name), nil))
			for key, element := range elementsOf(before, nil) {
				if _, ok := wanted[key]; !ok {
					elements[key] = element
				}
			}
			if len(elements) != 0 {
				state = withAttr(state, name, cty.MapVal(elements))
			}
		}
	}
	return state
}

// readUnset reads the attributes that the plan had as unknown and the update did not set: RouterOS answers a set over the
// native API without the entry. The update has worked, so a failed read is only a warning, and the old values stay.
func (r *Resource) readUnset(ctx context.Context, d *values, state, planned cty.Value, diags diag.Diagnostics, meta any) (cty.Value, diag.Diagnostics) {
	var unset []string
	for name := range r.Schema {
		if _, ok := d.set[name]; !ok && !planned.GetAttr(name).IsWhollyKnown() {
			unset = append(unset, name)
		}
	}
	if len(unset) == 0 || r.ReadContext == nil {
		return state, diags
	}

	read := r.Read(ctx, Values{State: state, Identity: d.identityValues()}, meta)
	for _, problem := range read.Diagnostics {
		if problem.Severity == diag.Error {
			problem = diag.Diagnostic{
				Severity: diag.Warning,
				Summary:  "The update worked, but the read after it failed, so the state can have old values until the next refresh",
				Detail:   strings.TrimSpace(problem.Summary + "\n" + problem.Detail),
			}
		}
		diags = append(diags, problem)
	}
	if read.Diagnostics.HasError() || read.State.IsNull() {
		return state, diags
	}
	for _, name := range unset {
		state = withAttr(state, name, read.State.GetAttr(name))
	}
	return state, diags
}

// Stale is a hook for tests. An update calls it for a Computed attribute that is not configured, and that the router changed
// although the plan had promised the old value. Such an attribute can need ComputedWhen.
var Stale func(r *Resource, attribute string)

// keepPlanned puts the planned values back where the router reports others: Terraform refuses a result that differs from
// the plan. The next read finds the value of the router, and the next plan shows a real difference.
func (r *Resource) keepPlanned(state, planned cty.Value) cty.Value {
	attributes := state.AsValueMap()
	for name, s := range r.Schema {
		attributes[name] = s.keepPlanned(attributes[name], planned.GetAttr(name))
	}
	return cty.ObjectVal(attributes)
}

func (s *Schema) keepPlanned(value, planned cty.Value) cty.Value {
	switch {
	case !planned.IsKnown():
		return value
	case planned.IsWhollyKnown():
		return planned
	}

	// A list with something unknown in it. Only a block can have that and be known itself, or a list of the configuration,
	// which has no unknown value left in an apply.
	block, ok := s.Elem.(*Resource)
	elements := planned.AsValueSlice()
	if !ok || s.Type != TypeList {
		return cty.UnknownAsNull(planned)
	}
	var reported []cty.Value
	if !value.IsNull() {
		reported = value.AsValueSlice()
	}
	for i, element := range elements {
		attributes := element.AsValueMap()
		for name, nested := range block.Schema {
			now := cty.NullVal(attributes[name].Type())
			if i < len(reported) && isObject(reported[i]) {
				now = reported[i].GetAttr(name)
			}
			attributes[name] = nested.keepPlanned(now, attributes[name])
		}
		elements[i] = cty.ObjectVal(attributes)
	}
	return s.collection(elements)
}

// Destroy deletes the object. After an error the state stays.
func (r *Resource) Destroy(ctx context.Context, v Values, meta any) Result {
	d := r.newValues(Values{State: v.State, Identity: v.Identity})
	diags := r.run(ctx, d, TimeoutDelete, r.DeleteContext, meta)
	if diags.HasError() && d.id != "" {
		return r.result(d, d.object(v.State), diags)
	}
	return r.result(d, cty.NullVal(r.ImpliedType()), diags)
}

// Import finds the object for an ID, or for an identity if the ID is empty. Terraform reads it afterwards.
func (r *Resource) Import(ctx context.Context, id string, identity map[string]string, meta any) Result {
	d := r.newValues(Values{Identity: identity})
	d.id = id
	fail := func(diags diag.Diagnostics) Result { return r.result(d, cty.NullVal(r.ImpliedType()), diags) }
	if r.Importer == nil || r.Importer.StateContext == nil {
		return fail(diag.Errorf("the resource does not support import"))
	}
	imported, err := r.Importer.StateContext(ctx, &ResourceData{Backend: d}, meta)
	if err != nil {
		return fail(diag.FromErr(err))
	}
	if len(imported) != 1 || imported[0].Id() == "" {
		return fail(diag.FromErr(fmt.Errorf("the import found %d objects instead of one with an ID", len(imported))))
	}
	return r.result(d, imported[0].Backend.(*values).object(cty.NilVal), nil)
}

// State returns the object that d holds now, and its identity.
func (r *Resource) State(d *ResourceData) Result {
	v := d.Backend.(*values)
	return r.result(v, v.object(v.planned()), nil)
}

// ReadData runs the read of a data source.
func (r *Resource) ReadData(ctx context.Context, config cty.Value, meta any) Result {
	// The defaults belong to the configuration of a data source.
	planned, err := r.Plan(ctx, cty.NullVal(r.ImpliedType()), config, meta)
	if err != nil {
		return Result{State: cty.NullVal(r.ImpliedType()), Diagnostics: diag.FromErr(err)}
	}
	d := r.newValues(Values{Config: config, Plan: planned.Planned})
	diags := r.run(ctx, d, TimeoutRead, r.ReadContext, meta)
	if diags.HasError() {
		return r.result(d, cty.NullVal(r.ImpliedType()), diags)
	}
	// Terraform does not compare a data source with its configuration, so a read can fill in a configured block.
	state := d.object(planned.Planned)
	for name, s := range r.Schema {
		state = withAttr(state, name, s.filled(state.GetAttr(name)))
	}
	return r.result(d, state, diags)
}
