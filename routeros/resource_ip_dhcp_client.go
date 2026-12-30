package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

// ResourceDhcpClient https://manual.mikrotik.com/docs/cli-reference/ip/dhcp-client/
func ResourceDhcpClient() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/ip/dhcp-client"),
		MetaId:           PropId(Id),

		"add_default_route": {
			Type:         schema.TypeString,
			Optional:     true,
			Computed:     true,
			Description:  "Whether to install default route in routing table received from DHCP server.",
			ValidateFunc: validation.StringInSlice([]string{"yes", "no", "special-classless"}, false),
		},
		"address": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "IP address and netmask, which is assigned to DHCP Client from the Server.",
		},
		"allow_reconfigure": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "Whether to accept Reconfigure (FORCERENEW) messages from the DHCP server. On such a message, the client renews its lease immediately.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"check_gateway": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Method on how to check gateway reachability.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyComment: PropCommentRw,
		"default_route_distance": {
			Type:         schema.TypeInt,
			Optional:     true,
			Default:      1,
			Description:  "Distance of default route. Applicable if add-default-route is set to yes.",
			ValidateFunc: validation.IntBetween(0, 255),
			// Default route distance returns as empty when the dhcp-client is searching.
			// This produces inconsistent results, for this case, we will suppress changes.
			DiffSuppressFunc: func(k, old, new string, d *schema.ResourceData) bool {
				if old == new || new == "" {
					return true
				}
				return false
			},
		},
		"default_route_tables": {
			Type:        schema.TypeSet,
			Optional:    true,
			Description: "Routing tables to add the default route to, as `table` or `table:distance` entries.",
			Elem: &schema.Schema{
				Type: schema.TypeString,
			},
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"dhcp_options": {
			Type:        schema.TypeString,
			Optional:    true,
			Default:     "hostname,clientid",
			Description: "Options that are sent to the DHCP server.",
		},
		"dhcp_server": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "The IP address of the DHCP server.",
		},
		KeyDisabled: PropDisabledRw,
		"dscp": {
			Type:     schema.TypeInt,
			Optional: true,
			Description: "Sets the DSCP (Differentiated Services Code Point) value for outgoing DHCP client packets. " +
				"This value is part of the IP header and is used to indicate the desired Quality of Service (QoS) " +
				"level for network traffic.",
			ValidateFunc:     validation.IntBetween(0, 63),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyDynamic: PropDynamicRo,
		"expires_after": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "A time when the lease expires (specified by the DHCP server).",
		},
		"gateway": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "The IP address of the gateway which is assigned by DHCP server.",
		},
		KeyInterface: PropInterfaceRw,
		KeyInvalid:   computedWhen(PropInvalidRo, KeyInterface, KeyDisabled),
		"name": {
			Type:     schema.TypeString,
			Computed: true,
			Description: "Name of the DHCP client. RouterOS generates it, for example " +
				"`client1`. Read-only in this provider.",
		},
		"primary_dns": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "The IP address of the first DNS resolver, that was assigned by the DHCP server.",
		},
		"primary_ntp": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "The IP address of the primary NTP server, assigned by the DHCP server.",
		},
		"script": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Script that runs when the client gets a lease and when it loses or releases the lease.",
		},
		"secondary_dns": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "The IP address of the second DNS resolver, assigned by the DHCP server.",
		},
		"secondary_ntp": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "The IP address of the secondary NTP server, assigned by the DHCP server.",
		},
		"status": {
			Type:         schema.TypeString,
			Computed:     true,
			ComputedWhen: []string{KeyInterface, KeyDisabled, "add_default_route"},
		},
		"use_broadcast": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Whether to set broadcast bit in DHCPDISCOVER and DHCPREQUEST messages." +
				"\n    -  `always` - broadcast bit is set always" +
				"\n    -  `both` - broadcast bit is set only first 15 seconds" +
				"\n    -  `never` - broadcast bit is not set",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"use_peer_dns": {
			Type:     schema.TypeBool,
			Optional: true,
			Default:  true,
			Description: "Whether to use the DNS servers received from the DHCP server. They are added to the dynamic servers of " +
				"`/ip/dns`.",
		},
		"use_peer_ntp": {
			Type:     schema.TypeBool,
			Optional: true,
			Default:  true,
			Description: "Whether to accept the NTP settings advertised by DHCP Server (will override the settings " +
				"put in the /system ntp client submenu).",
		},
		"use_reconfigure": {
			Type:       schema.TypeBool,
			Optional:   true,
			Deprecated: refusedArgument("allow_reconfigure"),
			Description: "The RouterOS DHCP client has no such property, so it cannot be used: RouterOS refuses every create or update that sends it. Use `allow_reconfigure` to accept Reconfigure messages " +
				"from the DHCP server.",
		},
		"vlan_priority": {
			Type:     schema.TypeInt,
			Optional: true,
			Description: "If the DHCP client is running on a VLAN interface (`/interface/vlan`), you can specify the " +
				"Priority Code Point (PCP) value. PCP is a 3-bit field in the VLAN header used to mark the priority of " +
				"packets within a VLAN, allowing traffic to be prioritized accordingly. This setting applies only to " +
				"VLAN interfaces and affects the priority of outgoing DHCP client packets.",
			ValidateFunc:     validation.IntBetween(0, 7),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
	}
	return &schema.Resource{
		CreateContext: DefaultCreate(resSchema),
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: updateWithoutRemoved(resSchema),
		DeleteContext: DefaultDelete(resSchema),
		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema: resSchema,
	}
}
