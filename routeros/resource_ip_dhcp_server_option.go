package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
[
    {
        ".id": "*4",
        "code": "66",
        "name": "optionname",
        "raw-value": "00002311",
        "value": "0x00002311"
    }
]
*/

// ResourceDhcpServerOption https://manual.mikrotik.com/docs/cli-reference/ip/dhcp-server/option/
func ResourceDhcpServerOption() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/ip/dhcp-server/option"),
		MetaId:           PropId(Id),
		KeyComment:       PropCommentRw,
		"code": {
			Type:         schema.TypeInt,
			Required:     true,
			Description:  "The number of the DHCP option",
			ValidateFunc: validation.IntBetween(1, 254),
		},
		"force": {
			Type:        schema.TypeBool,
			Optional:    true,
			Description: "Force the DHCP option from the server-side even if the DHCP-client does not request such parameter.",
		},
		"name": {
			Type:        schema.TypeString,
			Required:    true,
			Description: "The name of the DHCP option",
		},
		"raw_value": {
			Type:         schema.TypeString,
			Computed:     true,
			ComputedWhen: []string{"value"},
			Description:  "The computed value of the option as an hex value",
		},
		"value": {
			Type:        schema.TypeString,
			Required:    true,
			Description: "The value in the RouterOS format, for example `'10.10.10.10'` or `0x0a0a`. [See docs](https://manual.mikrotik.com/docs/network-management/dhcp/server/#dhcp-options).",
		},
	}
	return &schema.Resource{
		Description: "Creates a DHCP option on the MikroTik device.",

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
