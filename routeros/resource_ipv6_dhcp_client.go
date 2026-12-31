package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
[
   {
        ".id": "*1",
        "add-default-route": "false",
        "dhcp-options": "",
        "dhcp-server-v6": "fe80::",
        "disabled": "false",
        "duid": "0x000003434343443",
        "interface": "if-name",
        "invalid": "false",
        "pool-name": "blacknight-pub-addr",
        "pool-prefix-length": "64",
        "prefix": "2a01:----:/56, 6d16h56m8s",
        "prefix-hint": "::/0",
        "request": "prefix",
        "status": "bound",
        "use-peer-dns": "true"
    }
]
*/

// ResourceIPv6DhcpClient https://manual.mikrotik.com/docs/cli-reference/ipv6/dhcp-client/
func ResourceIPv6DhcpClient() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/ipv6/dhcp-client"),
		MetaId:           PropId(Id),

		"accept_prefix_without_address": {
			Type:             schema.TypeBool,
			Optional:         true,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"add_default_route": {
			Type:        schema.TypeBool,
			Optional:    true,
			Default:     false,
			Description: "Whether to add default IPv6 route after a client connects.",
		},
		"address": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "IPv6 address, which is assigned to DHCPv6 Client from the Server.",
		},
		"allow_reconfigure": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "Allow reconfigure messages.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"check_gateway": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Method on how to check gateway reachability.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyComment: PropCommentRw,
		"custom_iana_id": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Allow to specify custom IANA ID.",
			DiffSuppressFunc: HexEqual,
		},
		"custom_iapd_id": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Allow to specify custom IAPD ID.",
			DiffSuppressFunc: HexEqual,
		},
		"default_route_distance": {
			Type:             schema.TypeInt,
			Optional:         true,
			Description:      "Distance of default route. Applicable if add-default-route is set to yes.",
			ValidateFunc:     validation.IntBetween(0, 255),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"default_route_tables": {
			Type:     schema.TypeSet,
			Optional: true,
			Description: "List of routing tables to which default route must be added. Table name can be proceeded with " +
				"\":x\" where x would be the distance for the route to be installed with.",
			Elem: &schema.Schema{
				Type: schema.TypeString,
			},
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"dhcp_options": {
			Type:             schema.TypeSet,
			Optional:         true,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
			Description:      "Options sent to the DHCP server. When omitted, retain the router's default (fqdn on RouterOS 7.25.1). Set an empty set to send no options.",
			Elem: &schema.Schema{
				Type: schema.TypeString,
			},
		},
		"dhcp_server_v6": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "The IPv6 address of the DHCP server",
		},
		KeyDisabled: PropDisabledRw,
		"duid": {
			Type:         schema.TypeString,
			Computed:     true,
			ComputedWhen: []string{KeyInterface, "use_interface_duid"},
			Description: "Auto-generated DUID that is sent to the server. DUID is generated using one of the MAC " +
				"addresses available on the router.",
		},
		KeyDynamic: PropDynamicRo,
		"expires_after": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "A time when the IPv6 prefix expires (specified by the DHCPv6 server).",
		},
		"gateway": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "The IP address of the gateway which is assigned by DHCP server.",
		},
		KeyInterface: PropInterfaceRw,
		KeyInvalid:   computedWhen(PropInvalidRo, KeyInterface, KeyDisabled),
		"pool_name": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Name of the IPv6 pool in which received IPv6 prefix will be added",
		},
		"pool_prefix_length": {
			Type:     schema.TypeInt,
			Optional: true,
			Description: "Prefix length that the pool with the received IPv6 prefix hands out, for example `64`. It must be equal " +
				"to or longer than the received prefix. When it is not set, the length is chosen automatically, for " +
				"example `64` for a received `/56`.",
			ValidateFunc: validation.IntBetween(0, 128),
		},
		"prefix": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Shows received IPv6 prefix from DHCPv6-PD server",
		},
		"prefix_address_lists": {
			Type:     schema.TypeSet,
			Optional: true,
			Elem: &schema.Schema{
				Type: schema.TypeString,
			},
			Description:      "Names of the firewall address lists to which received prefix will be added.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"prefix_hint": {
			Type:             schema.TypeString,
			Optional:         true,
			Computed:         true,
			Description:      "Include a preferred prefix length.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"rapid_commit": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "Enable DHCP rapid commit (fast address assignment)",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"request": {
			Type:        schema.TypeList,
			Required:    true,
			Description: "To choose if the DHCPv6 request will ask for the address, info or the IPv6 prefix.",
			Elem: &schema.Schema{
				Type:         schema.TypeString,
				ValidateFunc: validation.StringInSlice([]string{"info", "address", "prefix"}, false),
			},
		},
		"script": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Run this script on the DHCP-client status change. Available variables:" +
				"\n  * pd-valid - if the prefix is acquired by the client;" +
				"\n  * pd-prefix - the prefix acquired by the client if any;" +
				"\n  * na-valid - if the address is acquired by the client;" +
				"\n  * na-address - the address acquired by the client if any." +
				"\n  * options - array of received options (only ROSv7)",
		},
		"status": {
			Type:         schema.TypeString,
			Computed:     true,
			ComputedWhen: []string{KeyInterface, KeyDisabled},
			Description: "Shows the status of DHCPv6 Client:" +
				"\n  * stopped - dhcpv6 client is stopped" +
				"\n  * searching - sending `solicit` and trying to get `advertise`" +
				"\n  * requesting - sent `request` waiting for `reply`" +
				"\n  * bound - received `reply`. Prefix assigned." +
				"\n  * renewing - sent `renew`, waiting for `reply`" +
				"\n  * rebinding - sent `rebind`, waiting for `reply`" +
				"\n  * error - reply was not received in time or some other error occurred." +
				"\n  * stopping - sent `release`",
		},
		"use_interface_duid": {
			Type:        schema.TypeBool,
			Optional:    true,
			Description: "Specifies the MAC address of the specified interface as the DHCPv6 client DUID.",
		},
		"use_peer_dns": {
			Type:        schema.TypeBool,
			Optional:    true,
			Default:     true,
			Description: "Whether to accept the DNS settings advertised by the IPv6 DHCP Server.",
		},
		"validate_server_duid": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "Whether to validate the DUID of the IPv6 DHCP Server.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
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
