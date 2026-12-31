package routeros

import (
	"context"
	"fmt"
	"maps"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
  {
    ".id": "*1",
    "address": "0.0.0.0/0",
    "comment": "system default user",
    "disabled": "false",
    "expired": "true",
    "group": "full",
    "last-logged-in": "may/02/2023 05:21:45",
    "name": "admin"
  }
*/

// passwordClient adds an empty password to the creation of a user without one, which RouterOS refuses otherwise.
type passwordClient struct{ unsetClient }

func (c passwordClient) SendRequest(method crudMethod, url *URL, item MikrotikItem, result interface{}) error {
	if _, ok := item["password"]; method == crudCreate && !ok {
		item = maps.Clone(item)
		item["password"] = ""
	}
	return c.Client.SendRequest(method, url, item, result)
}

// https://manual.mikrotik.com/docs/cli-reference/user/
func ResourceUser() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/user"),
		MetaId:           PropId(Id),
		MetaSkipFields:   PropSkipFields("last_logged_in"),

		"address": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Host or network address from which the user is allowed to log in.",
		},
		KeyComment:  PropCommentRw,
		KeyDisabled: PropDisabledRw,
		"expired": {
			Type:         schema.TypeBool,
			Computed:     true,
			ComputedWhen: []string{"password_wo_version"},
			Description:  "Password expired.",
		},
		"group": {
			Type:        schema.TypeString,
			Required:    true,
			Description: "Name of the group the user belongs to.",
		},
		"inactivity_policy": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Inactivity policy.",
			ValidateFunc:     validation.StringInSlice([]string{"none", "lockscreen", "logout"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"inactivity_timeout": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Inactivity timeout for non-GUI sessions.",
			DiffSuppressFunc: TimeEqual,
		},
		KeyName: PropName("User name. It may contain letters, digits and the symbols '_', '.', '#', '-' and '@'. It must end with " +
			"a letter or a digit and cannot start with '.' or '-'."),
		"password": {
			Type:      schema.TypeString,
			Optional:  true,
			Sensitive: true,
			WriteOnly: true,
			Description: "User password. If not specified, it is left blank (hit [Enter] when logging in). Any characters are " +
				"accepted, including spaces, symbols and UTF-8. This is a write-only attribute (not stored in plan or " +
				"state); increment `password_wo_version` to update it.",
		},
		"password_wo_version": PropWriteOnlyVersion("password"),
	}

	return &schema.Resource{
		CreateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			diags := ResourceCreate(ctx, resSchema, d, passwordClient{unsetClient{Client: m.(Client)}})
			if !diags.HasError() && !isConfigured(d, "password") {
				diags = append(diags, diag.Diagnostic{
					Severity: diag.Warning,
					Summary:  "The user has no password",
					Detail: fmt.Sprintf("The user %q can log in without a password. Set password and password_wo_version, or password = \"\" "+
						"if this is what you want.", d.Get(KeyName)),
				})
			}
			return diags
		},
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: DefaultUpdate(resSchema),
		DeleteContext: DefaultDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema: resSchema,
	}
}
