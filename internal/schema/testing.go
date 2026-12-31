package schema

import (
	"context"

	"github.com/hashicorp/go-cty/cty"
)

// TestResourceData returns empty data for a test.
func (r *Resource) TestResourceData() *ResourceData { return r.NewData(Values{}) }

// TestResourceDataRaw returns the data of a create with a configuration, for a test.
func TestResourceDataRaw(t interface {
	Helper()
	Fatal(args ...any)
}, attributes map[string]*Schema, raw map[string]any) *ResourceData {
	t.Helper()
	r := &Resource{Schema: attributes}
	config := map[string]cty.Value{"id": cty.NullVal(cty.String)}
	for name, s := range attributes {
		value, err := s.fromGo(raw[name])
		if err != nil {
			t.Fatal(name, err)
		}
		if _, isBlock := s.Block(); isBlock && value.IsNull() {
			value = s.collection(nil)
		}
		config[name] = value
	}
	plan, err := r.Plan(context.Background(), cty.NullVal(r.ImpliedType()), cty.ObjectVal(config), nil)
	if err != nil {
		t.Fatal(err)
	}
	return r.NewData(Values{Plan: plan.Planned, Config: cty.ObjectVal(config)})
}
