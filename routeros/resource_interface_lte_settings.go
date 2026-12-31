package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// ResourceInterfaceLteSettings manages /interface/lte/settings on RouterOS 7.25.1+.
// https://manual.mikrotik.com/docs/7.25/cli-reference/interface/lte/settings/
func ResourceInterfaceLteSettings() *schema.Resource {
	r := newAPI725Resource("/interface/lte/settings", "singleton")
	r.Schema["external_antenna_selected"] = computedWhen(r.Schema["external_antenna_selected"], "external_antenna")
	return r
}
