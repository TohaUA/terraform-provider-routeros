package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

/*
{
    ".id": "*4",
    "action": "echo",
    "default": "true",
    "disabled": "false",
    "invalid": "false",
    "managed": "false",
    "prefix": "",
    "topics": "critical"
}
*/

var validTopics = []string{
	// RouterOS 7.25 additions (some exist only with the matching package installed).
	"acme-client", "amt", "discover", "evpn", "mvrp", "poe-in", "pon", "ptp", "rproxy", "socksify", "ssld",
	"wiliot", "zerotier",
	"account", "async", "backup", "bfd", "bgp", "bridge", "calc", "caps", "certificate", "clock", "container", "critical",
	"ddns", "debug", "dhcp", "disk", "dns", "dot1x", "dude", "e-mail", "error", "event", "fetch", "firewall", "gps", "gsm",
	"health", "hotspot", "igmp-proxy", "info", "interface", "ipsec", "iscsi", "isdn", "isis", "kvm", "l2tp", "ldp",
	"lora", "lte", "manager", "mme", "mpls", "mqtt", "natpmp", "netinstall", "netwatch", "ntp", "ospf", "ovpn",
	"packet", "pim", "poe-out", "ppp", "pppoe", "pptp", "queue", "radius", "radvd", "raw", "read", "rip", "route",
	"rpki", "rsvp", "script", "sertcp", "simulator", "smb", "snmp", "ssh", "sstp", "state", "store", "stp", "system",
	"telephony", "tftp", "timer", "tr069", "update", "upnp", "ups", "vpls", "vrrp", "warning", "watchdog", "web-proxy",
	"wireguard", "wireless", "write",
}

// ResourceSystemLogging defines the resource for configuring logging rules
// https://manual.mikrotik.com/docs/cli-reference/system/logging/
func ResourceSystemLogging() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/system/logging"),
		MetaId:           PropId(Id),

		"action": {
			Type:        schema.TypeString,
			Required:    true,
			Description: "specifies one of the system default actions or user specified action listed in actions menu",
		},
		KeyDefault:  PropDefaultRo,
		KeyDisabled: PropDisabledRw,
		KeyInvalid:  PropInvalidRo,
		"managed": {
			Type:     schema.TypeBool,
			Computed: true,
			Description: "Read-only status flag reported by RouterOS 7.24 showing whether the logging rule is " +
				"managed by another subsystem. The property is not described in the MikroTik documentation and " +
				"is exposed here only so that it stops being dropped during the schema conversion.",
		},
		"prefix": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "prefix added at the beginning of log messages",
			Default:     "",
		},
		"regex": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Regex which will be used in order to match or not match message. If the regex is not matched, " +
				"then even if topic is configured to be logged, but log message does not match regex, action will not " +
				"be performed.",
		},
		"topics": {
			Type: schema.TypeSet,
			Elem: &schema.Schema{
				Type:             schema.TypeString,
				ValidateDiagFunc: ValidationValInSlice(validTopics, false, true),
			},
			Optional: true,
			Description: "Topics that a message must have to match. A message matches only when it has every topic in the list; " +
				"to log several topics, add one rule for each topic. The `!` character before a topic excludes the " +
				"messages with this topic. For example, `ntp,debug,!packet` logs NTP debug info without the packet dumps.",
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
