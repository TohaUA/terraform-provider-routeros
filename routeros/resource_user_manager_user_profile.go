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
			Description: "Name of the profile to assign to the user.",
		},
		"user": {
			Type:        schema.TypeString,
			Required:    true,
			Description: "Name of the user to use the specified profile.",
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
