package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// ResourceRoutingPimsmIgmpInterfaceTemplate manages /routing/pimsm/igmp-interface-template on RouterOS 7.25.1+.
// https://manual.mikrotik.com/docs/7.25/cli-reference/routing/pimsm/igmp-interface-template/
func ResourceRoutingPimsmIgmpInterfaceTemplate() *schema.Resource {
	return newAPI725Resource("/routing/pimsm/igmp-interface-template", "list")
}
