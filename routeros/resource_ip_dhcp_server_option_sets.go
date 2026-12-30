package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

/*
[
        {
        ".id": "*2",
        "name": "netboot",
        "options": "tftpserver-66,unifi,mtu-jumbo"
    }
]
*/

// ResourceDhcpServerOption https://manual.mikrotik.com/docs/cli-reference/ip/dhcp-server/option/sets/
func ResourceDhcpServerOptionSets() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/ip/dhcp-server/option/sets"),
		MetaId:           PropId(Id),
		KeyComment:       PropCommentRw,
		"name": {
			Type:        schema.TypeString,
			Required:    true,
			Description: "The name of the DHCP option set",
		},
		"options": {
			Type:        schema.TypeString,
			Required:    true,
			Description: "The comma sepparated list of options",
		},
	}
	return &schema.Resource{
		Description: "Creates a DHCP option set on the MikroTik device.",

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
