package schema

import (
	"context"
	"reflect"
	"sort"
	"testing"

	"github.com/hashicorp/go-cty/cty"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
)

func hidden(_, _, _ string, _ *ResourceData) bool { return true }

func object(r *Resource, values map[string]cty.Value) cty.Value {
	all := map[string]cty.Value{}
	for name, t := range r.ImpliedType().AttributeTypes() {
		all[name] = cty.NullVal(t)
	}
	for name, value := range values {
		all[name] = value
	}
	return cty.ObjectVal(all)
}

func TestPlanOfOneAttribute(t *testing.T) {
	text, null, unknown := cty.StringVal, cty.NullVal(cty.String), cty.UnknownVal(cty.String)
	optional := &Schema{Type: TypeString, Optional: true}
	computed := &Schema{Type: TypeString, Optional: true, Computed: true}
	suppressed := &Schema{Type: TypeString, Optional: true, DiffSuppressFunc: hidden}
	byDefault := &Schema{Type: TypeString, Optional: true, Default: "d"}
	forced := &Schema{Type: TypeString, Optional: true, ForceNew: true}
	const created = "created"

	for name, tc := range map[string]struct {
		s             *Schema
		prior, config cty.Value // a NilVal prior is a create
		want          cty.Value
		outcome       string
	}{
		"new, set":                              {optional, cty.NilVal, text("a"), text("a"), created},
		"new, not set":                          {optional, cty.NilVal, null, null, created},
		"new, computed":                         {computed, cty.NilVal, null, unknown, created},
		"new, the router fills it in":           {suppressed, cty.NilVal, null, unknown, created},
		"new, default":                          {byDefault, cty.NilVal, null, text("d"), created},
		"changed":                               {optional, text("a"), text("b"), text("b"), "changed"},
		"removed":                               {optional, text("a"), null, null, "changed"},
		"removed, computed":                     {computed, text("a"), null, text("a"), "unchanged"},
		"removed, suppressed":                   {suppressed, text("a"), null, text("a"), "unchanged"},
		"suppressed change":                     {suppressed, text("a"), text("b"), text("a"), "unchanged"},
		"empty text, computed":                  {computed, text("a"), text(""), text("a"), "unchanged"},
		"empty in the state":                    {optional, text(""), null, text(""), "unchanged"},
		"empty in the configuration":            {optional, null, text(""), null, "unchanged"},
		"suppressed, nothing in the state":      {suppressed, null, text("b"), unknown, "unchanged"},
		"default, nothing in the state":         {byDefault, null, null, text("d"), "changed"},
		"empty default, nothing in the state":   {&Schema{Type: TypeString, Optional: true, Default: ""}, null, null, null, "unchanged"},
		"unknown":                               {optional, text("a"), unknown, unknown, "changed"},
		"replaced":                              {forced, text("a"), text("b"), text("b"), "replaced"},
		"not replaced by an empty value":        {forced, null, text(""), null, "unchanged"},
		"write-only":                            {&Schema{Type: TypeString, Optional: true, WriteOnly: true}, null, text("secret"), null, "unchanged"},
		"the state function takes them for one": {&Schema{Type: TypeString, Required: true, StateFunc: func(v any) string { return v.(string)[:1] }}, text("a"), text("ab"), text("a"), "unchanged"},
	} {
		t.Run(name, func(t *testing.T) {
			r := &Resource{Schema: map[string]*Schema{"x": tc.s}}
			prior := cty.NullVal(r.ImpliedType())
			if tc.prior != cty.NilVal {
				prior = object(r, map[string]cty.Value{"id": text("1"), "x": tc.prior})
			}
			plan, err := r.Plan(context.Background(), prior, object(r, map[string]cty.Value{"x": tc.config}), nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := plan.Planned.GetAttr("x"); !got.RawEquals(tc.want) {
				t.Errorf("planned %#v, want %#v", got, tc.want)
			}
			outcome := "changed"
			switch {
			case prior.IsNull():
				outcome = created
			case plan.Unchanged:
				outcome = "unchanged"
			case len(plan.RequiresReplace) != 0:
				outcome = "replaced"
			}
			if outcome != tc.outcome {
				t.Errorf("%s, want %s", outcome, tc.outcome)
			}
		})
	}
}

func TestPlanOfOtherAttributes(t *testing.T) {
	r := &Resource{
		Schema: map[string]*Schema{
			"row":    {Type: TypeString, Optional: true},
			"kept":   {Type: TypeString, Computed: true},
			"after":  {Type: TypeString, Computed: true, ComputedWhen: []string{"setting"}},
			"forced": {Type: TypeString, Optional: true, Computed: true, ForceNew: true, ComputedWhen: []string{"setting"}},

			"setting": {Type: TypeString, Optional: true},
		},
		OtherObjectWhen: []string{"row"},
	}
	text := cty.StringVal
	prior := object(r, map[string]cty.Value{
		"id": text("1"), "row": text("a"), "kept": text("k"), "after": text("x"), "forced": text("f"), "setting": text("s"),
	})
	for name, tc := range map[string]struct {
		row, setting string
		unknown      []string
	}{
		"no change":      {"a", "s", nil},
		"setting":        {"a", "t", []string{"after", "forced"}},
		"another object": {"b", "s", []string{"after", "forced", "id", "kept"}},
	} {
		t.Run(name, func(t *testing.T) {
			plan, err := r.Plan(context.Background(), prior, object(r, map[string]cty.Value{"row": text(tc.row), "setting": text(tc.setting)}), nil)
			if err != nil {
				t.Fatal(err)
			}
			var unknown []string
			for _, attribute := range []string{"after", "forced", "id", "kept"} {
				if !plan.Planned.GetAttr(attribute).IsKnown() {
					unknown = append(unknown, attribute)
				}
			}
			if !reflect.DeepEqual(unknown, tc.unknown) {
				t.Errorf("unknown %v, want %v", unknown, tc.unknown)
			}
			if len(plan.RequiresReplace) != 0 {
				t.Errorf("replaced because of %v", plan.RequiresReplace)
			}
		})
	}
}

// The router has "b" and "c" besides. routerServer takes "c" away, but the update must not take "b" for removed.
func TestApplyKeepsUnmanagedElements(t *testing.T) {
	elements := func(values ...string) cty.Value {
		all := map[string]cty.Value{}
		for _, name := range values {
			all[name] = cty.StringVal("1")
		}
		return cty.MapVal(all)
	}
	var seen map[string]any
	r := &Resource{
		Schema: map[string]*Schema{
			"m":       {Type: TypeMap, Optional: true, Elem: &Schema{Type: TypeString}, DiffSuppressFunc: func(_, _, new string, _ *ResourceData) bool { return new == "" }},
			"comment": {Type: TypeString, Optional: true},
		},
		UpdateContext: func(_ context.Context, d *ResourceData, _ any) diag.Diagnostics {
			seen = d.Get("m").(map[string]any)
			return nil
		},
	}
	prior := object(r, map[string]cty.Value{"id": cty.StringVal("1"), "m": elements("a", "b", "c")})
	config := object(r, map[string]cty.Value{"m": elements("a", "d")})
	plan, err := r.Plan(context.Background(), prior, config, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := plan.Planned.GetAttr("m"); !got.RawEquals(elements("a", "b", "c", "d")) {
		t.Errorf("planned %#v", got)
	}
	result := r.Apply(context.Background(), Values{State: prior, Plan: withAttr(plan.Planned, "m", elements("a", "b", "d")), Config: config, Removed: []string{"m.c"}}, nil)
	if result.Diagnostics.HasError() {
		t.Fatal(result.Diagnostics)
	}
	if want := map[string]any{"a": "1", "b": "1", "d": "1"}; !reflect.DeepEqual(seen, want) {
		t.Errorf("the update saw %v, want %v", seen, want)
	}
	if got := result.State.GetAttr("m"); !got.RawEquals(elements("a", "b", "d")) {
		t.Errorf("state %#v", got)
	}
}

// Terraform refuses a result that differs from the plan. After an error it takes what there is.
func TestApplyResult(t *testing.T) {
	for name, fails := range map[string]bool{"success": false, "failure": true} {
		t.Run(name, func(t *testing.T) {
			r := &Resource{Schema: map[string]*Schema{
				"x":        {Type: TypeString, Optional: true},
				"computed": {Type: TypeString, Computed: true},
				"secret":   {Type: TypeString, Optional: true, WriteOnly: true},
			}}
			r.CreateContext = func(_ context.Context, d *ResourceData, _ any) diag.Diagnostics {
				d.SetId("1")
				for name, value := range map[string]string{"x": "router", "computed": "c"} {
					if err := d.Set(name, value); err != nil {
						t.Error(err)
					}
				}
				if fails {
					return diag.Errorf("the router refused")
				}
				return nil
			}
			config := object(r, map[string]cty.Value{"x": cty.StringVal("mine"), "secret": cty.StringVal("secret")})
			plan, err := r.Plan(context.Background(), cty.NullVal(r.ImpliedType()), config, nil)
			if err != nil {
				t.Fatal(err)
			}
			result := r.Apply(context.Background(), Values{Plan: plan.Planned, Config: config}, nil)
			want := map[string]cty.Value{"id": cty.StringVal("1"), "x": cty.StringVal("mine"), "computed": cty.StringVal("c")}
			if fails {
				want["x"] = cty.StringVal("router")
			}
			if !result.State.RawEquals(object(r, want)) {
				t.Errorf("state %#v", result.State)
			}
			if result.Diagnostics.HasError() != fails {
				t.Errorf("diagnostics %v", result.Diagnostics)
			}
		})
	}
}

// The hook for the tests has to see each value that the plan promised without a configuration.
func TestStaleSeesWhatIsNotConfigured(t *testing.T) {
	defer func(former func(*Resource, string)) { Stale = former }(Stale)
	r := &Resource{
		Schema: map[string]*Schema{
			"read_only": {Type: TypeString, Computed: true},
			"filled":    {Type: TypeString, Optional: true, Computed: true},
			"set":       {Type: TypeString, Optional: true, Computed: true},
			"reset":     {Type: TypeString, Optional: true, Computed: true},
			"setting":   {Type: TypeString, Optional: true},
		},
		UpdateContext: func(_ context.Context, d *ResourceData, _ any) diag.Diagnostics {
			for _, name := range []string{"read_only", "filled", "set", "reset"} {
				if err := d.Set(name, "new"); err != nil {
					return diag.FromErr(err)
				}
			}
			return nil
		},
	}
	text := cty.StringVal
	prior := object(r, map[string]cty.Value{"id": text("1"), "read_only": text("old"), "filled": text("old"), "set": text("old"), "reset": text("old"), "setting": text("a")})
	config := object(r, map[string]cty.Value{"set": text("old"), "setting": text("b")})
	plan, err := r.Plan(context.Background(), prior, config, nil)
	if err != nil {
		t.Fatal(err)
	}
	var stale []string
	Stale = func(_ *Resource, attribute string) { stale = append(stale, attribute) }
	// A reset plans another value itself.
	r.Apply(context.Background(), Values{State: prior, Plan: withAttr(plan.Planned, "reset", text("default")), Config: config}, nil)
	if sort.Strings(stale); !reflect.DeepEqual(stale, []string{"filled", "read_only"}) {
		t.Errorf("stale %v", stale)
	}
}

// The answer to an update does not always have the values that the plan could not know.
func TestApplyReadsWhatTheUpdateDidNotSet(t *testing.T) {
	text := cty.StringVal
	for name, tc := range map[string]struct {
		update, read func(d *ResourceData) diag.Diagnostics
		want         string
		reads        int
		warnings     int
	}{
		"not set":      {read: func(d *ResourceData) diag.Diagnostics { return diag.FromErr(d.Set("after", "new")) }, want: "new", reads: 1},
		"set":          {update: func(d *ResourceData) diag.Diagnostics { return diag.FromErr(d.Set("after", "new")) }, want: "new"},
		"not reported": {want: "old", reads: 1},
		"failed read":  {read: func(*ResourceData) diag.Diagnostics { return diag.Errorf("no answer") }, want: "old", reads: 1, warnings: 1},
		"warning": {read: func(d *ResourceData) diag.Diagnostics {
			return append(diag.FromErr(d.Set("after", "new")), diag.Diagnostic{Severity: diag.Warning, Summary: "note", Detail: "no answer"})
		}, want: "new", reads: 1, warnings: 1},
		"gone": {read: func(d *ResourceData) diag.Diagnostics { d.SetId(""); return nil }, want: "old", reads: 1},
	} {
		t.Run(name, func(t *testing.T) {
			reads := 0
			call := func(f func(*ResourceData) diag.Diagnostics, d *ResourceData) diag.Diagnostics {
				if f == nil {
					return nil
				}
				return f(d)
			}
			r := &Resource{
				Schema: map[string]*Schema{
					"after":   {Type: TypeString, Computed: true, ComputedWhen: []string{"setting"}},
					"kept":    {Type: TypeString, Computed: true},
					"setting": {Type: TypeString, Optional: true},
				},
				UpdateContext: func(_ context.Context, d *ResourceData, _ any) diag.Diagnostics { return call(tc.update, d) },
				ReadContext: func(_ context.Context, d *ResourceData, _ any) diag.Diagnostics {
					reads++
					if err := d.Set("kept", "other"); err != nil {
						return diag.FromErr(err)
					}
					return call(tc.read, d)
				},
			}
			prior := object(r, map[string]cty.Value{"id": text("1"), "after": text("old"), "kept": text("k"), "setting": text("a")})
			config := object(r, map[string]cty.Value{"setting": text("b")})
			plan, err := r.Plan(context.Background(), prior, config, nil)
			if err != nil {
				t.Fatal(err)
			}
			result := r.Apply(context.Background(), Values{State: prior, Plan: plan.Planned, Config: config}, nil)
			want := object(r, map[string]cty.Value{"id": text("1"), "after": text(tc.want), "kept": text("k"), "setting": text("b")})
			if !result.State.RawEquals(want) {
				t.Errorf("state %#v", result.State)
			}
			if tc.warnings != 0 && (len(result.Diagnostics) == 0 || result.Diagnostics[0].Detail != "no answer") {
				t.Errorf("the warning is %v", result.Diagnostics)
			}
			if name == "warning" && (len(result.Diagnostics) == 0 || result.Diagnostics[0].Summary != "note") {
				t.Errorf("the warning of a read that worked is %v", result.Diagnostics)
			}
			if result.Diagnostics.HasError() || len(result.Diagnostics) != tc.warnings || reads != tc.reads {
				t.Errorf("%d reads, %v", reads, result.Diagnostics)
			}
		})
	}
}

// A value of the plan must not depend on another one: Terraform plans again when the unknown ones are known.
func TestPlanOfOneValueIgnoresTheOthers(t *testing.T) {
	text, null := cty.StringVal, cty.NullVal(cty.String)
	nested := map[string]*Schema{
		"network": {Type: TypeString, Optional: true}, "early": {Type: TypeString, Optional: true}, "late": {Type: TypeString, Optional: true},
	}
	list := func(network, early, late cty.Value) cty.Value {
		return cty.ListVal([]cty.Value{cty.ObjectVal(map[string]cty.Value{"network": network, "early": early, "late": late})})
	}
	r := &Resource{Schema: map[string]*Schema{
		"output": {Type: TypeList, Optional: true, Computed: true, Elem: &Resource{Schema: nested}},
		"empty":  {Type: TypeString, Optional: true},
		"other":  {Type: TypeString, Optional: true},
		"text":   {Type: TypeString, Optional: true},
		"args": {Type: TypeString, Optional: true, DiffSuppressFunc: func(_, _, _ string, d *ResourceData) bool {
			return !d.GetRawConfig().GetAttr("text").IsNull()
		}},
	}}
	prior := object(r, map[string]cty.Value{
		"id": text("1"), "output": list(text("n"), text(""), text("l")), "other": text("o"), "args": text("a"),
	})
	plan := func(network, other, replacement cty.Value) Plan {
		config := object(r, map[string]cty.Value{"output": list(network, null, text("l")), "empty": text(""), "other": other, "text": replacement})
		plan, err := r.Plan(context.Background(), prior, config, nil)
		if err != nil {
			t.Fatal(err)
		}
		if strict := r.IsStrict(prior, config, plan.Planned); strict {
			t.Error("the plan has values of the state that are not the configured ones, but it is called strict")
		}
		return plan
	}
	unknown := cty.UnknownVal(cty.String)
	first := plan(unknown, unknown, unknown).Planned
	for name, want := range map[string]cty.Value{"output": list(unknown, text(""), text("l")), "empty": null, "other": unknown, "args": unknown} {
		if got := first.GetAttr(name); !got.RawEquals(want) {
			t.Errorf("%s: planned %#v, want %#v", name, got, want)
		}
	}
	for _, network := range []cty.Value{text("n"), text("m"), text(""), null} {
		final := plan(network, text("o"), null).Planned
		if got := final.GetAttr("output").AsValueSlice()[0].GetAttr("early"); !got.RawEquals(text("")) {
			t.Errorf("network %#v: planned %#v for another argument", network, got)
		}
		if got := final.GetAttr("empty"); !got.IsNull() {
			t.Errorf("network %#v: planned %#v for an empty argument", network, got)
		}
	}
}

// What a failed update should have removed can still be on the router, unless the function knows better.
func TestFailedApplyKeepsWhatItShouldHaveRemoved(t *testing.T) {
	text := cty.StringVal
	elements := func(names ...string) cty.Value {
		all := map[string]cty.Value{}
		for _, name := range names {
			all[name] = text(name)
		}
		if len(all) == 0 {
			return cty.MapValEmpty(cty.String)
		}
		return cty.MapVal(all)
	}
	optional := func(valueType ValueType) *Schema { return &Schema{Type: valueType, Optional: true} }
	r := &Resource{
		Schema: map[string]*Schema{
			"text": optional(TypeString), "off": optional(TypeBool), "reset": optional(TypeBool), "changed": optional(TypeString),
			"some": {Type: TypeMap, Optional: true, Elem: &Schema{Type: TypeString}}, "all": {Type: TypeMap, Optional: true, Elem: &Schema{Type: TypeString}},
			"removed": optional(TypeString), "secret": {Type: TypeString, Optional: true, WriteOnly: true},
		},
		// The first command of two has worked.
		UpdateContext: func(_ context.Context, d *ResourceData, _ any) diag.Diagnostics {
			if err := d.Set("removed", ""); err != nil {
				return diag.FromErr(err)
			}
			return diag.Errorf("the second command failed")
		},
	}
	prior := object(r, map[string]cty.Value{
		"id": text("1"), "text": text("old"), "off": cty.False, "reset": cty.False, "changed": text("old"), "some": elements("a", "b"),
		"all": elements("a"), "removed": text("old"),
	})
	config := object(r, map[string]cty.Value{"changed": text("new"), "some": elements("a", "c"), "all": elements(), "secret": text("s")})
	plan, err := r.Plan(context.Background(), prior, config, nil)
	if err != nil {
		t.Fatal(err)
	}
	result := r.Apply(context.Background(), Values{State: prior, Plan: withAttr(plan.Planned, "reset", cty.True), Config: config}, nil)
	if !result.Diagnostics.HasError() {
		t.Fatal("the update did not fail")
	}
	want := object(r, map[string]cty.Value{
		"id": text("1"), "text": text("old"), "off": cty.False, "reset": cty.False, "changed": text("new"), "some": elements("a", "b", "c"),
		"all": elements("a"), "removed": text(""),
	})
	for name := range r.Schema {
		if got := result.State.GetAttr(name); !got.RawEquals(want.GetAttr(name)) {
			t.Errorf("%s = %#v, want %#v", name, got, want.GetAttr(name))
		}
	}
}
