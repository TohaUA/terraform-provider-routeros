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
