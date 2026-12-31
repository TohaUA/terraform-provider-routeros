package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
{
    ".id": "*1",
    "name": "test",
    "name-for-users": "test",
    "override-shared-users": "off",
    "price": "0",
    "starts-when": "assigned",
    "validity": "unlimited"
}
*/

// https://manual.mikrotik.com/docs/cli-reference/user-manager/profile/
func ResourceUserManagerProfile() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/user-manager/profile"),
		MetaId:           PropId(Id),

		KeyName: PropName("Unique name of the profile."),
		"name_for_users": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "The name that will be shown to users in the web interface. For a new profile, RouterOS uses `name` if this is empty. An empty value is no change while RouterOS has the same text here as in `name`.",
			DiffSuppressFunc: profileNameForUsersEqual,
		},
		"override_shared_users": {
			Type:        schema.TypeString,
			Optional:    true,
			Default:     "off",
			Description: "An option whether to allow multiple sessions with the same user name.",
		},
		"price": {
			Type:         schema.TypeFloat,
			Optional:     true,
			Default:      .0,
			Description:  "The price of the profile.",
			ValidateFunc: validation.FloatAtLeast(.0),
		},
		"starts_when": {
			Type:         schema.TypeString,
			Optional:     true,
			Default:      "assigned",
			Description:  "The time when the profile becomes active (`assigned` - immediately when the profile entry is created, `first-auth` - upon first authentication request).",
			ValidateFunc: validation.StringInSlice([]string{"assigned", "first-auth"}, false),
		},
		"validity": {
			Type:             schema.TypeString,
			Optional:         true,
			Default:          "unlimited",
			Description:      "The total amount of time a user can use this profile.",
			DiffSuppressFunc: profileValidityEqual,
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

// profileNameForUsersEqual also accepts the name that RouterOS fills in when it creates a profile with an empty one. With
// another name than that of the profile, the empty value is a change, and RouterOS keeps an empty value from a `set`. The name
// comes from the configuration, because d.Get returns the old one in a plan of the Framework and the new one in a plan of SDKv2.
func profileNameForUsersEqual(k, old, new string, d *schema.ResourceData) bool {
	if AlwaysPresentNotUserProvided(k, old, new, d) {
		return true
	}
	name := rawConfigAttr(d.GetRawConfig(), KeyName)
	return new == "" && old != "" && !name.IsNull() && name.IsKnown() && name.AsString() == old
}

// profileValidityEqual compares the durations. RouterOS prints "unlimited" for 0s and for an empty value. TimeEqual hides
// the removal of an argument, but here that is a change back to the default.
func profileValidityEqual(k, old, new string, d *schema.ResourceData) bool {
	if AlwaysPresentNotUserProvided(k, old, new, d) {
		return false
	}
	duration := func(validity string) string {
		if validity == "unlimited" {
			return "0s"
		}
		return validity
	}
	if new == "" {
		new = "unlimited"
	}
	return TimeEqual(k, duration(old), duration(new), d)
}
