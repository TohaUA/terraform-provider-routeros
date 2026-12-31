package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// ResourceIpv6DhcpServerBinding manages /ipv6/dhcp-server/binding on RouterOS 7.25.1+.
// https://manual.mikrotik.com/docs/7.25/cli-reference/ipv6/dhcp-server/binding/
func ResourceIpv6DhcpServerBinding() *schema.Resource {
	return newAPI725Resource("/ipv6/dhcp-server/binding", "list")
}
