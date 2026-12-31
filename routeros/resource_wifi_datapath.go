package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
{
    ".id": "*1",
    "bridge": "lan",
    "bridge-cost": "1",
    "bridge-horizon": "none",
    "client-isolation": "true",
    "disabled": "false",
    "interface-list": "LAN",
    "name": "datapath1",
    "vlan-id": "1"
}
*/

// https://manual.mikrotik.com/docs/cli-reference/interface/wifi/datapath/
func ResourceWifiDatapath() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/interface/wifi/datapath"),
		MetaId:           PropId(Id),

		"batman_adv": batmanAdv(),
		"bridge": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Bridge interface to add the interface as a bridge port.",
		},
		"bridge_cost": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Spanning tree protocol cost of the bridge port.",
		},
		"bridge_horizon": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Bridge horizon to use when adding as a bridge port.",
		},
		"client_isolation": {
			Type:        schema.TypeBool,
			Optional:    true,
			Description: "An option to toggle communication between clients connected to the same AP.",
		},
		KeyComment:  PropCommentRw,
		KeyDisabled: PropDisabledRw,
		"interface_list": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "List to which add the interface as a member.",
		},
		KeyName: PropName("Name of the datapath."),
		"traffic_processing": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Where the traffic of a CAP interface is processed: `on-cap` - the CAP forwards it, `on-capsman` - the CAP sends it unencrypted to CAPsMAN.",
			ValidateFunc:     validation.StringInSlice([]string{"on-cap", "on-capsman"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyVlanId: PropVlanIdRw("Default VLAN ID to assign to client devices connecting to this interface.", false),
	}

	resSchema[MetaSetUnsetFields] = PropSetUnsetFields("batman_adv")

	return unsetRemoved(protectWifi7Inputs(&schema.Resource{
		Description: wifiDescription(wifiRemovedAttribute, "`disabled`"),

		CreateContext: DefaultCreate(resSchema),
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: DefaultUpdate(resSchema),
		DeleteContext: DefaultDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		CustomizeDiff: require726CustomizeDiff("batman_adv"),

		Schema: resSchema,
	}, []string{"batman_adv"}))
}
