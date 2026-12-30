package routeros

import (
	"context"
	"maps"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
  {
    ".id": "*AD",
    "comment": "comment",
    "disabled": "false",
    "name": "pppoe-in1",
    "running": "false",
    "service": "",
    "user": ""
  }
*/

const pppoeServerArgument = "RouterOS refuses this argument here, because it belongs to the PPPoE server. Remove it, and set it in " +
	"routeros_interface_pppoe_server_service instead."

// https://manual.mikrotik.com/docs/cli-reference/interface/pppoe-server/
func ResourceInterfacePppoeServer() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/interface/pppoe-server"),
		MetaId:           PropId(Id),
		MetaSkipFields:   PropSkipFields("encoding", "mru", "mtu", "remote_address", "uptime", "vid"), // only while a client is connected

		"authentication": {
			Type:        schema.TypeSet,
			Optional:    true,
			Deprecated:  pppoeServerArgument,
			Description: "Authentication algorithm. This parameter belongs to `/interface/pppoe-server/server`; the menu of this resource, `/interface/pppoe-server`, does not have it.",
			Elem: &schema.Schema{
				Type:         schema.TypeString,
				ValidateFunc: validation.StringInSlice([]string{"mschap2", "mschap1", "chap", "pap"}, false),
			},
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyComment: PropCommentRw,
		"default_profile": {
			Type:             schema.TypeString,
			Optional:         true,
			Deprecated:       pppoeServerArgument,
			Description:      "Default profile. This parameter belongs to `/interface/pppoe-server/server`; the menu of this resource, `/interface/pppoe-server`, does not have it.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyDisabled: PropDisabledRw,
		KeyInterface: {
			Type:        schema.TypeString,
			Optional:    true,
			Computed:    true,
			Deprecated:  "RouterOS reports this value and does not accept it. Remove it from the configuration.",
			Description: "Interface the client is connected through. RouterOS reports this value, `add` in the menu of this resource does not accept it.",
		},
		"keepalive_timeout": {
			Type:       schema.TypeString,
			Optional:   true,
			Deprecated: pppoeServerArgument,
			Description: "Defines the time period (in seconds) after which the router is starting to send keepalive packets every " +
				"second. If there is no traffic and no keepalive responses arrive for that period of time (i.e. 2 * " +
				"keepalive-timeout), the non responding client is proclaimed disconnected. This parameter belongs to " +
				"`/interface/pppoe-server/server`; the menu of this resource, `/interface/pppoe-server`, does not have it.",
			DiffSuppressFunc: TimeEqual,
		},
		"max_mru": {
			Type:       schema.TypeInt,
			Optional:   true,
			Deprecated: pppoeServerArgument,
			Description: "Maximum Receive Unit. The optimal value is the MTU of the interface the tunnel is working over reduced by 8 " +
				"(so, for 1500-byte Ethernet link, set the MRU to 1492 to avoid fragmentation of packets). This parameter " +
				"belongs to `/interface/pppoe-server/server`; the menu of this resource, `/interface/pppoe-server`, does not have it.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"max_mtu": {
			Type:       schema.TypeInt,
			Optional:   true,
			Deprecated: pppoeServerArgument,
			Description: "Maximum Transmission Unit. The optimal value is the MTU of the interface the tunnel is working over reduced " +
				"by 8 (so, for 1500-byte Ethernet link, set the MTU to 1492 to avoid fragmentation of packets). This " +
				"parameter belongs to `/interface/pppoe-server/server`; the menu of this resource, " +
				"`/interface/pppoe-server`, does not have it.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"max_sessions": {
			Type:             schema.TypeInt,
			Optional:         true,
			Deprecated:       pppoeServerArgument,
			Description:      "Maximum number of clients that the AC can serve. '0' = no limitations. This parameter belongs to `/interface/pppoe-server/server`; the menu of this resource, `/interface/pppoe-server`, does not have it.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"mrru": {
			Type:       schema.TypeString,
			Optional:   true,
			Deprecated: pppoeServerArgument,
			Description: "Maximum packet size that can be received on the link. If a packet is bigger than tunnel MTU, it will be " +
				"split into multiple packets, allowing full size IP or Ethernet packets to be sent over the tunnel. This " +
				"parameter belongs to `/interface/pppoe-server/server`; the menu of this resource, " +
				"`/interface/pppoe-server`, does not have it.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyName: PropName("Interface name."),
		"one_session_per_host": {
			Type:       schema.TypeBool,
			Optional:   true,
			Deprecated: pppoeServerArgument,
			Description: "Allow only one session per host (determined by MAC address). If a host tries to establish a new session, " +
				"the old one will be closed. This parameter belongs to `/interface/pppoe-server/server`; the menu of this " +
				"resource, `/interface/pppoe-server`, does not have it.",
		},
		"pppoe_over_vlan_range": {
			Type:       schema.TypeInt,
			Optional:   true,
			Deprecated: pppoeServerArgument,
			Description: "This setting allows a PPPoE server to operate over 802.1Q VLANs. By default, a PPPoE server only accepts " +
				"untagged packets on its interface. However, in scenarios where clients are on separate VLANs, instead of " +
				"creating multiple 802.1Q VLAN interfaces and bridging them together or configuring individual PPPoE servers " +
				"for each VLAN, you can specify the necessary VLANs directly in the PPPoE server settings. When you specify " +
				"the VLAN IDs, the PPPoE server will accept both untagged packets and 802.1Q tagged packets from clients, " +
				"and it will reply using the same VLAN. This setting can also be applied to both CVLAN and SVLAN interfaces. " +
				"For example, when the use-service-tag=yes option is used on a VLAN interface, enabling QinQ setups as well. " +
				"The setting supports a range of VLAN IDs, as well as individual VLANs specified using comma-separated " +
				"values. For example: pppoe-over-vlan-range=100-115,120,122,128-130. This parameter belongs to " +
				"`/interface/pppoe-server/server`; the menu of this resource, `/interface/pppoe-server`, does not have it.",
		},
		KeyRunning: PropRunningRo,
		"service": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "PPPoE service name. This attribute is required in the ROS 7 version.",
		},
		"service_name": {
			Type:       schema.TypeString,
			Optional:   true,
			Deprecated: pppoeServerArgument,
			Description: "The PPPoE service name. Server will accept clients which sends PADI message with service-names that matches " +
				"this setting or if service-name field in PADI message is not set. This parameter belongs to " +
				"`/interface/pppoe-server/server`; the menu of this resource, `/interface/pppoe-server`, does not have it.",
		},
		"user": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "User name used for authentication. This attribute is required in the ROS 7 version.",
		},
	}

	return &schema.Resource{
		Description: "Manages a static interface for the connection of a PPPoE client, an entry of `/interface/pppoe-server`. For the " +
			"PPPoE server itself, use `routeros_interface_pppoe_server_service`.",
		CreateContext: DefaultCreate(resSchema),
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			request := resSchema
			// RouterOS refuses the interface that it reports itself, so the value in the state must not go back to it.
			if rawConfigAttr(d.GetRawConfig(), KeyInterface).IsNull() {
				reported := *resSchema[KeyInterface]
				reported.Optional = false
				request = maps.Clone(resSchema)
				request[KeyInterface] = &reported
			}
			return ResourceUpdate(ctx, request, d, m)
		},
		DeleteContext: DefaultDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema: resSchema,
	}
}
