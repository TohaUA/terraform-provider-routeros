package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

/*
  {
    ".id": "*2",
    "default": "true",
    "name": "default"
  }
*/

// https://manual.mikrotik.com/docs/cli-reference/ip/ipsec/policy/group/
func ResourceIpIpsecPolicyGroup() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath:   PropResourcePath("/ip/ipsec/policy/group"),
		MetaId:             PropId(Id),
		MetaSetUnsetFields: PropSetUnsetFields("interface"),

		KeyDefault: PropDefaultRo,
		"interface": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Interface associated with the IPsec policy group. Requires RouterOS 7.25.1 or later.",
		},
		KeyName:    PropName("Name of the policy group."),
		KeyComment: PropCommentRw,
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

		Schema: resSchema,
	}
}
