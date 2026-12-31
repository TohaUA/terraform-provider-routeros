package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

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
	return addOnuInputs(r, KeyDisabled)
}
