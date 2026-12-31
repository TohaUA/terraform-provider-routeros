package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

/*
{
  "ddns-enabled": "true",
  "ddns-update-interval": "1m",
  "dns-name": "ad8a0be701ea.sn.mynetname.net",
  "public-address": "31.173.86.120",
  "status": "updated",
  "update-time": "true",
  "warning": "Router is behind a NAT. Remote connection might not work."
}
*/

// https://manual.mikrotik.com/docs/cli-reference/ip/cloud/
// https://manual.mikrotik.com/docs/network-management/cloud/
func ResourceIpCloud() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/ip/cloud"),
		MetaId:           PropId(Id),
		// https://manual.mikrotik.com/docs/network-management/cloud/back-to-home/
		MetaSkipFields: PropSkipFields("vpn_dns_name", "vpn_interface", "vpn_peer_private_key", "vpn_peer_public_key",
			"vpn_port", "vpn_private_key", "vpn_public_key", "vpn_relay_addressess", "vpn_relay_addressess_ipv6",
			"vpn_relay_codes", "vpn_relay_ipv4_status", "vpn_relay_ipv6_status", "vpn_relay_regions", "vpn_relay_rtts",
			"vpn_status", "vpn_wireguard_client_config", "vpn_wireguard_client_config_qrcode"),

		// https://manual.mikrotik.com/docs/network-management/cloud/back-to-home/
		"back_to_home_vpn": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Whether Back To Home runs: `revoked-and-disabled` (default) or `enabled`. With `ddns_enabled = \"auto\"`, " +
				"`enabled` turns DDNS on too. `revoked-and-disabled` removes the Back To Home interface, its peers and " +
				"all Back To Home users.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"ddns_enabled": {
			Type:             schema.TypeString,
			Optional:         true,
			DiffSuppressFunc: boolishIfConfigured,
			Description: "Whether the router registers its DNS name (`dns_name`) with the cloud server and keeps it pointing to " +
				"the public address of the router:" +
				"\n  * auto (default) - DDNS is on only while Back To Home is enabled;" +
				"\n  * yes - DDNS is always on.",
		},
		"ddns_update_interval": {
			Type:     schema.TypeString,
			Optional: true,
			Default:  "none",
			Description: "If set DDNS will attempt to connect IP Cloud servers at the set interval. If set to none " +
				"it will continue to internally check IP address update and connect to IP Cloud servers " +
				"as needed. Useful if IP address used is not on the router itself and thus, cannot be " +
				"checked as a value internal to the router.",
			DiffSuppressFunc: func(k, old, new string, d *schema.ResourceData) bool {
				if old == new {
					return true
				}

				if old == "none" || new == "none" {
					return false
				}

				return TimeEqual(k, old, new, d)
			},
		},
		// No ComputedWhen: the router registers or deletes the name some time after the update, and an unknown name in the plan
		// would replace the certificate of routeros_system_certificate_acme.
		"dns_name": {
			Type:     schema.TypeString,
			Computed: true,
			Description: "Shows the DNS name of the device: its serial number followed by `.sn.mynetname.net`. This field is " +
				"visible only after the name is registered.",
		},
		"public_address": {
			Type:     schema.TypeString,
			Computed: true,
			Description: "Shows the public IPv4 address of the device as the cloud server sees it. Behind NAT, this is the " +
				"address of the NAT device. This field is visible only after the first reply from the cloud server.",
		},
		"public_address_ipv6": {
			Type:     schema.TypeString,
			Computed: true,
			Description: "Shows device's IPv6 address that was sent to cloud server. This field is visible only " +
				"after at least one IP Cloud request was successfully completed.",
		},
		"status": {
			Type:         schema.TypeString,
			Computed:     true,
			ComputedWhen: []string{"ddns_enabled", "back_to_home_vpn"},
			Description: "State of the last request to the cloud server, for example `updating...` (no reply yet), `updated` (the " +
				"cloud server confirmed the request) or `failed to connect` (the cloud server did not answer).",
		},
		"update_time": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Whether the router sets its clock from the cloud server when it starts. It does so only while the NTP " +
				"client is disabled, also with `ddns_enabled = \"auto\"`. If set to `no`, the cloud service never updates " +
				"the clock.",
			DiffSuppressFunc: boolishIfConfigured,
		},
		"vpn_prefer_relay_code": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "You can enter relay code that will be preferred for BTH connection, if not set, relay with " +
				"smallest RTT will be chosen.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"warning": {
			Type:     schema.TypeString,
			Computed: true,
			Description: "Shows a warning message if IP address sent by the device differs from the IP address in " +
				"UDP packet header as visible by the MikroTik's Cloud server. Typically this happens if " +
				"the device is behind NAT. Example: 'DDNS server received request from IP 123.123.123.123 " +
				"but your local IP was 192.168.88.23; DDNS service might not work'",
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

// boolishIfConfigured also hides that the router always has a value. RouterOS refuses an empty one.
func boolishIfConfigured(k, old, new string, d *schema.ResourceData) bool {
	return AlwaysPresentNotUserProvided(k, old, new, d) || BoolishStringEqual(k, old, new, d)
}
