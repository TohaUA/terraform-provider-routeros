package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// ResourceRoutingPimsmInstance manages /routing/pimsm/instance on RouterOS 7.25.1+.
// https://manual.mikrotik.com/docs/7.25/cli-reference/routing/pimsm/instance/
func ResourceRoutingPimsmInstance() *schema.Resource {
	r := newAPI725Resource("/routing/pimsm/instance", "list")
	r.Schema[KeyInactive] = computedWhen(r.Schema[KeyInactive], KeyDisabled)
	return r
}
