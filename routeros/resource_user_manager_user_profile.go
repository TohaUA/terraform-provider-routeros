package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

/*
{
    ".id": "*1",
    "end-time": "unlimited",
    "profile": "test",
    "state": "running",
    "user": "test"
}
*/

// https://manual.mikrotik.com/docs/cli-reference/user-manager/user-profile/
func ResourceUserManagerUserProfile() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/user-manager/user-profile"),
		MetaId:           PropId(Id),
		MetaSkipFields:   PropSkipFields("end_time", "state"),

		"profile": {
			Type:        schema.TypeString,
			Required:    true,
			ForceNew:    true,
			Description: "Name of the profile to assign to the user.",
		},
		"user": {
			Type:        schema.TypeString,
			Required:    true,
			ForceNew:    true,
			Description: "Name of the user to use the specified profile.",
		},
	}

	return &schema.Resource{
		Description: "Assigns a profile to a user of the User Manager. RouterOS cannot change such an entry, so a change of " +
			"`profile` or `user` replaces it. This has consequences for the user: the time that was left is lost, because the " +
			"`validity` of the profile starts again with the new entry (or, with `starts_when = \"first-auth\"`, with the next " +
			"login). A new entry also gives an expired user access again. While `use_profiles` is on, a user without another valid profile cannot log in between the removal and the " +
			"creation. In a test with a login to RouterOS, an open session stayed open. A new `name` of the profile or the user resource also " +
			"replaces an entry that refers to it, although RouterOS itself keeps the entry. To avoid that, apply the new name " +
			"alone first, with `-target`.",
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
