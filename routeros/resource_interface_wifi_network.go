package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// ResourceWifiNetwork manages /interface/wifi/network on RouterOS 7.25.1+.
// https://manual.mikrotik.com/docs/7.25/cli-reference/interface/wifi/network/
func ResourceWifiNetwork() *schema.Resource {
	return newAPI725Resource("/interface/wifi/network", "list")
}
