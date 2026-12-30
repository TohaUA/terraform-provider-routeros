package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
{
    "ca-certificate": "auto",
    "certificate": "auto",
    "enabled": "yes",
    "generated-ca-certificate": "WiFi-CAPsMAN-CA-000000000000",
    "generated-certificate": "WiFi-CAPsMAN-000000000000",
    "interfaces": "LAN",
    "package-path": "/upgrade",
    "require-peer-certificate": "true",
    "upgrade-policy": "suggest-same-version"
}
*/

// https://manual.mikrotik.com/docs/cli-reference/interface/wifi/capsman/
func ResourceWifiCapsman() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/interface/wifi/capsman"),
		MetaId:           PropId(Name),

		"ca_certificate": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Device CA certificate.",
		},
		"certificate": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Device certificate.",
		},
		KeyEnabled: PropEnabled("Disable or enable CAPsMAN functionality."),
		"generated_ca_certificate": {
			Type:         schema.TypeString,
			Computed:     true,
			ComputedWhen: []string{"ca_certificate", "certificate", KeyEnabled},
			Description:  "Generated CA certificate.",
		},
		"generated_certificate": {
			Type:         schema.TypeString,
			Computed:     true,
			ComputedWhen: []string{"ca_certificate", "certificate", KeyEnabled},
			Description:  "Generated CAPsMAN certificate.",
		},
		"interfaces": {
			Type:        schema.TypeList,
			Optional:    true,
			Elem:        &schema.Schema{Type: schema.TypeString},
			Description: "List of interfaces on which CAPsMAN will listen for CAP connections.",
		},
		"package_path": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Folder location for the RouterOS packages. For example, use '/upgrade' to specify the " +
				"upgrade folder from the files section. If empty string is set, CAPsMAN can use built-in RouterOS " +
				"packages, note that in this case only CAPs with the same architecture as CAPsMAN will be upgraded.",
		},
		"require_peer_certificate": {
			Type:        schema.TypeBool,
			Optional:    true,
			Description: "Require all connecting CAPs to have a valid certificate.",
		},
		"upgrade_policy": {
			Type:         schema.TypeString,
			Optional:     true,
			Description:  "Upgrade policy options.",
			ValidateFunc: validation.StringInSlice([]string{"none", "require-same-version", "suggest-same-version"}, false),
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
