package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// ResourceInterfaceEthernetPoe manages /interface/ethernet/poe on RouterOS 7.25.1+.
// https://manual.mikrotik.com/docs/7.25/cli-reference/interface/ethernet/poe/
func ResourceInterfaceEthernetPoe() *schema.Resource {
	return newAPI725Resource("/interface/ethernet/poe", "builtin")
}
