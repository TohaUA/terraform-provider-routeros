package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// ResourceRoutingIgmpProxy manages /routing/igmp-proxy on RouterOS 7.25.1+.
// https://manual.mikrotik.com/docs/7.25/cli-reference/routing/igmp-proxy/
func ResourceRoutingIgmpProxy() *schema.Resource {
	return newAPI725Resource("/routing/igmp-proxy", "singleton")
}
