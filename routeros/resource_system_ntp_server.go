package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
{
  "auth-key": "none",
  "broadcast": "false",
  "broadcast-addresses": "",
  "enabled": "false",
  "local-clock-stratum": "5",
  "manycast": "false",
  "multicast": "false",
  "use-local-clock": "false",
  "vrf": "main"
}
*/

// https://manual.mikrotik.com/docs/cli-reference/system/ntp/server/
func ResourceSystemNtpServer() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/system/ntp/server"),
		MetaId:           PropId(Id),

		"auth_key": {
			Type:      schema.TypeString,
			Sensitive: true,
			WriteOnly: true,
			Optional:  true,
			Description: "NTP symmetric key, used for authentication between the NTP client and server. Key Identifier " +
				"(Key ID) - an integer identifying the cryptographic key used to generate the message-authentication code. This is a write-only attribute (not stored in plan or state); increment `auth_key_wo_version` to update it.",
		},
		"auth_key_wo_version": PropWriteOnlyVersion("auth_key"),
		"broadcast": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "Enable certain NTP server mode, for this mode to work you have to set up broadcast-addresses field.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"broadcast_addresses": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Set broadcast address to use for NTP server broadcast mode.",
		},
		KeyEnabled: PropEnabled("Enable NTP server."),
		"local_clock_stratum": {
			Type:             schema.TypeInt,
			Optional:         true,
			Description:      "Manually set stratum if ```use_local_clock = true```.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
			ValidateFunc:     validation.IntBetween(1, 16),
		},
		"manycast": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "Whether the server takes part in manycast discovery, in which clients find servers through multicast queries.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"multicast": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "Whether to distribute the time to the local network as multicast.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyVrf: PropVrfRw,
		"use_local_clock": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "The server will supply its local system time as valid if others are not available.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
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
