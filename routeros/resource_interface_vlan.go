package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

// ResourceInterfaceVlan https://manual.mikrotik.com/docs/bridging-and-switching/vlan/
func ResourceInterfaceVlan() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath:   PropResourcePath("/interface/vlan"),
		MetaId:             PropId(Id),
		MetaSetUnsetFields: PropSetUnsetFields("forced_mac_address"),

		"forced_mac_address": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Override the VLAN interface MAC address. Requires RouterOS 7.25.1 or later.",
			ValidateFunc:     validation.IsMACAddress,
			DiffSuppressFunc: MacAddressEqual,
		},
		KeyArp:                     PropArpRw,
		KeyArpTimeout:              PropArpTimeoutRw,
		KeyComment:                 PropCommentRw,
		KeyDisabled:                PropDisabledRw,
		KeyInterface:               PropInterfaceRw,
		KeyL2Mtu:                   computedWhen(PropL2MtuRo, KeyInterface, KeyMtu),
		KeyLoopProtect:             PropLoopProtectRw,
		KeyLoopProtectDisableTime:  PropLoopProtectDisableTimeRw,
		KeyLoopProtectSendInterval: PropLoopProtectSendIntervalRw,
		KeyLoopProtectStatus:       PropLoopProtectStatusRo,
		KeyMacAddress:              computedWhen(PropMacAddressRo, KeyInterface, "forced_mac_address"),
		KeyMtu:                     PropMtuRw(),
		"mvrp": {
			Type:     schema.TypeBool,
			Optional: true,
			//Default:  false,
			Description: "Specifies whether this VLAN should declare its attributes through Multiple VLAN Registration Protocol (MVRP) as an applicant (available since RouterOS 7.15). " +
				"It can be used to register the VLAN with connected bridges that support MVRP. " +
				"This property only has an effect when use-service-tag is disabled.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyName:    PropNameForceNewRw,
		KeyRunning: PropRunningRo,
		"use_service_tag": {
			Type:     schema.TypeBool,
			Optional: true,
		},
		KeyHwOffloaded: {Type: schema.TypeBool, Computed: true, Description: "Whether the VLAN interface is currently hardware offloaded. Read-only status."},
		"l3_hw_offloading": {Type: schema.TypeBool, Optional: true, DiffSuppressFunc: AlwaysPresentNotUserProvided,
			Description: "Enable Layer 3 hardware offloading on supported switch hardware."},
		KeyVlanId: PropVlanIdRw("Virtual LAN identifier or tag that is used to distinguish VLANs. Must be equal for all computers that belong to the same VLAN.", false),
	}

	addAPI725Fields(resSchema)
	return &schema.Resource{
		CreateContext: DefaultCreate(resSchema),
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: DefaultUpdate(resSchema),
		DeleteContext: DefaultDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		SchemaVersion: 1,

		Schema: resSchema,
	}
}
