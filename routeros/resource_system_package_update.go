package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

// The menu a router uses to decide which RouterOS release it compares itself against. `channel` is the only
// property this resource writes. installed-version, latest-version and status are what the router found, so
// there is nothing to write. check-certificate, ip-version and mode are settings that RouterOS 7.25 accepts
// in `set`, but this resource declares them read-only.
//
// Checking for updates and installing them are one-shot actions rather than desired state, so this
// resource does neither. It records the channel and reads back what the router last found.
//
// https://manual.mikrotik.com/docs/cli-reference/system/package/update/
func ResourceSystemPackageUpdate() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/system/package/update"),
		MetaId:           PropId(Id),

		"channel": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Release channel the router compares its installed version against and takes packages " +
				"from.",
			ValidateFunc:     validation.StringInSlice([]string{"development", "long-term", "stable", "testing"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"check_certificate": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Whether the router validates the update server's certificate. Read-only here, see the resource note.",
		},
		"installed_version": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "RouterOS version the router is running.",
		},
		"ip_version": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "IP version the router reaches the update server over. Read-only here, see the resource note.",
		},
		"latest_version": {
			Type:         schema.TypeString,
			Computed:     true,
			ComputedWhen: []string{"channel"},
			Description: "Version the last check found on the selected channel. It stays empty until the router has " +
				"run a check.",
		},
		"mode": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Update mode the router reports. Read-only here, see the resource note.",
		},
		"status": {
			Type:         schema.TypeString,
			Computed:     true,
			ComputedWhen: []string{"channel"},
			Description: "How the last check ended, in the router's own words. It stays empty until the router has " +
				"run a check.",
		},
	}

	return &schema.Resource{
		CreateContext: DefaultSystemCreate(resSchema),
		ReadContext:   DefaultSystemRead(resSchema),
		UpdateContext: DefaultSystemUpdate(resSchema),
		DeleteContext: DefaultSystemDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: schema.ImportStatePassthroughContext,
		},

		Schema: resSchema,
	}
}
