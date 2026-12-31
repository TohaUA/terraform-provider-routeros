package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// ResourceInterfacePwrLine manages /interface/pwr-line on RouterOS 7.25.1+.
// https://manual.mikrotik.com/docs/7.25/cli-reference/interface/pwr-line/
func ResourceInterfacePwrLine() *schema.Resource {
	r := newAPI725Resource("/interface/pwr-line", "builtin")
	r.Schema[KeyLoopProtectStatus] = computedWhen(r.Schema[KeyLoopProtectStatus], KeyLoopProtect)
	return r
}
