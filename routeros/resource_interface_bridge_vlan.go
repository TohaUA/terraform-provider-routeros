package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

/*
[
  {
    ".id": "*1",
    "bridge": "bridge",
    "comment": "Management",
    "current-tagged": "bridge,ether2,ether3",
    "current-untagged": "",
    "disabled": "false",
    "dynamic": "false",
    "tagged": "ether2,ether4,ether5,bridge,ether3",
    "untagged": "",
    "vlan-ids": "2"
  },
  {...}
]
*/

// ResourceInterfaceBridgeVlan https://manual.mikrotik.com/docs/bridging-and-switching/#bridge-vlan-filtering
func ResourceInterfaceBridgeVlan() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/interface/bridge/vlan"),
		MetaId:           PropId(Id),
		MetaSkipFields:   PropSkipFields("debug_info"),

		"bridge": {
			Type:        schema.TypeString,
			Required:    true,
			Description: "The bridge interface which the respective VLAN entry is intended for.",
		},
		KeyComment: PropCommentRw,
		"current_tagged": {
			Type:         schema.TypeList,
			Computed:     true,
			ComputedWhen: []string{"bridge", KeyDisabled, "tagged", "untagged", "vlan_ids"},
			Elem: &schema.Schema{
				Type: schema.TypeString,
			},
		},
		"current_untagged": {
			Type:         schema.TypeList,
			Computed:     true,
			ComputedWhen: []string{"bridge", KeyDisabled, "tagged", "untagged", "vlan_ids"},
			Elem: &schema.Schema{
				Type: schema.TypeString,
			},
		},
		KeyDisabled: PropDisabledRw,
		KeyDynamic:  PropDynamicRo,
		"managed": {
			Type:     schema.TypeBool,
			Computed: true,
			Description: "Read-only status flag reported by RouterOS 7.24 showing whether the bridge VLAN entry is " +
				"managed by another subsystem. The property is not described in the MikroTik documentation and is " +
				"exposed here only so that it stops being dropped during the schema conversion.",
		},
		"mvrp_forbidden": {
			Type:     schema.TypeList,
			Optional: true,
			Elem: &schema.Schema{
				Type: schema.TypeString,
			},
			Description:      "Ports that ignore all MRP messages and remains Not Registered (MT), as well as disables applicant from declaring specific VLAN ID (available since RouterOS 7.15).",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"tagged": {
			Type:     schema.TypeSet,
			Optional: true,
			Elem: &schema.Schema{
				Type: schema.TypeString,
			},
			Description: "Interface list with a VLAN tag adding action in egress. E.g. " +
				"`tagged = [\"ether1\", \"ether2\"]`.",
		},
		"untagged": {
			Type:     schema.TypeSet,
			Optional: true,
			Elem: &schema.Schema{
				Type: schema.TypeString,
			},
			Description: "Interface list with a VLAN tag removing action in egress. E.g. " +
				"`untagged = [\"ether3\", \"ether4\"]`.",
		},
		"vlan_ids": {
			Type:     schema.TypeSet,
			Required: true,
			Elem: &schema.Schema{
				Type: schema.TypeString,
			},
			Description: "The list of VLAN IDs for certain port configuration. Each item is a VLAN ID or a VLAN ID range. E.g. `vlan_ids = [\"100-115\", " +
				"\"120\", \"122\", \"128-130\"]`.",
		},
	}

	return &schema.Resource{
		CreateContext: DefaultCreate(resSchema),
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: DefaultUpdate(resSchema),
		DeleteContext: DefaultDelete(resSchema),
		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema:        resSchema,
		SchemaVersion: 1,
	}
}
