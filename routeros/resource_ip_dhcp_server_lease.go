package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

// ResourceDhcpServerLease https://manual.mikrotik.com/docs/cli-reference/ip/dhcp-server/lease/
func ResourceDhcpServerLease() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/ip/dhcp-server/lease"),
		MetaId:           PropId(Id),

		"active_address": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "The IP address of the machine currently holding the DHCP lease.",
		},
		"active_agent_circuit_id": {
			Type:     schema.TypeString,
			Computed: true,
			Description: "The actual Option 82 Agent Circuit ID suboption seen for the client currently holding the " +
				"lease, as opposed to the `agent_circuit_id` matcher configured on a static lease.",
		},
		"active_agent_remote_id": {
			Type:     schema.TypeString,
			Computed: true,
			Description: "The actual Option 82 Agent Remote ID suboption seen for the client currently holding the " +
				"lease, as opposed to the `agent_remote_id` matcher configured on a static lease.",
		},
		"active_client_id": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Actual client-id of the client.",
		},
		"active_hostname": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "The hostname of the machine currently holding the DHCP lease.",
		},
		"active_mac_address": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "The MAC address of of the machine currently holding the DHCP lease.",
		},
		"address": {
			Type:        schema.TypeString,
			Required:    true,
			Description: "The IP address of the DHCP lease to be created.",
		},
		"address_lists": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Address list to which address will be added if lease is bound.",
		},
		"active_server": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Actual dhcp server, which serves this client.",
		},
		"agent_circuit_id": {
			Type:     schema.TypeString,
			Computed: true,
			Description: "Circuit ID of DHCP relay agent. If each character should be valid ASCII text symbol or else " +
				"this value is displayed as hex dump.",
		},
		"agent_remote_id": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Remote ID, set by DHCP relay agent.",
		},
		"allow_dual_stack_queue": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "Creates a single simple queue entry for both IPv4 and IPv6 addresses, uses the MAC address " +
				"and DUID for identification.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"always_broadcast": {
			Type:        schema.TypeBool,
			Optional:    true,
			Description: "Send all replies as broadcasts.",
		},
		"class_id": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Class ID of the client. This option is available in RouterOS starting from version 7.16.",
		},
		"block_access": {
			Type:        schema.TypeBool,
			Optional:    true,
			Default:     false,
			Description: "Whether to block access for this DHCP client (true|false).",
		},
		"blocked": {
			Type:         schema.TypeBool,
			Computed:     true,
			ComputedWhen: []string{"block_access"},
			Description:  "Whether the lease is blocked.",
		},
		// bridge_port ?
		"client_id": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "If specified, must match DHCP 'client identifier' option of the request.",
		},
		KeyComment:  PropCommentRw,
		KeyDisabled: PropDisabledRw,
		"dhcp_option": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Add additional DHCP options.",
		},
		"dhcp_option_set": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Add additional set of DHCP options.",
		},
		"dynamic": {
			Type:        schema.TypeBool,
			Computed:    true,
			Description: "Whether the dhcp lease is static or dynamic. Dynamic leases are not guaranteed to continue to be assigned to that specific device.",
		},
		"expires_after": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Time until lease expires.",
		},
		"host_name": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "The hostname of the device",
		},
		"insert_queue_before": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Specify where to place dynamic simple queue entries for static DHCP leases with " +
				"rate-limit parameter set.",
		},
		"last_seen": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"lease_time": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Lease time for this client. When it is not set or is `0s`, the `lease_time` of the DHCP server is used.",
		},
		"mac_address": {
			Type:             schema.TypeString,
			Required:         true,
			Description:      "The MAC addreess of the DHCP lease to be created.",
			ValidateFunc:     validation.IsMACAddress,
			DiffSuppressFunc: MacAddressEqual,
		},
		"radius": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Shows if this dynamic lease is authenticated by RADIUS or not.",
		},
		"rate_limit": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Adds a dynamic simple queue to limit IP's bandwidth to a specified rate. " +
				"Requires the lease to be static.",
		},
		"server": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Server name which serves this client.",
		},
		"status": {
			Type:         schema.TypeString,
			Computed:     true,
			ComputedWhen: []string{"address", "client_id", KeyDisabled, "mac_address", "server"},
			Description:  "Lease status.",
		},
		"src_mac_address": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Source MAC address.",
		},
		"use_src_mac": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "When this option is set server uses source MAC address instead of received CHADDR to " +
				"assign address.",
		},
	}
	addAPI725Fields(resSchema)
	return &schema.Resource{
		Description: "Creates a DHCP lease on the mikrotik device.",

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
