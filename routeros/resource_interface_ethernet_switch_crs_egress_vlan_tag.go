package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

/*
{
  ".id": "*2",
  "comment": "",
  "disabled": "false",
  "dynamic": "false",
  "tagged-ports": "ether1,ether2,ether3,ether4,ether5,ether6",
  "vlan-id": "100"
}
*/

// https://manual.mikrotik.com/docs/cli-reference/interface/ethernet/switch/egress-vlan-tag/
func ResourceInterfaceEthernetSwitchCrsEgressVlanTag() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/interface/ethernet/switch/egress-vlan-tag"),
		MetaId:           PropId(Id),

		KeyComment:  PropCommentRw,
		KeyDisabled: PropDisabledRw,
		KeyDynamic:  PropDynamicRo,
		"tagged_ports": {
			Type:     schema.TypeSet,
			Optional: true,
			Elem: &schema.Schema{
				Type: schema.TypeString,
			},
			Description: "Ports that are tagged in egress.",
		},
		KeyVlanId: PropVlanIdRw("VLAN ID which is tagged in egress.", false),
	}

	return &schema.Resource{
		Description: "Resource for managing CRS (Cloud Router Switch) series device properties.",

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
