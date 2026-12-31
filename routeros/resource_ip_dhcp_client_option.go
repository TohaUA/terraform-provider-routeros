package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// ResourceDhcpClient https://manual.mikrotik.com/docs/cli-reference/ip/dhcp-client/option/
func ResourceDhcpClientOption() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/ip/dhcp-client/option"),
		MetaId:           PropId(Id),
		"name": {
			Type:        schema.TypeString,
			Required:    true,
			Description: "The name that will be used in dhcp-client.",
		},
		"code": {
			Type:        schema.TypeInt,
			Required:    true,
			Description: "The dhcp-client option code.",
		},
		"value": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "The value of the DHCP client option.",
		},
		"raw_value": {
			Type:         schema.TypeString,
			Optional:     true,
			Computed:     true,
			ComputedWhen: []string{"value"},
			Deprecated: "Only setting it is deprecated, reading it is fine: RouterOS computes it from value, and refuses every create " +
				"or update that sends it.",
			Description: "raw_value is computed from value. Do not set it: it is read-only on the router, which refuses each create or " +
				"update that sends it.",
		},
	}
	return &schema.Resource{
		CreateContext: DefaultCreate(resSchema),
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: updateWithoutRemoved(resSchema),
		DeleteContext: DefaultDelete(resSchema),
		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema: resSchema,
	}
}
