package routeros

import (
	"context"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
???
*/

// https://manual.mikrotik.com/docs/bridging-and-switching/switch-chip-features/#rule-table
func ResourceInterfaceEthernetSwitchRule() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/interface/ethernet/switch/rule"),
		MetaId:           PropId(Id),

		KeyComment:  PropCommentRw,
		KeyDisabled: PropDisabledRw,
		KeyDynamic:  PropDynamicRo,
		// The rule did not fit into the switch chip, where a rule with more conditions takes more space.
		KeyInvalid: computedWhen(PropInvalidRo, KeyDisabled, "switch", "dst_address", "dst_address6", "dst_mac_address", "dst_port", "dscp", "flow_label", "mac_protocol", "ports", "protocol",
			"src_address", "src_address6", "src_mac_address", "src_port", "traffic_class", "vlan_header", KeyVlanId, "vlan_priority"),

		"copy_to_cpu": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "Clones the matching packet and " +
				"sends it to the CPU.",
		},
		"dst_address": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Matching destination IP address and mask.",
		},
		"dst_address6": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Matching destination IPv6 address and mask.",
		},
		"dst_mac_address": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Matching destination MAC address and mask.",
		},
		"dst_port": {
			Type:         schema.TypeInt,
			Optional:     true,
			Description:  "Matching destination protocol port number.",
			ValidateFunc: Validation64k,
		},
		"dscp": {
			Type:         schema.TypeInt,
			Optional:     true,
			Description:  "Matching DSCP field of the packet.",
			ValidateFunc: validation.IntBetween(0, 63),
		},
		"flow_label": {
			Type:         schema.TypeInt,
			Optional:     true,
			Description:  "Matching IPv6 flow label.",
			ValidateFunc: validation.IntBetween(0, 1048575),
		},
		"mac_protocol": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Matching particular MAC protocol specified by protocol name or number (skips VLAN tags if any).",
		},
		"mirror": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "Clones the matching packet and sends it to " +
				"the mirror-target port.",
		},
		"mirror_ports": {
			Type:     schema.TypeSet,
			Optional: true,
			Description: "Selects multiple mirroring target ports, only available on 88E6393X switch chip. " +
				"Matched packets in the ACL rule will be copied and sent to selected ports.",
			Elem: &schema.Schema{
				Type:             schema.TypeString,
				DiffSuppressFunc: AlwaysPresentNotUserProvided,
			}},
		"new_dst_ports": {
			Type:     schema.TypeSet,
			Optional: true,
			Description: "Changes the destination port as specified, multiple ports allowed, including a switch CPU port. An empty " +
				"setting will drop the packet. When the parameter is not used, the packet will be accepted.",
			Elem: &schema.Schema{
				Type:             schema.TypeString,
				DiffSuppressFunc: AlwaysPresentNotUserProvided,
			},
		},
		"new_vlan_id": {
			Type:     schema.TypeInt,
			Optional: true,
			Description: "Changes the VLAN ID to the specified value or adds a new VLAN tag if one was not already present " +
				"(the property only applies to the Marvell Prestera, Atheros8316 and 88E6393X switch chips). On Marvell Prestera and 88E6393X " +
				"it requires vlan-filtering=yes on the bridge.",
			ValidateFunc:     validation.IntBetween(0, 4094),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"new_vlan_priority": {
			Type:     schema.TypeInt,
			Optional: true,
			Description: "Changes the VLAN priority field (priority code point, the property only applies to Marvell Prestera, Atheros8327, QCA8337 " +
				"and Atheros8316 switch chips). On Marvell Prestera it requires vlan-filtering=yes on the bridge.",
			ValidateFunc:     validation.IntBetween(0, 7),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"ports": {
			Type:        schema.TypeList,
			Required:    true,
			Description: "Name of the interface on which the rule will apply on the received traffic, multiple ports are allowed.",
			Elem: &schema.Schema{
				Type:             schema.TypeString,
				DiffSuppressFunc: AlwaysPresentNotUserProvided,
			},
		},
		"protocol": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Matching particular IP protocol specified by protocol name or number.",
		},
		"rate": {
			Type:     schema.TypeInt,
			Optional: true,
			Description: "Sets ingress traffic limitation (bits per second) for matched traffic. On the Atheros8327 and QCA8337 " +
				"switch chips, only the first 32 rule slots can use it.",
			ValidateFunc:     validation.IntAtLeast(0),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"redirect_to_cpu": {
			Type:        schema.TypeBool,
			Optional:    true,
			Description: "Changes the destination port of a matching packet to the switch CPU.",
		},
		"src_address": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Matching source IP address and mask.",
		},
		"src_address6": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Matching source IPv6 address and mask.",
		},
		"src_mac_address": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Matching source MAC address and mask.",
		},
		"src_port": {
			Type:         schema.TypeInt,
			Optional:     true,
			Description:  "Matching source protocol port number.",
			ValidateFunc: Validation64k,
		},
		"switch": {
			Type:        schema.TypeString,
			Required:    true,
			Description: "Matching switch group on which will the rule apply.",
		},
		"traffic_class": {
			Type:         schema.TypeInt,
			Optional:     true,
			Description:  "Matching IPv6 traffic class.",
			ValidateFunc: validation.IntBetween(0, 255),
		},
		"vlan_header": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Matching VLAN header, whether the VLAN header is present or not (the property only applies to the Marvell Prestera, " +
				"Atheros8316, Atheros8327, QCA8337 and 88E6393X switch chips). On Marvell Prestera and 88E6393X it requires " +
				"vlan-filtering=yes on the bridge.",
			ValidateFunc: validation.StringInSlice([]string{"not-present", "present"}, false),
		},
		KeyVlanId: PropVlanIdRw("Matching VLAN ID (the property only applies to the Marvell Prestera, Atheros8316, Atheros8327, QCA8337 and 88E6393X switch chips). On Marvell Prestera and 88E6393X it requires vlan-filtering=yes on the bridge.", false),
		"vlan_priority": {
			Type:         schema.TypeInt,
			Optional:     true,
			Description:  "Matching VLAN priority (priority code point).",
			ValidateFunc: validation.IntBetween(0, 7),
		},
	}

	addAPI725Fields(resSchema)
	return &schema.Resource{
		CreateContext: DefaultCreate(resSchema),
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			// A rule with an empty new-dst-ports drops the packets, and what an empty mirror-ports does is not known. So only a
			// configured [] sends it. The router keeps the value of a removed argument, and the next plan shows the removal of ports again.
			// With ignore_changes, the configuration can have ports although the plan has none.
			var skipped []string
			for _, name := range []string{"mirror_ports", "new_dst_ports"} {
				config := rawConfigAttr(d.GetRawConfig(), name)
				if config.IsNull() || !config.IsKnown() || config.LengthInt() != 0 && d.Get(name).(*schema.Set).Len() == 0 {
					skipped = append(skipped, name)
				}
			}
			return ResourceUpdate(ctx, schemaWithSkipFields(resSchema, skipped...), d, m)
		},
		DeleteContext: DefaultDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema: resSchema,
	}
}
