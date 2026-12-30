package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

/*
{
  ".id": "*2",
  "disabled": "false",
  "invalid": "false",
  "ports": "ether1",
  "switch": "switch1",
  "vlan-id": "0"
}
*/

// https://manual.mikrotik.com/docs/bridging-and-switching/switch-chip-features/#vlan-table
func ResourceInterfaceEthernetSwitchVlan() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/interface/ethernet/switch/vlan"),
		MetaId:           PropId(Id),

		KeyComment:  PropCommentRw,
		KeyDisabled: PropDisabledRw,
		"independent_learning": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "Whether to use shared-VLAN-learning (SVL) or independent-VLAN-learning (IVL).",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyInvalid: PropInvalidRo,
		"ports": {
			Type:        schema.TypeList,
			Required:    true,
			Description: "Interface member list for the respective VLAN.",
			Elem: &schema.Schema{
				Type:             schema.TypeString,
				DiffSuppressFunc: AlwaysPresentNotUserProvided,
			},
		},
		"switch": {
			Type:        schema.TypeString,
			Required:    true,
			Description: "Name of the switch for which the respective VLAN entry is intended for.",
		},
		KeyVlanId: PropVlanIdRw("The VLAN ID for certain switch port configurations.", false),
	}

	return &schema.Resource{
		CreateContext: DefaultCreate(resSchema),
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: DefaultUpdate(resSchema),
		DeleteContext: DefaultDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema: resSchema,
	}
}
