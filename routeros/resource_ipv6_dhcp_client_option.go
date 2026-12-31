package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// ResourceDhcpClient https://manual.mikrotik.com/docs/cli-reference/ipv6/dhcp-client/option/
func ResourceIPv6DhcpClientOption() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/ipv6/dhcp-client/option"),
		MetaId:           PropId(Id),
		KeyName:          PropName("The name that will be used in dhcp-client."),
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
			Computed:     true,
			ComputedWhen: []string{"value"},
			Description:  "raw_value is computed from value.",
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

		Schema: resSchema,
	}
}
