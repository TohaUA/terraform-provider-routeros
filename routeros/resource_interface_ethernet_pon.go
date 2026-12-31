package routeros

import (
	"strings"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

const refusedBy726 = " RouterOS 7.26 and later refuse it: remove it from the configuration before you upgrade the router."

// ResourceInterfaceEthernetPon manages /interface/ethernet/pon on RouterOS 7.25.1+.
// https://manual.mikrotik.com/docs/7.25/cli-reference/interface/ethernet/pon/
func ResourceInterfaceEthernetPon() *schema.Resource {
	r := newAPI725Resource("/interface/ethernet/pon", "builtin")
	r.Schema[KeyDisabled] = &schema.Schema{
		Type:             schema.TypeBool,
		Optional:         true,
		Description:      "Whether the entry is disabled. Requires RouterOS 7.26 or later.",
		DiffSuppressFunc: AlwaysPresentNotUserProvided,
	}
	// RouterOS 7.26 moved these to the monitor command. The state can still have them from 7.25.
	for _, name := range []string{"status", "olt_max_mtu"} {
		r.Schema[name].Description += refusedBy726
		r.Schema[name].Deprecated = strings.TrimSpace(refusedBy726)
	}
	r.UpdateContext = schema.UpdateContextFunc(api725Guard(schema.CreateContextFunc(updateWithoutUnset(r.Schema, "status", "olt_max_mtu"))))
	return addOnuInputs(r, KeyDisabled)
}
