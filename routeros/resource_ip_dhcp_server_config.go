package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

// ResourceDhcpServerConfig https://manual.mikrotik.com/docs/cli-reference/ip/dhcp-server/config/
func ResourceDhcpServerConfig() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/ip/dhcp-server/config"),
		MetaId:           PropId(Id),

		"accounting": {
			Type:        schema.TypeBool,
			Optional:    true,
			Default:     true,
			Description: "An option that enables accounting for DHCP leases.",
		},
		"interim_update": {
			Type:             schema.TypeString,
			Optional:         true,
			Default:          "0s",
			Description:      "An option determining whether the DHCP server sends periodic updates to the accounting server during a lease.",
			DiffSuppressFunc: TimeEqual,
		},
		"radius_password": {
			Type:         schema.TypeString,
			Optional:     true,
			Default:      "empty",
			Description:  "An option to set the password parameter for the RADIUS server. This option is available in RouterOS starting from version 7.0.",
			ValidateFunc: validation.StringInSlice([]string{"empty", "same-as-user"}, false),
		},
		"store_leases_disk": {
			Type:             schema.TypeString,
			Optional:         true,
			Default:          "5m",
			Description:      "An option of how often the DHCP leases will be stored on disk.",
			DiffSuppressFunc: TimeEqual,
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
