package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

/*
{
  "bytes": "true",
  "dst-address": "true",
  "dst-address-mask": "true",
  "dst-mac-address": "true",
  "dst-port": "true",
  "first-forwarded": "true",
  "gateway": "true",
  "icmp-code": "true",
  "icmp-type": "true",
  "igmp-type": "true",
  "in-interface": "true",
  "ip-header-length": "true",
  "ip-total-length": "true",
  "ipv6-flow-label": "true",
  "is-multicast": "true",
  "last-forwarded": "true",
  "nat-dst-address": "true",
  "nat-dst-port": "true",
  "nat-events": "false",
  "nat-src-address": "true",
  "nat-src-port": "true",
  "out-interface": "true",
  "packets": "true",
  "protocol": "true",
  "src-address": "true",
  "src-address-mask": "true",
  "src-mac-address": "true",
  "src-port": "true",
  "sys-init-time": "true",
  "tcp-ack-num": "true",
  "tcp-flags": "true",
  "tcp-seq-num": "true",
  "tcp-window-size": "true",
  "tos": "true",
  "ttl": "true",
  "udp-length": "true"
}
*/

// https://manual.mikrotik.com/docs/cli-reference/ip/traffic-flow/ipfix/
func ResourceIpTrafficFlowIpfix() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath:   PropResourcePath("/ip/traffic-flow/ipfix"),
		MetaId:             PropId(Id),
		MetaSetUnsetFields: PropSetUnsetFields("nat_events"),
		MetaTransformSet:   PropTransformSet("ip_total_lenght: ip-total-length"),

		"bytes": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: total number of bytes processed in the flow.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"dst_address": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: the destination IP address of the flow.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"dst_address_mask": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: network mask for the destination address.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"dst_mac_address": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: destination MAC address.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"dst_port": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: destination port number.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"first_forwarded": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: timestamp of the first packet forwarded in a flow.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"gateway": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: IP address of the gateway through which the flow was routed.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"icmp_code": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: ICMP code for error messaging and operational information.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"icmp_type": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: type of ICMP message, important for diagnostic messages.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"igmp_type": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: type of Internet Group Management Protocol operation.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"in_interface": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: interface through which packets of the flow are received.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"ip_header_length": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: length of the IP header.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"ip_total_lenght": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: total length of the IP packet (RouterOS `ip-total-length`).",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"ipv6_flow_label": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: label field from an IPv6 header, used to classify flows.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"is_multicast": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: the flag that indicates whether the flow is a multicast flow.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"last_forwarded": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: timestamp of the last packet forwarded in a flow.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"nat_dst_address": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: translated destination IP address by NAT.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"nat_dst_port": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: translated destination port number by NAT.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"nat_events": {
			Type:     schema.TypeString,
			Optional: true,
			// RouterOS prints it always and ignores an unset. A router that nobody has changed has false.
			Default: "false",
			Description: "Whether to include this field in the flow records: events related to Network Address Translation for the flow. " +
				"Default: `false`. Removing it from the configuration sets it back to the default.",
			// An unset was the only effect of an empty text, so it has none.
			DiffSuppressFunc: func(_, _, new string, _ *schema.ResourceData) bool { return new == "" },
		},
		"nat_src_address": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: translated source IP address by NAT.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"nat_src_port": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: translated source port number by NAT.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"out_interface": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: interface through which packets of the flow are sent out.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"packets": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: number of packets processed in the flow.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"protocol": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: protocol number (e.g., TCP, UDP, ICMP).",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"src_address": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: the source IP address of the flow.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"src_address_mask": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: network mask for the source address, useful in summarizing data.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"src_mac_address": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: source MAC address.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"src_port": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: source port number.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"sys_init_time": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: system initialization time, can be used for timing analysis.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"tcp_ack_num": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: acknowledgment number in a TCP connection.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"tcp_flags": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: flags from the TCP header (e.g., SYN, ACK).",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"tcp_seq_num": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: sequence number in a TCP connection.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"tcp_window_size": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: window size in a TCP connection, indicating the scale of received data buffering.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"tos": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: Type of Service field in the IP header, indicating priority and handling of the packet.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"ttl": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: Time To Live for the packet, decremented by each router to prevent infinite loops.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"udp_length": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to include this field in the flow records: length of the UDP payload.",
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
