package schema

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/go-cty/cty"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
)

// Validate checks a configuration. An unknown value is checked later, when Terraform knows it.
func (r *Resource) Validate(ctx context.Context, config cty.Value) diag.Diagnostics {
	v := validator{config: config, r: r}
	v.object(r.Schema, config, nil, "")
	v.id()
	v.timeouts()
	for _, f := range r.ValidateRawResourceConfigFuncs {
		var resp ValidateResourceConfigFuncResponse
		f(ctx, ValidateResourceConfigFuncRequest{RawConfig: config}, &resp)
		v.diags = append(v.diags, resp.Diagnostics...)
	}
	return v.diags
}

type validator struct {
	r      *Resource
	config cty.Value
	diags  diag.Diagnostics
}

func (v *validator) fail(path cty.Path, summary, detail string) {
	v.diags = append(v.diags, diag.Diagnostic{Severity: diag.Error, Summary: summary, Detail: detail, AttributePath: path})
}

// id refuses the ID of a resource that does not declare it. Terraform can configure it all the same: the schema has it as Optional.
func (v *validator) id() {
	if v.r.Schema["id"] == nil && v.config.Type().HasAttribute("id") && !v.config.GetAttr("id").IsNull() {
		v.fail(cty.GetAttrPath("id"), "Invalid or unknown key", "Only the provider sets `id`. Remove it from the configuration.")
	}
}

func (v *validator) timeouts() {
	if !v.config.Type().HasAttribute(timeoutsBlock) || !isObject(v.config.GetAttr(timeoutsBlock)) {
		return
	}
	block := v.config.GetAttr(timeoutsBlock).AsValueMap()
	for _, name := range slices.Sorted(maps.Keys(block)) {
		if block[name].IsNull() || !block[name].IsKnown() {
			continue
		}
		if _, err := time.ParseDuration(block[name].AsString()); err != nil {
			v.fail(cty.GetAttrPath(timeoutsBlock).GetAttr(name), fmt.Sprintf("Error parsing %q timeout", name), err.Error())
		}
	}
}

func (v *validator) object(attributes map[string]*Schema, object cty.Value, path cty.Path, prefix string) {
	for _, name := range slices.Sorted(maps.Keys(attributes)) {
		s := attributes[name]
		value := object.GetAttr(name)
		at := append(slices.Clone(path), cty.GetAttrStep{Name: name})
		v.together(s, prefix+name, value, at)
		if value.IsNull() || !value.IsKnown() {
			continue
		}
		v.value(s, name, value, at, prefix+name)
	}
}

func (v *validator) value(s *Schema, name string, value cty.Value, path cty.Path, key string) {
	if s.Type == TypeInt && !isInt64(value.AsBigFloat()) {
		problem := "Attribute must be a whole number"
		if !s.Sensitive {
			got, _ := value.AsBigFloat().Float64()
			problem += fmt.Sprintf(", got %v", got)
		}
		v.fail(path, problem, "")
		return
	}
	if s.Type == TypeList || s.Type == TypeSet {
		count := value.LengthInt()
		block, isBlock := s.Elem.(*Resource)
		if isBlock && count == 0 {
			return // the block is not there
		}
		if s.MaxItems > 0 && count > s.MaxItems {
			v.fail(path, "Too many list items", fmt.Sprintf("Attribute %s supports %d item maximum, but config has %d declared.", name, s.MaxItems, count))
		}
		if s.MinItems > 0 && count < s.MinItems {
			v.fail(path, "Not enough list items", fmt.Sprintf("Attribute %s requires %d item minimum, but config has only %d declared.", name, s.MinItems, count))
		}
		for i, element := range value.AsValueSlice() {
			at := append(slices.Clone(path), cty.IndexStep{Key: cty.NumberIntVal(int64(i))})
			if s.Type == TypeSet {
				at = path // the path of a set element would show its value
			}
			switch {
			case element.IsNull():
				v.fail(at, "Null value found in list", "Null values are not allowed for this attribute value.")
			case !element.IsKnown():
			case isBlock:
				v.object(block.Schema, element, at, fmt.Sprintf("%s.%d.", key, i))
			default:
				v.value(s.elem(), name, element, at, key)
			}
		}
	}
	if !value.IsWhollyKnown() {
		return
	}
	converted := s.toGo(value)
	if s.ValidateFunc != nil {
		warnings, errs := s.ValidateFunc(converted, name)
		for _, warning := range warnings {
			v.diags = append(v.diags, diag.Diagnostic{Severity: diag.Warning, Summary: warning, AttributePath: path})
		}
		for _, err := range errs {
			v.fail(path, err.Error(), "")
		}
	}
	if s.ValidateDiagFunc != nil {
		for _, d := range s.ValidateDiagFunc(converted, path) {
			if len(d.AttributePath) == 0 {
				d.AttributePath = path
			}
			v.diags = append(v.diags, d)
		}
	}
}

// configured says whether the configuration sets a key. An unknown value can still turn out to be null.
func (v *validator) configured(key string) (set, known bool) {
	d := v.r.newValues(Values{Config: v.config})
	_, value := d.lookup(v.config, key)
	switch {
	case value == cty.NilVal || value.IsNull():
		return false, true
	case !value.IsKnown():
		return false, false
	case value.Type().IsCollectionType() && value.Type().ElementType().IsObjectType():
		return value.LengthInt() != 0, true
	}
	return true, true
}

// together checks the attributes that need or exclude each other.
func (v *validator) together(s *Schema, key string, value cty.Value, path cty.Path) {
	set, _ := v.configured(key)
	list := func(keys []string) string { return "`" + strings.Join(keys, ",") + "`" }

	if set {
		for _, other := range s.ConflictsWith {
			if conflicts, _ := v.configured(other); conflicts && other != key {
				v.fail(path, "Conflicting configuration arguments", fmt.Sprintf("%q: conflicts with %s", key, other))
			}
		}
		for _, other := range s.RequiredWith {
			if present, known := v.configured(other); !present && known {
				all := slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(s.RequiredWith), key))))
				v.fail(path, "Missing required argument", fmt.Sprintf("%q: all of %s must be specified", key, list(all)))
				break
			}
		}
	}

	count := func(keys []string) (given []string, unknown bool) {
		for _, other := range slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(keys), key)))) {
			present, known := v.configured(other)
			if present {
				given = append(given, other)
			}
			unknown = unknown || !known
		}
		return given, unknown
	}
	if len(s.ExactlyOneOf) != 0 {
		all := slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(s.ExactlyOneOf), key))))
		given, unknown := count(s.ExactlyOneOf)
		switch {
		case len(given) > 1:
			v.fail(path, "Invalid combination of arguments", fmt.Sprintf("%q: only one of %s can be specified, but %s were specified.", key, list(all), list(given)))
		case len(given) == 0 && !unknown:
			v.fail(path, "Invalid combination of arguments", fmt.Sprintf("%q: one of %s must be specified", key, list(all)))
		}
	}
	if len(s.AtLeastOneOf) != 0 {
		if given, unknown := count(s.AtLeastOneOf); len(given) == 0 && !unknown {
			all := slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(s.AtLeastOneOf), key))))
			v.fail(path, "Missing required argument", fmt.Sprintf("%q: one of %s must be specified", key, list(all)))
		}
	}
}
