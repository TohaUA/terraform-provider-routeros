package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// ResourceRoutingPimsmInterfaceTemplate manages /routing/pimsm/interface-template on RouterOS 7.25.1+.
// https://manual.mikrotik.com/docs/7.25/cli-reference/routing/pimsm/interface-template/
func ResourceRoutingPimsmInterfaceTemplate() *schema.Resource {
	r := newAPI725Resource("/routing/pimsm/interface-template", "list")
	r.Schema[KeyInactive] = computedWhen(r.Schema[KeyInactive], KeyDisabled)
	return r
}
