package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

// ResourceDhcpServer https://manual.mikrotik.com/docs/cli-reference/ip/dhcp-server/
func ResourceDhcpServer() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/ip/dhcp-server"),
		MetaId:           PropId(Id),

		"ipv6_only_preferred": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "Send the IPv6-Only Preferred DHCP option (108) to clients that request it, allowing them " +
				"to use IPv6 without an IPv4 lease. Requires RouterOS 7.25.1 or later.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"add_arp": {
			Type:        schema.TypeBool,
			Optional:    true,
			Description: "Whether to add dynamic ARP entry. ",
		},
		"add_dns_entries": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "Whether the DHCP server creates a dynamic DNS A record for each bound lease. The name of the record is " +
				"the client host name followed by `add_dns_entries_suffix`. Introduced in RouterOS 7.23.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"add_dns_entries_suffix": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Suffix appended to the client host name in the DNS entries created by `add_dns_entries`, for example " +
				"`lan` for `laptop.lan`. It cannot be empty; the default is `lan`. When the DHCP network has no " +
				"`domain`, the server also sends this suffix to the clients as the domain name. Introduced in RouterOS " +
				"7.23.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"address_pool": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "IP pool, from which to take IP addresses for the clients. If set to static-only, then only " +
				"the clients that have a static lease (added in lease submenu) will be allowed.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"address_lists": {
			Type:        schema.TypeSet,
			Optional:    true,
			Description: "Address list to which address will be added if lease is bound.",
			Elem: &schema.Schema{
				Type: schema.TypeString,
			},
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"allow_dual_stack_queue": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "Creates a single simple queue entry for both IPv4 and IPv6 addresses, uses the MAC address and " +
				"DUID for identification. Requires IPv6 DHCP Server to have this option enabled as well to work properly.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"always_broadcast": {
			Type:        schema.TypeBool,
			Optional:    true,
			Description: "Always send replies as broadcasts even if destination IP is known.",
		},
		"authoritative": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Option changes the way how a server responds to DHCP requests.",
			ValidateFunc:     validation.StringInSlice([]string{"after-10sec-delay", "after-2sec-delay", "yes", "no"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"bootp_lease_time": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Accepts two predefined options or time value: * forever - lease never expires " +
				"* lease-time - use time from lease-time parameter",
		},
		"bootp_support": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Support for BOOTP clients.",
			ValidateFunc:     validation.StringInSlice([]string{"none", "static", "dynamic"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"client_mac_limit": {
			Type:        schema.TypeInt,
			Optional:    true,
			Description: "Specifies whether to limit specific number of clients per single MAC address.",
		},
		"conflict_detection": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "Allows to disable/enable conflict detection. If option is enabled, then whenever server tries " +
				"to assign a lease it will send ICMP and ARP messages to detect whether such address in the network " +
				"already exist. If any of above get reply address is considered already used. Conflict detection must " +
				"be disabled when any kind of DHCP client limitation per port or per mac is used.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyComment: PropCommentRw,
		"delay_threshold": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "If secs field in DHCP packet is smaller than delay-threshold, then this packet is ignored. " +
				"If set to none - there is no threshold (all DHCP packets are processed).",
		},
		"dhcp_option_set": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Use custom set of DHCP options defined in option sets menu.",
		},
		"dynamic_lease_identifiers": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Identifiers the server uses to recognize a client for dynamic leases, separated with commas: `client-mac`, `client-id` and `opt-82`. Default: `client-mac,client-id`.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"support_broadband_tr101": {
			Type:        schema.TypeBool,
			Optional:    true,
			Description: "Whether to pass additional Option 82 suboptions to the RADIUS server, as described in RFC 4679 and Broadband Forum TR-101.",
		},
		KeyDisabled: PropDisabledRw,
		KeyDynamic:  PropDynamicRo,
		"insert_queue_before": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Specify where to place dynamic simple queue entries for static DHCP leases with rate-limit parameter set.",
		},
		KeyInterface: PropInterfaceRw,
		KeyInvalid:   computedWhen(PropInvalidRo, KeyInterface, KeyDisabled),
		"lease_script": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "A script that will be executed after a lease is assigned or de-assigned.",
		},
		"lease_time": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "The time that a client may use the assigned address. The client will try to renew this " +
				"address after half of this time and will request a new address after the time limit expires.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyName: PropNameForceNewRw,
		"parent_queue": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Parent of the dynamic simple queues created for leases with a `rate-limit`.",
		},
		"relay": {
			Type:         schema.TypeString,
			Optional:     true,
			Description:  "Which requests the server answers. `0.0.0.0` (default) - only requests from directly connected clients. `255.255.255.255` - requests from any DHCP relay, except those answered by another server that has the address of this relay set. An IP address - only requests from the DHCP relay with this address.",
			ValidateFunc: ValidationIpAddress,
		},
		"src_address": {
			Type:         schema.TypeString,
			Optional:     true,
			Description:  "The address which the DHCP client must send requests to in order to renew an IP address lease.",
			ValidateFunc: ValidationIpAddress,
		},
		"use_framed_as_classless": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "Forward RADIUS Framed-Route as a DHCP Classless-Static-Route to DHCP-client.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"use_radius": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Whether to use RADIUS server.",
			ValidateFunc:     validation.StringInSlice([]string{"yes", "no", "accounting"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"use_reconfigure": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "Allow the server to send Reconfigure (forcerenew) messages to clients, prompting them to renew " +
				"configuration without waiting for their lease to expire.",
		},
	}
	addAPI725Fields(resSchema)
	return &schema.Resource{
		CreateContext: DefaultCreate(resSchema),
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: DefaultUpdate(resSchema),
		DeleteContext: DefaultDelete(resSchema),
		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		SchemaVersion: 1,

		Schema: resSchema,
	}
}
