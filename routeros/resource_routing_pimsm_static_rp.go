package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// ResourceRoutingPimsmStaticRp manages /routing/pimsm/static-rp on RouterOS 7.25.1+.
// https://manual.mikrotik.com/docs/7.25/cli-reference/routing/pimsm/static-rp/
func ResourceRoutingPimsmStaticRp() *schema.Resource {
	r := newAPI725Resource("/routing/pimsm/static-rp", "list")
	r.Schema[KeyInactive] = computedWhen(r.Schema[KeyInactive], KeyDisabled)
	return r
}
