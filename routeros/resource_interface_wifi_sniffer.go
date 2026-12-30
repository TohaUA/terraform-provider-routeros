package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// ResourceWifiSniffer manages /interface/wifi/sniffer on RouterOS 7.25.1+.
// https://manual.mikrotik.com/docs/7.25/cli-reference/interface/wifi/sniffer/
func ResourceWifiSniffer() *schema.Resource {
	return newAPI725Resource("/interface/wifi/sniffer", "singleton")
}
