package routeros

import (
	"strings"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

/*
{
    ".id": "*1",
    "name": "read",
    "policy": "local,telnet,ssh,reboot,read,test,winbox,password,web,sniff,sensitive,api,romon,rest-api,!ftp,!write,!policy",
    "skin": "default"
}
*/

// https://manual.mikrotik.com/docs/cli-reference/user/group/
func ResourceUserGroup() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath:   PropResourcePath("/user/group"),
		MetaId:             PropId(Id),
		MetaSetUnsetFields: PropSetUnsetFields("policy"),

		KeyComment: PropCommentRw,
		KeyName:    PropName("The name of the user group"),
		"policy": {
			Type:     schema.TypeSet,
			Optional: true,
			Elem: &schema.Schema{
				Type: schema.TypeString,
				ValidateDiagFunc: ValidationValInSlice([]string{
					"api", "dude", "ftp", "local", "password", "policy", "read", "reboot", "rest-api", "romon", "sensitive", "sniff",
					"ssh", "telnet", "test", "tikapp", "web", "winbox", "write",
				}, false, true),
			},
			Description: "A set of allowed policies. If the configuration does not set it, the policies of the group stay as they are.",
			DiffSuppressFunc: func(k, oldValue, newValue string, d *schema.ResourceData) bool {
				// cty.SetVal([]cty.Value{cty.StringVal("!api"), cty.StringVal("!ftp"), ... })
				if len(oldValue) > 0 && oldValue[0] == '!' && newValue == "" {
					return true
				}
				if strings.HasSuffix(k, ".#") || d.GetRawConfig().GetAttr("policy").IsNull() {
					return true
				}
				return false
			},
		},
		"skin": {
			Type:        schema.TypeString,
			Optional:    true,
			Default:     "default",
			Description: "The name of the skin that will be used for WebFig.",
		},
	}

	return &schema.Resource{
		CreateContext: DefaultCreate(resSchema),
		ReadContext:   DefaultRead(resSchema),
		// Without the attribute the serializer would refuse each policy that the state has.
		UpdateContext: updateWithoutUnset(resSchema, "policy"),
		DeleteContext: DefaultDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema: resSchema,
	}
}
