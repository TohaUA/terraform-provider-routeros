package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

/*
 {
    "active-ipv4": "yes",
    "active-ipv6": "yes",
    "enabled": "yes",
    "generic-timeout": "10m",
    "icmp-timeout": "10s",
    "loose-tcp-tracking": "true",
    "max-entries": "1048576",
    "tcp-close-timeout": "1m",
    "tcp-close-wait-timeout": "1m",
    "tcp-established-timeout": "1d",
    "tcp-fin-wait-timeout": "1m",
    "tcp-last-ack-timeout": "1m",
    "tcp-max-retrans-timeout": "5m",
    "tcp-syn-received-timeout": "5s",
    "tcp-syn-sent-timeout": "5s",
    "tcp-time-wait-timeout": "1m",
    "tcp-unacked-timeout": "5m",
    "total-entries": "87",
	"total-ip4-entries: "499",
    "total-ip6-entries: "1",
    "udp-stream-timeout": "3m",
    "udp-timeout": "10s"
}
*/

// ResourceIPConnectionTracking https://manual.mikrotik.com/docs/cli-reference/ip/firewall/connection/tracking/
func ResourceIPConnectionTracking() *schema.Resource {

	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/ip/firewall/connection/tracking"),
		MetaId:           PropId(Name),
		MetaSkipFields:   PropSkipFields("total_entries", "total_ip4_entries", "total_ip6_entries"),

		"active_ipv4": {
			Type:         schema.TypeBool,
			Computed:     true,
			ComputedWhen: []string{"enabled"},
			Description:  "Whether connection tracking works for IPv4 at the moment.",
		},
		"active_ipv6": {
			Type:         schema.TypeBool,
			Computed:     true,
			ComputedWhen: []string{"enabled"},
			Description:  "Whether connection tracking works for IPv6 at the moment.",
		},
		"enabled": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Allows to disable or enable connection tracking: `auto`, `yes` or `no`. The default is `auto`: " +
				"connection tracking is off until the router has an enabled filter, mangle or NAT rule. Without " +
				"connection tracking several firewall features do not work, for example rules with `connection_state` " +
				"and masquerade.",
			ValidateFunc:     ValidationAutoYesNo,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"generic_timeout": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Timeout for all other connection entries",
			ValidateFunc:     ValidationTime,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"icmp_timeout": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "ICMP connection timeout",
			ValidateFunc:     ValidationTime,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"liberal_tcp_tracking": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "Enables or disables liberal TCP connection tracking by toggling the kernel parameter " +
				"nf_conntrack_tcp_be_liberal. When set to `yes`, the system mark only out of window RST segments as INVALID." +
				"\n\n`Enabling this setting may allow malformed packets that would otherwise be considered invalid by the " +
				"firewall's connection-state matcher. This can increase exposure to certain evasion techniques. This " +
				"property should be enabled only when troubleshooting or working around known issues.`",
		},
		"loose_tcp_tracking": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to pick up already established connections. When it is disabled, a packet from the middle of a TCP connection that is not in the connection list is invalid.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"max_entries": {
			Type: schema.TypeString,
			Description: `Max amount of entries that the connection tracking table can hold. This value depends on the installed amount of RAM.
                          Note that the system does not create a maximum_size connection tracking table when it starts, it may increase if the situation demands it and the system still has free ram, but size will not exceed 1048576`,
			Computed: true,
		},
		"tcp_close_timeout": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Timeout of a TCP connection in the `close` state.",
			ValidateFunc:     ValidationTime,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"tcp_close_wait_timeout": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Timeout of a TCP connection in the `close-wait` state.",
			ValidateFunc:     ValidationTime,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"tcp_established_timeout": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Time when established TCP connection times out.",
			ValidateFunc:     ValidationTime,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"tcp_fin_wait_timeout": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Timeout of a TCP connection after the first FIN packet.",
			ValidateFunc:     ValidationTime,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"tcp_last_ack_timeout": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Timeout of a TCP connection in the `last-ack` state.",
			ValidateFunc:     ValidationTime,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"tcp_max_retrans_timeout": {
			Type:     schema.TypeString,
			Optional: true,
			// Documentation did contain the default, I'm getting it from the docker image default (7.10)
			Description:      "Timeout of a TCP connection in which packets are retransmitted and not acknowledged.",
			ValidateFunc:     ValidationTime,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"tcp_syn_received_timeout": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Timeout of a TCP connection after the reply to the first SYN packet, until the handshake is complete.",
			ValidateFunc:     ValidationTime,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"tcp_syn_sent_timeout": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Timeout of a TCP connection for which the router has seen the first SYN packet and no reply.",
			ValidateFunc:     ValidationTime,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"tcp_time_wait_timeout": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Timeout of a TCP connection in the `time-wait` state, after both sides have closed it.",
			ValidateFunc:     ValidationTime,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"tcp_unacked_timeout": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Timeout of an established TCP connection while sent data is not yet acknowledged.",
			ValidateFunc:     ValidationTime,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"udp_stream_timeout": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Specifies the timeout of UDP connections that has seen packets in both directions",
			ValidateFunc:     ValidationTime,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"udp_timeout": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Specifies the timeout for UDP connections that have seen packets in one direction",
			ValidateFunc:     ValidationTime,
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
