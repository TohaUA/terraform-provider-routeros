package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

/*
{
    ".id": "*1",
    "attributes": "",
    "caller-id": "bind",
    "comment": "test",
    "disabled": "false",
    "group": "test",
    "name": "test",
    "otp-secret": "",
    "password": "password",
    "shared-users": "1"
}
*/

// https://manual.mikrotik.com/docs/cli-reference/user-manager/user/
func ResourceUserManagerUser() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/user-manager/user"),
		MetaId:           PropId(Id),

		"attributes": {
			Type:        schema.TypeList,
			Optional:    true,
			Elem:        &schema.Schema{Type: schema.TypeString},
			Description: "A custom set of colon-separated attributes with their values will be added to `Access-Accept` messages for users in this group.",
		},
		"caller_id": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Allow user's authentication with a specific Calling-Station-Id value.",
		},
		KeyComment:  PropCommentRw,
		KeyDisabled: PropDisabledRw,
		"group": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Name of the group the user is associated with.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyName: PropName("Username for session authentication."),
		"otp_secret": {
			Type:        schema.TypeString,
			Sensitive:   true,
			WriteOnly:   true,
			Optional:    true,
			Description: "Key for time-based one-time passwords, in Base32 format. When it is set, the user must add the current six-digit code to the password. This is a write-only attribute (not stored in plan or state); increment `otp_secret_wo_version` to update it.",
		},
		"otp_secret_wo_version": PropWriteOnlyVersion("otp_secret"),
		"password": {
			Type:        schema.TypeString,
			Sensitive:   true,
			WriteOnly:   true,
			Optional:    true,
			Description: "The password of the user for session authentication. This is a write-only attribute (not stored in plan or state); increment `password_wo_version` to update it.",
		},
		"password_wo_version": PropWriteOnlyVersion("password"),
		"shared_users": {
			Type:        schema.TypeString, // Maybe "unlimited"
			Optional:    true,
			Default:     "1",
			Description: "The total amount of sessions the user can simultaneously establish.",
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
