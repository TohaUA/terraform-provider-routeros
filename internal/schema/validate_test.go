package schema

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/go-cty/cty"
)

func validate(r *Resource, values map[string]cty.Value) string {
	var text []string
	for _, d := range r.Validate(context.Background(), object(r, values)) {
		text = append(text, d.Summary+" "+d.Detail)
	}
	return strings.Join(text, "\n")
}

func TestConfiguredIDIsRefused(t *testing.T) {
	r := &Resource{Schema: map[string]*Schema{"x": {Type: TypeString, Optional: true}}}
	own := &Resource{Schema: map[string]*Schema{"id": {Type: TypeString, Optional: true}}}
	for name, tc := range map[string]struct {
		r    *Resource
		id   cty.Value
		want bool
	}{
		"none":                       {r, cty.NullVal(cty.String), false},
		"a value":                    {r, cty.StringVal("*1"), true},
		"an empty value":             {r, cty.StringVal(""), true},
		"unknown":                    {r, cty.UnknownVal(cty.String), true},
		"the resource declares `id`": {own, cty.StringVal("*1"), false},
	} {
		if got := validate(tc.r, map[string]cty.Value{"id": tc.id}); strings.Contains(got, "Invalid or unknown key") != tc.want || !tc.want && got != "" {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestTimeoutThatIsNoDuration(t *testing.T) {
	minute := time.Minute
	r := &Resource{Schema: map[string]*Schema{}, Timeouts: &ResourceTimeout{Create: &minute, Delete: &minute}}
	for name, tc := range map[string]struct {
		create cty.Value
		want   string
	}{
		"none":           {cty.NullVal(cty.String), ""},
		"a duration":     {cty.StringVal("1h30m"), ""},
		"unknown":        {cty.UnknownVal(cty.String), ""},
		"words":          {cty.StringVal("10 minutes"), `Error parsing "create" timeout`},
		"without a unit": {cty.StringVal("10"), `Error parsing "create" timeout`},
		"empty":          {cty.StringVal(""), `Error parsing "create" timeout`},
	} {
		got := validate(r, map[string]cty.Value{timeoutsBlock: cty.ObjectVal(map[string]cty.Value{"create": tc.create, "delete": cty.NullVal(cty.String)})})
		if !strings.Contains(got, tc.want) || tc.want == "" && got != "" {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}
