package routeros

import (
	"fmt"
	"maps"
	"slices"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// testCheckRemoved checks an argument that is not configured any more. The state has zero with the SDK and nothing with the
// Framework.
func testCheckRemoved(address, attribute, zero string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if resource.TestCheckNoResourceAttr(address, attribute)(s) == nil {
			return nil
		}
		return resource.TestCheckResourceAttr(address, attribute, zero)(s)
	}
}

// refusedPlan returns what Terraform refuses in a plan without UnsafeToUseLegacyTypeSystem, see AssertPlanValid in
// https://github.com/hashicorp/terraform/blob/v1.17.3/internal/plans/objchange/plan_valid.go.
func refusedPlan(announced *tfprotov6.SchemaBlock, prior, config, planned cty.Value) (refused []string) {
	at := func(object cty.Value, name string) cty.Value {
		if object == cty.NilVal || object.IsNull() {
			return cty.NullVal(config.GetAttr(name).Type())
		}
		return object.GetAttr(name)
	}
	for _, a := range announced.Attributes {
		before, configured, plan := at(prior, a.Name), config.GetAttr(a.Name), planned.GetAttr(a.Name)
		switch {
		case a.WriteOnly:
			if !plan.IsNull() {
				refused = append(refused, a.Name+": a write-only value is in the plan")
			}
		case plan.RawEquals(configured), configured.IsNull() && a.Computed, !before.IsNull() && !configured.IsNull() && plan.RawEquals(before):
		default:
			refused = append(refused, fmt.Sprintf("%s: planned %#v for %#v, the state has %#v", a.Name, plan, configured, before))
		}
	}
	for _, b := range announced.BlockTypes {
		configured, plan := config.GetAttr(b.TypeName), planned.GetAttr(b.TypeName)
		if !configured.IsKnown() || configured.IsNull() || !configured.CanIterateElements() || configured.Type().IsObjectType() {
			continue
		}
		if !plan.IsKnown() || plan.IsNull() || plan.LengthInt() != configured.LengthInt() {
			refused = append(refused, fmt.Sprintf("%s: planned %#v for %#v", b.TypeName, plan, configured))
			continue
		}
		if !configured.Type().IsListType() {
			continue
		}
		var olds []cty.Value
		if before := at(prior, b.TypeName); !before.IsNull() {
			olds = before.AsValueSlice()
		}
		elements := plan.AsValueSlice()
		for i, element := range configured.AsValueSlice() {
			old := cty.NilVal
			if i < len(olds) {
				old = olds[i]
			}
			for _, inside := range refusedPlan(b.Block, old, element, elements[i]) {
				refused = append(refused, fmt.Sprintf("%s.%d.%s", b.TypeName, i, inside))
			}
		}
	}
	return refused
}

// lostInPlan returns the configured values that a plan with UnsafeToUseLegacyTypeSystem does not have. Terraform does not look
// then. Only an empty value for none, or one that DiffSuppressFunc or StateFunc takes for the same, can be missing.
func lostInPlan(attributes map[string]*schema.Schema, prior, config, planned cty.Value) (lost []string) {
	for name, s := range attributes {
		configured, plan := config.GetAttr(name), planned.GetAttr(name)
		before := cty.NullVal(configured.Type())
		if prior != cty.NilVal && !prior.IsNull() {
			before = prior.GetAttr(name)
		}
		if configured.IsNull() || s.WriteOnly || samePlan(plan, configured) ||
			(s.DiffSuppressFunc != nil || s.StateFunc != nil || s.Computed && samePlan(configured, cty.NullVal(configured.Type()))) && plan.RawEquals(before) {
			continue
		}
		block, isBlock := s.Elem.(*schema.Resource)
		switch {
		case s.Type == schema.TypeMap && !plan.IsKnown() && !configured.IsWhollyKnown():
		case s.Type == schema.TypeMap && plan.IsKnown() && !plan.IsNull():
			elements, wanted, old := plan.AsValueMap(), configured.AsValueMap(), map[string]cty.Value{}
			if !before.IsNull() {
				old = before.AsValueMap()
			}
			keys := maps.Clone(wanted)
			if keys == nil {
				keys = map[string]cty.Value{}
			}
			maps.Copy(keys, elements)
			for _, key := range slices.Sorted(maps.Keys(keys)) {
				element, planned := elements[key]
				value, ok := wanted[key]
				ok = ok && !value.IsNull() // null is absent
				had, hadOne := old[key]
				if planned == ok && (!ok || element.RawEquals(value)) || s.DiffSuppressFunc != nil && planned && hadOne && element.RawEquals(had) {
					continue
				}
				lost = append(lost, name+"."+key)
			}
		case isBlock && plan.IsKnown() && !plan.IsNull() && plan.LengthInt() == configured.LengthInt():
			var olds []cty.Value
			if !before.IsNull() && s.Type == schema.TypeList {
				olds = before.AsValueSlice()
			}
			elements := plan.AsValueSlice()
			for i, element := range configured.AsValueSlice() {
				old := cty.NilVal
				if i < len(olds) {
					old = olds[i]
				}
				found := s.Type == schema.TypeSet && slices.ContainsFunc(elements, func(e cty.Value) bool { return len(lostInPlan(block.Schema, old, element, e)) == 0 })
				if !found {
					for _, inside := range lostInPlan(block.Schema, old, element, elements[i]) {
						lost = append(lost, fmt.Sprintf("%s.%d.%s", name, i, inside))
					}
				}
			}
		default:
			lost = append(lost, fmt.Sprintf("%s: planned %#v for %#v, the state has %#v", name, plan, configured, before))
		}
	}
	return lost
}

// refusedResult returns the known planned values that a new state does not have, see AssertObjectCompatible.
func refusedResult(path string, planned, state cty.Value) (refused []string) {
	switch {
	case !planned.IsKnown():
		return nil
	case planned.IsNull() || state.IsNull() || planned.IsWhollyKnown() && !planned.Type().IsObjectType():
		if !planned.RawEquals(state) {
			refused = append(refused, fmt.Sprintf("%s: planned %#v, got %#v", path, planned, state))
		}
	case planned.Type().IsObjectType():
		for name := range planned.Type().AttributeTypes() {
			refused = append(refused, refusedResult(path+"."+name, planned.GetAttr(name), state.GetAttr(name))...)
		}
	case planned.Type().IsListType() && planned.LengthInt() == state.LengthInt():
		after := state.AsValueSlice()
		for i, element := range planned.AsValueSlice() {
			refused = append(refused, refusedResult(fmt.Sprintf("%s.%d", path, i), element, after[i])...)
		}
	}
	return refused
}
