package schema

import (
	"context"
	"testing"

	"github.com/hashicorp/go-cty/cty"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
)

// An output that shows a whole list must not change with the library.
func TestEmptyValuesInsideBlocks(t *testing.T) {
	row := &Resource{Schema: map[string]*Schema{
		"name":    {Type: TypeString, Computed: true, Optional: true},
		"comment": {Type: TypeString, Computed: true, Optional: true},
		"dynamic": {Type: TypeBool, Computed: true},
	}}
	read := func(_ context.Context, d *ResourceData, _ any) diag.Diagnostics {
		d.SetId("*1")
		return diag.FromErr(d.Set("rows", []any{map[string]any{"name": "a"}}))
	}
	rowOf := func(comment, dynamic cty.Value) cty.Value {
		return cty.ListVal([]cty.Value{cty.ObjectVal(map[string]cty.Value{
			"name": cty.StringVal("a"), "comment": comment, "dynamic": dynamic,
		})})
	}
	zeros := rowOf(cty.StringVal(""), cty.False)
	nulls := rowOf(cty.NullVal(cty.String), cty.NullVal(cty.Bool))

	source := &Resource{ReadContext: read, Schema: map[string]*Schema{"rows": {Type: TypeList, Computed: true, Elem: row}}}
	config := cty.ObjectVal(map[string]cty.Value{"id": cty.NullVal(cty.String), "rows": cty.NullVal(source.Schema["rows"].AttributeType())})
	result := source.ReadData(context.Background(), config, nil)
	if got := result.State.GetAttr("rows"); !got.RawEquals(zeros) {
		t.Errorf("a data source has %#v", got)
	}

	for _, kind := range []ValueType{TypeList, TypeSet} {
		managed := &Resource{ReadContext: read, Schema: map[string]*Schema{"rows": {Type: kind, Optional: true, Elem: row}}}
		for _, prior := range []cty.Value{zeros, nulls} {
			if kind == TypeSet {
				prior = cty.SetVal(prior.AsValueSlice())
			}
			state := cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal("*1"), "rows": prior})
			if got := managed.Read(context.Background(), Values{State: state}, nil).State.GetAttr("rows"); !got.RawEquals(prior) {
				t.Errorf("a refresh changes %#v to %#v", prior, got)
			}
		}
	}
}

// The blocks of routeros_ip_firewall are the filter and the result.
func TestDataSourceFillsConfiguredBlock(t *testing.T) {
	source := &Resource{
		ReadContext: func(_ context.Context, d *ResourceData, _ any) diag.Diagnostics {
			filter := d.Get("rules.0.filter")
			return diag.FromErr(d.Set("rules", []any{map[string]any{"filter": filter, "name": "a"}, map[string]any{"name": "b"}}))
		},
		Schema: map[string]*Schema{"rules": {Type: TypeList, Optional: true, Computed: true, Elem: &Resource{Schema: map[string]*Schema{
			"filter": {Type: TypeMap, Optional: true, Elem: &Schema{Type: TypeString}},
			"name":   {Type: TypeString, Computed: true},
		}}}},
	}
	filter := cty.MapVal(map[string]cty.Value{"comment": cty.StringVal("c")})
	rule := func(filter, name cty.Value) cty.Value {
		return cty.ObjectVal(map[string]cty.Value{"filter": filter, "name": name})
	}
	config := cty.ObjectVal(map[string]cty.Value{
		"id": cty.NullVal(cty.String), "rules": cty.ListVal([]cty.Value{rule(filter, cty.NullVal(cty.String))}),
	})
	result := source.ReadData(context.Background(), config, nil)
	want := cty.ListVal([]cty.Value{rule(filter, cty.StringVal("a")), rule(cty.MapValEmpty(cty.String), cty.StringVal("b"))})
	if got := result.State.GetAttr("rules"); len(result.Diagnostics) != 0 || !got.RawEquals(want) {
		t.Errorf("got %#v, %v", got, result.Diagnostics)
	}
}
