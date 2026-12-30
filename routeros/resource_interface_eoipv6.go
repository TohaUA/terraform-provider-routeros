package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// https://manual.mikrotik.com/docs/7.25/cli-reference/interface/eoipv6/
func ResourceInterfaceEoipv6() *schema.Resource {
	r := newAPI725Resource("/interface/eoipv6", "list")
	r.Schema[KeyActualMtu] = computedWhen(r.Schema[KeyActualMtu], KeyMtu)
	r.Schema[KeyLoopProtectStatus] = computedWhen(r.Schema[KeyLoopProtectStatus], KeyLoopProtect)
	return r
}
