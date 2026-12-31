package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// ResourcePort manages /port on RouterOS 7.25.1+.
// https://manual.mikrotik.com/docs/7.25/cli-reference/port/
func ResourcePort() *schema.Resource {
	r := newAPI725Resource("/port", "builtin")
	r.Schema["line_state"].ComputedWhen = []string{"dtr", "rts"}
	return r
}
