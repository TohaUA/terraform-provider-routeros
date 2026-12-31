package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// https://manual.mikrotik.com/docs/7.25/cli-reference/interface/lte/run-modem-update/
func ResourceInterfaceLteRunModemUpdate() *schema.Resource {
	return newAPI725Action("/interface/lte/run-modem-update")
}
