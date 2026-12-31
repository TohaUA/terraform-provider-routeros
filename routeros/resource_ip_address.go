package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
  {
    ".id": "*2",
    "actual-interface": "vlan2",
    "address": "10.0.0.1/24",
    "disabled": "false",
    "dynamic": "false",
    "interface": "vlan15",
    "invalid": "false",
    "network": "10.0.0.0"
  },
*/

// ResourceIPAddress https://manual.mikrotik.com/docs/cli-reference/ip/address/
func ResourceIPAddress() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/ip/address"),
		MetaId:           PropId(Id),

		"address": {
			Type:         schema.TypeString,
			Required:     true,
			Description:  "IP address.",
			ValidateFunc: ValidationIpAddress,
		},
		"actual_interface": {
			Type:         schema.TypeString,
			Computed:     true,
			ComputedWhen: []string{KeyInterface},
			Description:  "Name of the actual interface the logical one is bound to.",
		},
		KeyComment:   PropCommentRw,
		KeyDisabled:  PropDisabledRw,
		KeyDynamic:   PropDynamicRo,
		KeyInterface: PropInterfaceRw,
		KeyInvalid:   computedWhen(PropInvalidRo, KeyInterface, KeyDisabled),
		"network": {
			Type:         schema.TypeString,
			Optional:     true,
			Computed:     true,
			ComputedWhen: []string{"address"},
			Description: "IP address for the network. For point-to-point links it should be the address of the " +
				"remote end. Starting from v5RC6 this parameter is configurable only for addresses with /32 netmask " +
				"(point to point links)",
			ValidateFunc: validation.IsIPAddress,
		},
		"slave": {
			Type:         schema.TypeBool,
			Computed:     true,
			ComputedWhen: []string{KeyInterface},
			Description:  "Whether address belongs to an interface which is a slave port to some other master interface",
		},
		// vrf is read-only here: RouterOS 7.21+ rejects writes to it on
		// /ip address rows tied to interfaces that don't carry a VRF
		// concept (notably WireGuard interfaces, where SET-with-vrf=main
		// errors with "unknown parameter vrf"). Surfacing it as Computed
		// keeps the field readable in state without sending it back on
		// updates. Closes #944.
		KeyVrf: computedWhen(PropVrfRo, KeyInterface),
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
