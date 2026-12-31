package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

/*
  {
    ".id": "*1",
    "name": "rdp",
    "regexp": "rdpdr.*cliprdr.*rdpsnd"
  }
*/

// https://manual.mikrotik.com/docs/cli-reference/ip/firewall/layer7-protocol/
func ResourceIpFirewallLayer7Protocol() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/ip/firewall/layer7-protocol"),
		MetaId:           PropId(Id),

		"name": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Descriptive name of l7 pattern used by configuration in firewall rules.",
		},
		"regexp": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Regular expression that is matched against the payload of the connection. POSIX character classes, such as `[[:digit:]]`, do not work; use character ranges, such as `[0-9]`.",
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
