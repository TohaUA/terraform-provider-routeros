package routeros

import (
	"fmt"
	"maps"
	"slices"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/go-cty/cty/convert"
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
		if configured.Type().IsObjectType() { // timeouts
			switch {
			case plan.RawEquals(configured):
			case plan.IsNull() || configured.IsNull() || !plan.IsKnown() || !configured.IsKnown():
				refused = append(refused, fmt.Sprintf("%s: planned %#v for %#v", b.TypeName, plan, configured))
			default:
				for _, inside := range refusedPlan(b.Block, at(prior, b.TypeName), configured, plan) {
					refused = append(refused, b.TypeName+"."+inside)
				}
			}
			continue
		}
		if !configured.IsKnown() || configured.IsNull() || !configured.CanIterateElements() {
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

// flagged checks a plan with UnsafeToUseLegacyTypeSystem, where Terraform does not look: it must need the flag, and it must not
// miss a configured value.
func flagged(r *schema.Resource, announced *tfprotov6.SchemaBlock, prior, config, planned cty.Value) []string {
	if len(refusedPlan(announced, prior, config, planned)) == 0 {
		return []string{"it has UnsafeToUseLegacyTypeSystem, but Terraform accepts it without"}
	}
	return lostInPlan(r.NewData(schema.Values{State: prior, Config: config}), "", r.Schema, prior, config, planned)
}

// lostInPlan returns the configured values that a plan does not have. Only an empty value for none, or one that
// DiffSuppressFunc or StateFunc takes for the same, can be missing.
func lostInPlan(d *schema.ResourceData, path string, attributes map[string]*schema.Schema, prior, config, planned cty.Value) (lost []string) {
	for name, s := range attributes {
		configured, plan := config.GetAttr(name), planned.GetAttr(name)
		before := cty.NullVal(configured.Type())
		if prior != cty.NilVal && !prior.IsNull() {
			before = prior.GetAttr(name)
		}
		if configured.IsNull() || s.WriteOnly || samePlan(plan, configured) || (plan.RawEquals(before) || !plan.IsKnown()) && meansTheSame(d, path+name, s, before, configured) {
			continue
		}
		block, isBlock := s.Elem.(*schema.Resource)
		switch {
		case s.Type == schema.TypeMap && !plan.IsKnown() && !configured.IsWhollyKnown():
		case s.Type == schema.TypeMap && plan.IsKnown():
			elements, wanted, old := map[string]cty.Value{}, configured.AsValueMap(), map[string]cty.Value{}
			if !plan.IsNull() {
				elements = plan.AsValueMap()
			}
			if !before.IsNull() {
				old = before.AsValueMap()
			}
			keys := map[string]cty.Value{}
			maps.Copy(keys, wanted)
			maps.Copy(keys, elements)
			for _, key := range slices.Sorted(maps.Keys(keys)) {
				element, value := orNull(elements, key), orNull(wanted, key) // null is absent
				if !element.RawEquals(value) && (!element.RawEquals(orNull(old, key)) || !suppresses(d, path+name+"."+key, s, element, value)) {
					lost = append(lost, path+name+"."+key)
				}
			}
		case isBlock && plan.IsKnown() && !plan.IsNull() && plan.LengthInt() == configured.LengthInt():
			var olds []cty.Value
			if !before.IsNull() && s.Type == schema.TypeList {
				olds = before.AsValueSlice()
			}
			elements := plan.AsValueSlice()
			for i, element := range configured.AsValueSlice() {
				old, inside := cty.NilVal, fmt.Sprintf("%s%s.%d.", path, name, i)
				if i < len(olds) {
					old = olds[i]
				}
				found := s.Type == schema.TypeSet && slices.ContainsFunc(elements, func(e cty.Value) bool { return len(lostInPlan(d, inside, block.Schema, old, element, e)) == 0 })
				if !found {
					lost = append(lost, lostInPlan(d, inside, block.Schema, old, element, elements[i])...)
				}
			}
		default:
			lost = append(lost, fmt.Sprintf("%s: planned %#v for %#v, the state has %#v", path+name, plan, configured, before))
		}
	}
	return lost
}

func orNull(elements map[string]cty.Value, key string) cty.Value {
	if value, ok := elements[key]; ok {
		return value
	}
	return cty.NullVal(cty.String)
}

func textOf(value cty.Value) string {
	if text, err := convert.Convert(value, cty.String); err == nil && text.IsKnown() && !text.IsNull() {
		return text.AsString()
	}
	return ""
}

func suppresses(d *schema.ResourceData, key string, s *schema.Schema, old, value cty.Value) bool {
	return s.DiffSuppressFunc != nil && s.DiffSuppressFunc(key, textOf(old), textOf(value), d)
}

// meansTheSame says that the state may keep its value although the configuration has another one.
func meansTheSame(d *schema.ResourceData, key string, s *schema.Schema, before, configured cty.Value) bool {
	_, isBlock := s.Elem.(*schema.Resource)
	switch {
	case !configured.IsWhollyKnown():
		return false
	case s.Computed && (s.Type == schema.TypeString || isBlock) && samePlan(configured, cty.NullVal(configured.Type())):
		return true // SDKv2 leaves the value to the router
	case isBlock || s.Type == schema.TypeMap: // element by element
		return false
	case s.StateFunc != nil && s.StateFunc(textOf(before)) == s.StateFunc(textOf(configured)):
		return true
	case !configured.Type().IsCollectionType():
		return suppresses(d, key, s, before, configured)
	}
	var old, wanted []cty.Value
	if !before.IsNull() {
		old = before.AsValueSlice()
	}
	wanted = configured.AsValueSlice()
	if len(old) != len(wanted) && !suppresses(d, key+".#", s, cty.NumberIntVal(int64(len(old))), cty.NumberIntVal(int64(len(wanted)))) {
		return false
	}
	none := cty.NullVal(cty.String)
	if s.Type == schema.TypeSet {
		differs := func(from, others []cty.Value) []cty.Value {
			return slices.DeleteFunc(slices.Clone(from), func(e cty.Value) bool { return slices.ContainsFunc(others, e.RawEquals) })
		}
		for i, element := range differs(old, wanted) {
			if !suppresses(d, fmt.Sprintf("%s.%d", key, i), s, element, none) {
				return false
			}
		}
		for i, element := range differs(wanted, old) {
			if !suppresses(d, fmt.Sprintf("%s.%d", key, i), s, none, element) {
				return false
			}
		}
		return true
	}
	for i := range max(len(old), len(wanted)) {
		a, b := none, none
		if i < len(old) {
			a = old[i]
		}
		if i < len(wanted) {
			b = wanted[i]
		}
		if !a.RawEquals(b) && !suppresses(d, fmt.Sprintf("%s.%d", key, i), s, a, b) {
			return false
		}
	}
	return true
}

// refusedResult returns the known planned values that a new state does not have, see assertValueCompatible in
// https://github.com/hashicorp/terraform/blob/v1.17.3/internal/plans/objchange/compatible.go.
func refusedResult(path string, planned, state cty.Value) (refused []string) {
	refuse := func() []string { return []string{fmt.Sprintf("%s: planned %#v, got %#v", path, planned, state)} }
	switch {
	case !planned.IsKnown():
		return nil
	case planned.IsNull() || state.IsNull() || planned.IsWhollyKnown() && !planned.Type().IsObjectType():
		if !planned.RawEquals(state) {
			return refuse()
		}
	case planned.Type().IsObjectType():
		for name := range planned.Type().AttributeTypes() {
			refused = append(refused, refusedResult(path+"."+name, planned.GetAttr(name), state.GetAttr(name))...)
		}
	case planned.Type().IsMapType():
		elements, after := planned.AsValueMap(), state.AsValueMap()
		for key, element := range elements {
			if value, ok := after[key]; ok {
				refused = append(refused, refusedResult(path+"."+key, element, value)...)
			} else {
				return refuse()
			}
		}
		if len(after) > len(elements) {
			return refuse()
		}
	case planned.Type().IsSetType(): // its unknown elements can turn out to be equal
		elements, after := planned.AsValueSlice(), state.AsValueSlice()
		fits := func(a, b cty.Value) bool { return len(refusedResult(path, a, b)) == 0 }
		if len(after) > len(elements) ||
			slices.ContainsFunc(elements, func(a cty.Value) bool {
				return !slices.ContainsFunc(after, func(b cty.Value) bool { return fits(a, b) })
			}) ||
			slices.ContainsFunc(after, func(b cty.Value) bool {
				return !slices.ContainsFunc(elements, func(a cty.Value) bool { return fits(a, b) })
			}) {
			return refuse()
		}
	case planned.LengthInt() != state.LengthInt():
		return refuse()
	default:
		after := state.AsValueSlice()
		for i, element := range planned.AsValueSlice() {
			refused = append(refused, refusedResult(fmt.Sprintf("%s.%d", path, i), element, after[i])...)
		}
	}
	return refused
}
