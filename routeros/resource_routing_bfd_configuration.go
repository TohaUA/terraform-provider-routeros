package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
  {
    ".id": "*1",
    ".nextid": "*2",
    "address-list": "",
    "addresses": "0.0.0.0/0,0.0.0.0/0",
    "disabled": "false",
    "forbid-bfd": "false",
    "inactive": "false",
    "interfaces": "lo,lo",
    "min-rx": "200ms",
    "min-tx": "200ms",
    "multiplier": "5",
    "vrf": "main"
  },
*/

// https://manual.mikrotik.com/docs/cli-reference/routing/bfd/configuration/
// https://manual.mikrotik.com/docs/user-guides/routing-and-networking-protocols/unicast/bfd/
func ResourceRoutingBfdConfiguration() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/routing/bfd/configuration"),
		MetaId:           PropId(Id),

		"address_list": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Name of the firewall address list with the neighbor addresses to which this entry applies.",
		},
		"addresses": {
			Type:     schema.TypeSet,
			Optional: true,
			Elem: &schema.Schema{
				Type:         schema.TypeString,
				ValidateFunc: validation.IsIPAddress,
			},
			Description: "Set of IP (v4 or v6) addresses or CIDR networks.",
		},
		KeyDisabled: PropDisabledRw,
		"forbid_bfd": {
			Type:        schema.TypeBool,
			Optional:    true,
			Description: "Whether the BFD sessions that match this entry are forbidden.",
		},
		KeyInactive: computedWhen(PropInactiveRo, KeyDisabled),
		"interfaces": {
			Type:        schema.TypeSet,
			Optional:    true,
			Elem:        &schema.Schema{Type: schema.TypeString},
			Description: "List of interfaces.",
		},
		"min_rx": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Minimum interval between received BFD packets that this router accepts.",
			DiffSuppressFunc: TimeEqual,
		},
		"min_tx": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Desired interval at which this router sends BFD packets to the neighbor.",
			DiffSuppressFunc: TimeEqual,
		},
		"multiplier": {
			Type:        schema.TypeInt,
			Optional:    true,
			Description: "Detection multiplier. A session goes down when no BFD packet is received for this number of negotiated intervals.",
		},
		KeyVrf: PropVrfRw,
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
