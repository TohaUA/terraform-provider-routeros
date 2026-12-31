package main

import (
	"testing"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

func TestDescribe(t *testing.T) {
	output := &schema.Schema{Type: schema.TypeList, MaxItems: 1, Elem: &schema.Resource{Schema: map[string]*schema.Schema{
		"network": {Type: schema.TypeString, Description: "The list (one)."},
		"silent":  {Type: schema.TypeString},
	}}}
	page := "\n- `network` (String)\n- `output` (List of Object) A group.\n\n### Nested Schema for `output`\n\nOptional:\n\n- `network` (String)\n- `silent` (String)\n\n" +
		"<a id=\"nestedblock--input\"></a>\n### Nested Schema for `input`\n\n- `network` (String)\n"
	want := "\n- `network` (String)\n- `output` (Block List, Max: 1) A group.\n\n### Nested Schema for `output`\n\nOptional:\n\n- `network` (String) The list (one).\n- `silent` (String)\n\n" +
		"<a id=\"nestedblock--input\"></a>\n### Nested Schema for `input`\n\n- `network` (String)\n"
	got := describe(page, "output", output)
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if again := describe(got, "output", output); again != want {
		t.Errorf("a second run changes the page:\n%s", again)
	}
}
