package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// https://manual.mikrotik.com/docs/7.25/cli-reference/interface/eoipv6/
func ResourceInterfaceEoipv6() *schema.Resource {
	return newAPI725Resource("/interface/eoipv6", "list")
}
