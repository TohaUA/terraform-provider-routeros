package routeros

import (
	"context"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
{
    ".id": "*1",
    "attributes": "Mikrotik-Wireless-Comment:Test Group,Mikrotik-Wireless-VLANID:100",
    "default": "false",
    "default-name": "",
    "inner-auths": "ttls-pap,ttls-chap,ttls-mschap1,ttls-mschap2,peap-mschap2",
    "name": "test",
    "outer-auths": "pap,chap,mschap1,mschap2,eap-tls,eap-ttls,eap-peap,eap-mschap2"
}
*/

// https://manual.mikrotik.com/docs/cli-reference/user-manager/user/group/
func ResourceUserManagerUserGroup() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath(userGroupMenu),
		MetaId:           PropId(Id),

		"attributes": {
			Type:        schema.TypeList,
			Optional:    true,
			Elem:        &schema.Schema{Type: schema.TypeString},
			Description: "A custom set of colon-separated attributes with their values will be added to `Access-Accept` messages for users in this group.",
		},
		KeyDefault:     PropDefaultRo,
		KeyDefaultName: PropDefaultNameRo("The default name of the group."),
		"inner_auths": {
			Type:     schema.TypeSet,
			Optional: true,
			Elem: &schema.Schema{
				Type:         schema.TypeString,
				ValidateFunc: validation.StringInSlice([]string{"ttls-pap", "ttls-chap", "ttls-mschap1", "ttls-mschap2", "peap-mschap2"}, false),
			},
			Description: "A set of allowed authentication methods for tunneled authentication methods (`ttls-pap`, `ttls-chap`, `ttls-mschap1`, `ttls-mschap2`, `peap-mschap2`).",
		},
		KeyName: PropName("Unique name of the group."),
		"outer_auths": {
			Type:     schema.TypeSet,
			Optional: true,
			Elem: &schema.Schema{
				Type:         schema.TypeString,
				ValidateFunc: validation.StringInSlice([]string{"pap", "chap", "mschap1", "mschap2", "eap-tls", "eap-ttls", "eap-peap", "eap-mschap2"}, false),
			},
			Description: "A set of allowed authentication methods (`pap`, `chap`, `mschap1`, `mschap2`, `eap-tls`, `eap-ttls`, `eap-peap`, `eap-mschap2`).",
		},
	}

	return &schema.Resource{
		Description: "Manages a group of users of the User Manager. RouterOS 7.26 reports the properties `allowed-auth-methods` " +
			"and `offered-eap-methods` instead of `outer-auths` and `inner-auths`. The provider translates them, so `outer_auths` and " +
			"`inner_auths` work with both versions. On RouterOS 7.26, `eap-tls` and `eap-mschap2` stand for a method that is both " +
			"allowed and offered. A method with only one of the two is not shown, and a later change of the group can remove it. " +
			"An argument that is missing in the configuration means no methods, and without methods the users of the group cannot " +
			"log in. Provider versions up to 2.24.0 did not read the methods on RouterOS 7.26. If you imported a group there, set " +
			"both arguments before the first apply with a newer version, or its plan removes the methods.",
		CreateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			return ResourceCreate(ctx, resSchema, d, userGroupClient{unsetClient{Client: m.(Client)}})
		},
		ReadContext: DefaultRead(resSchema),
		UpdateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			return ResourceUpdate(ctx, resSchema, d, userGroupClient{unsetClient{Client: m.(Client)}})
		},
		DeleteContext: DefaultDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema: resSchema,
	}
}
