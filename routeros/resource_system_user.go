package routeros

import (
	"context"
	"fmt"

	"github.com/hashicorp/go-cty/cty"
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

// newUserPassword refuses a new user without the password argument, as RouterOS does. An empty one has to be written down, because
// anybody can log in as such a user.
func newUserPassword(config cty.Value, name string) error {
	if !rawConfigAttr(config, "password").IsNull() { // or not known yet
		return nil
	}
	user := "a new user"
	if name != "" {
		user = fmt.Sprintf("the new user %q", name)
	}
	return fmt.Errorf("%s has no password. Set password and password_wo_version, or password = \"\" if everybody may log in "+
		"without a password", user)
}

// https://manual.mikrotik.com/docs/cli-reference/user/
func ResourceUser() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/user"),
		MetaId:           PropId(Id),
		MetaSkipFields:   PropSkipFields("last_logged_in"),

		"address": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Host or network address from which the user is allowed to log in.",
			DiffSuppressFunc: samePrefixes,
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
			Description: "User password. A new user needs it, an existing or imported one does not. `\"\"` creates a user who logs in " +
				"without a password. Any characters are accepted, including spaces, symbols and UTF-8. This is a write-only attribute (not stored in plan or " +
				"state); increment `password_wo_version` to update it.",
		},
		"password_wo_version": PropWriteOnlyVersion("password"),
	}

	return &schema.Resource{
		CreateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			// The plan lets a password pass that is not known yet, and it can turn out to be null.
			if err := newUserPassword(d.GetRawConfig(), d.Get(KeyName).(string)); err != nil {
				return diag.FromErr(err)
			}
			return ResourceCreate(ctx, resSchema, d, m)
		},
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: DefaultUpdate(resSchema),
		DeleteContext: DefaultDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		CustomizeDiff: func(_ context.Context, d *schema.ResourceDiff, _ interface{}) error {
			if d.Id() != "" {
				return nil
			}
			return newUserPassword(d.GetRawConfig(), d.Get(KeyName).(string))
		},

		Schema: resSchema,
	}
}
