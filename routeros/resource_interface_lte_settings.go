package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// ResourceInterfaceLteSettings manages /interface/lte/settings on RouterOS 7.25.1+.
// https://manual.mikrotik.com/docs/7.25/cli-reference/interface/lte/settings/
func ResourceInterfaceLteSettings() *schema.Resource {
	return newAPI725Resource("/interface/lte/settings", "singleton")
}
