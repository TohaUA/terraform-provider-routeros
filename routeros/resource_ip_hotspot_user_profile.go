package routeros

import (
	"context"

	"github.com/hashicorp/go-cty/cty"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
  {
    ".id": "*1",
    "add-mac-cookie": "true",
    "address-list": "aaa",
    "advertise": "true",
    "advertise-interval": "30m,10m",
    "advertise-timeout": "immediately",
    "advertise-url": "https://www.mikrotik.com/",
    "idle-timeout": "none",
    "incoming-filter": "bbb",
    "incoming-packet-mark": "ddd",
    "insert-queue-before": "first",
    "keepalive-timeout": "2m",
    "mac-cookie-timeout": "3d",
    "name": "uprof1",
    "on-login": "s1",
    "on-logout": "s2",
    "open-status-page": "always",
    "outgoing-filter": "ccc",
    "outgoing-packet-mark": "eee",
    "parent-queue": "none",
    "queue-type": "default-small",
    "rate-limit": "1",
    "session-timeout": "1s",
    "shared-users": "1",
    "status-autorefresh": "1m",
    "transparent-proxy": "true"
  }
*/

// https://manual.mikrotik.com/docs/cli-reference/ip/hotspot/user/profile/
func ResourceIpHotspotUserProfile() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath:   PropResourcePath("/ip/hotspot/user/profile"),
		MetaId:             PropId(Id),
		MetaSetUnsetFields: PropSetUnsetFields("insert_queue_before", "parent_queue", "queue_type"),

		"add_mac_cookie": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "Allows to add mac cookie for users.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"address_list": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Name of the address list in which users IP address will be added. Useful to mark traffic per " +
				"user groups for queue tree configurations.",
		},
		"address_pool": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "IP pool name from which the user will get IP. When user has improper network settings configuration " +
				"on the computer, HotSpot server makes translation and assigns correct IP address from the pool instead " +
				"of incorrect one.",
		},
		"advertise": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "Enable forced advertisement popups. After certain interval specific web-page is being displayed " +
				"for HotSpot users. Advertisement page might be blocked by browsers popup blockers.",
		},
		"advertise_interval": {
			Type:     schema.TypeSet,
			Optional: true,
			Description: "Set of intervals between advertisement popups. After the list is done, the last value is used " +
				"for all further advertisements, 10 minutes.",
			Elem: &schema.Schema{
				Type:             schema.TypeString,
				DiffSuppressFunc: TimeEqual,
			},
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"advertise_timeout": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "How long to wait for the advertisement to be shown before the network access of the HotSpot client is " +
				"blocked: a time, `immediately` or `never`.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"advertise_url": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "List of URLs that is show for advertisement popups. After the last URL is used, list starts " +
				"from the begining.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyDefault: PropDefaultRo,
		"idle_timeout": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Maximal period of inactivity for authorized HotSpot clients. Timer is counting, when there " +
				"is no traffic coming from that client and going through the router, for example computer is switched " +
				"off. User is logged out, dropped of the host list, the address used by the user is freed, when timeout " +
				"is reached.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"incoming_filter": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Name of the firewall chain applied to incoming packets from the users of this profile, jump " +
				"rule is required from built-in chain (input, forward, output) to chain=hotspot.",
		},
		"incoming_packet_mark": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Packet mark put on incoming packets from every user of this profile.",
		},
		"insert_queue_before": {
			Type:         schema.TypeString,
			Optional:     true,
			Description:  "Position of the dynamic simple queue of a user in the queue list: `first`, `bottom` or the name of a queue before which it is placed.",
			ValidateFunc: validation.StringInSlice([]string{"first", "bottom"}, false),
		},
		"keepalive_timeout": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Keepalive timeout for authorized HotSpot clients. Used to detect, that the computer of the " +
				"client is alive and reachable. User is logged out, when timeout value is reached.",
			DiffSuppressFunc: TimeEqual,
		},
		"mac_cookie_timeout": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Selects mac-cookie timeout from last login or logout. RouterOS turns `add_mac_cookie` on when it gets a timeout, so the provider does not send it together with `add_mac_cookie = false`.",
			DiffSuppressFunc: TimeEqual,
		},
		KeyName: PropName("Descriptive name of the profile."),
		"on_login": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Script name to be executed, when user logs in to the HotSpot from the particular profile. The script " +
				"can use the variables `$user`, `$username` (another name for `$user`), `$address`, `$\"mac-address\"` and " +
				"`$interface`, for example `:log info \"User $user logged in!\"`. If the HotSpot is set on a bridge " +
				"interface, `$interface` shows the bridge as the actual interface unless `use-ip-firewall` is set in the " +
				"bridge settings.",
		},
		"on_logout": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Script name to be executed, when user logs out from the HotSpot. In addition to the variables of " +
				"`on_login`, the script can use `$cause` and:" +
				"\n  * `$\"uptime-secs\"` - final session time in seconds;" +
				"\n  * `$\"bytes-in\"` - bytes uploaded;" +
				"\n  * `$\"bytes-out\"` - bytes downloaded;" +
				"\n  * `$\"bytes-total\"` - bytes up + bytes down;" +
				"\n  * `$\"packets-in\"` - packets uploaded;" +
				"\n  * `$\"packets-out\"` - packets downloaded;" +
				"\n  * `$\"packets-total\"` - packets up + packets down.",
		},
		"open_status_page": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Option to show status page for user authenticated with mac login method. For example to show " +
				"advertisement on status page (alogin.html) http-login - open status page only for HTTP login (includes " +
				"cookie and HTTPS) always - open HTTP status page in case of mac login as well.",
			ValidateFunc:     validation.StringInSlice([]string{"always", "http-login"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"outgoing_filter": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Name of the firewall chain applied to outgoing packets from the users of this profile, jump " +
				"rule is required from built-in chain (input, forward, output) to chain=hotspot.",
		},
		"outgoing_packet_mark": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Packet mark put on outgoing packets from every user of this profile.",
		},
		"parent_queue": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Parent of the dynamic simple queue of a user.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"queue_type": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Queue type of the dynamic simple queue of a user.",
			ValidateFunc: validation.StringInSlice([]string{"default", "default-small", "ethernet-default",
				"hotspot-default", "multi-queue-ethernet-default", "only-hardware-queue", "pcq-download-default",
				"pcq-upload-default", "synchronous-default", "wireless-default"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"rate_limit": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Simple dynamic queue is created for user, once it logs in to the HotSpot. Rate-limitation " +
				"is configured in the following form [rx-rate[/tx-rate] [rx-burst-rate[/tx-burst-rate] [rx-burst-threshold[/tx-burst-threshold] " +
				"[rx-burst-time[/tx-burst-time] [priority] [rx-rate-min[/tx-rate-min]]]]. For example, to set 1M download, " +
				"512k upload for the client, rate-limit=512k/1M.",
		},
		"session_timeout": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Allowed session time for client. After this time, the user is logged out unconditionally.",
			DiffSuppressFunc: TimeEqual,
		},
		"shared_users": {
			Type:             schema.TypeString, // Maybe "unlimited".
			Optional:         true,
			Description:      "Allowed number of simultaneously logged in users with the same HotSpot username.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"status_autorefresh": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "HotSpot status page autorefresh interval.",
			DiffSuppressFunc: TimeEqual,
		},
		"transparent_proxy": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "Use transparent HTTP proxy for the authorized users of this profile.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
	}

	// Any mac-cookie-timeout switches add-mac-cookie on, also if the same command has add-mac-cookie=no before it.
	withoutTimeout := schemaWithSkipFields(resSchema, "mac_cookie_timeout")
	sent := func(d *schema.ResourceData) map[string]*schema.Schema {
		cookie := rawConfigAttr(d.GetRawPlan(), "add_mac_cookie")
		newTimeout := isConfigured(d, "mac_cookie_timeout") && d.HasChange("mac_cookie_timeout")
		if cookie.RawEquals(cty.False) && (isConfigured(d, "add_mac_cookie") || !newTimeout) {
			return withoutTimeout
		}
		return resSchema
	}

	return &schema.Resource{
		CreateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			return DefaultCreate(sent(d))(ctx, d, m)
		},
		ReadContext: DefaultRead(resSchema),
		UpdateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			settings := sent(d)
			if resets, ok := ctx.Value(updateResetKey{}).(MikrotikItem); ok && settings[MetaSkipFields] != nil {
				delete(resets, "mac-cookie-timeout")
			}
			return DefaultUpdate(settings)(ctx, d, m)
		},
		DeleteContext: DefaultDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema: resSchema,
	}
}
