package routeros

import (
	"slices"

	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/go-cty/cty"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
[
  {
    ".id": "*0",
    ".nextid": "*1",
    "auto-isolate": "false",
    "bpdu-guard": "false",
    "bridge": "bridge",
    "broadcast-flood": "true",
    "comment": "defconf",
    "debug-info": " prio 0x0 num 2\n
role:Root (1) learn 1 forward 1 infoIs Rcvd edge 0 sendRSTP 1\n
proposing 0 agreed 0 agree 1 synced 1 isolate 0 newInfo 0\n
migration:SENSING tc:ACTIVE\n
ptimes: Msg:0 Max: 5120 FD: 3840 HT: 512\n
pprio: RBI: 8000:744D288FCA7D RPC: 0 BI: 8000:744D288FCA7D tP: 0x1 rP: 0x2\n
dtimes: Msg:256 Max: 5120 FD: 3840 HT: 512\n
dprio: RBI: 8000:744D288FCA7D RPC: 10 BI: 8000:C4AD3407AD79 tP: 0x2 rP: 0x2\n
",
    "designated-bridge": "0x8000.74:4D:28:8F:CA:7D",
    "designated-bridge-id": "0x8000.74:4D:28:8F:CA:7D",
    "designated-cost": "0",
    "designated-port-id": "0x80.6",
    "designated-port-number": "1",
    "disabled": "false",
    "dynamic": "false",
    "edge": "auto",
    "edge-port": "false",
    "edge-port-discovery": "true",
    "external-fdb-status": "false",
    "fast-leave": "false",
    "forward-transitions": "1",
    "forwarding": "true",
    "frame-types": "admit-only-vlan-tagged",
    "horizon": "none",
    "hw": "true",
    "hw-offload": "false",
    "inactive": "false",
    "ingress-filtering": "true",
    "interface": "ether2",
    "internal-path-cost": "10",
    "learn": "auto",
    "learning": "true",
    "multicast-router": "temporary-query",
    "path-cost": "10",
    "point-to-point": "auto",
    "point-to-point-port": "true",
    "port-number": "2",
    "port-id": "0x80.2",
    "priority": "0x80",
    "pvid": "1",
    "restricted-role": "false",
    "restricted-tcn": "false",
    "role": "root-port",
    "rx-bpdu": "0",
    "rx-tc": "0",
    "root-path-cost": "10",
    "sending-rstp": "true",
    "status": "in-bridge",
    "tag-stacking": "false",
    "topology-changes": "0",
    "trusted": "false",
    "tx-bpdu": "2157",
    "tx-tc": "0",
    "unknown-multicast-flood": "true",
    "unknown-unicast-flood": "true"
  },
  {...}
*/

var bridgePortRetryLimit, bridgePortRetryInterval = 3 * time.Second, 100 * time.Millisecond

// bridgePortClient repeats a write that RouterOS refuses with "ambiguous value of interface". Shortly after an enabled member of
// a Wi-Fi MLD is added or set, the API does not accept the name of the MLD if the names of its members begin with it. It took
// about 0.2 seconds on CHR 7.25.3 and 7.26rc4, without a radio. The refused command has changed nothing.
type bridgePortClient struct {
	Client
	ctx context.Context
}

func (c bridgePortClient) GetRouterOSVersion() string {
	return wifi7InputClient{Client: c.Client}.GetRouterOSVersion()
}

func (c bridgePortClient) GetRouterOSBuild() string {
	return wifi7InputClient{Client: c.Client}.GetRouterOSBuild()
}

func (c bridgePortClient) SendRequest(method crudMethod, url *URL, item MikrotikItem, result interface{}) error {
	deadline := time.Now().Add(bridgePortRetryLimit)
	for {
		err := c.Client.SendRequest(method, url, item, result)
		if err == nil || (method != crudCreate && method != crudUpdate) ||
			!strings.Contains(err.Error(), "ambiguous value of interface,") || time.Now().After(deadline) {
			return err
		}
		select {
		case <-c.ctx.Done():
			return err
		case <-time.After(bridgePortRetryInterval):
		}
	}
}

// ResourceInterfaceBridgePort https://manual.mikrotik.com/docs/bridging-and-switching/#port-settings
func ResourceInterfaceBridgePort() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/interface/bridge/port"),
		MetaId:           PropId(Id),
		MetaSkipFields: PropSkipFields("debug_info", "discard_transitions", "forward_transitions", "port_number",
			"rx_bpdu", "rx_tc", "topology_changes", "tx_bpdu", "tx_tc"),

		"nextid": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"actual_path_cost": {
			Type:     schema.TypeInt,
			Computed: true,
			Description: "Shows the actual port path-cost, either manually applied or automatically determined based " +
				"on the interface speed and the port-cost-mode setting. Read-only, reported by " +
				"`/interface/bridge/port monitor`.",
		},
		"auto_isolate": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "When enabled, prevents a port moving from discarding into forwarding state if no BPDUs " +
				"are received from the neighboring bridge. The port will change into a forwarding state only when " +
				"a BPDU is received. This property only has an effect when protocol-mode is set to rstp or mstp and " +
				"edge is set to no.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"bpdu_guard": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "Puts the port into a disabled role when it receives a BPDU, and keeps it there until it is manually disabled and enabled again. This property has no effect when protocol-mode is set to none.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"bridge": {
			Type:     schema.TypeString,
			Required: true,
		},
		"broadcast_flood": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "When enabled, bridge floods broadcast traffic to all bridge egress ports. " +
				"When disabled, drops broadcast traffic on egress ports. ",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyComment: PropCommentRw,
		"designated_bridge": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Root bridge ID (bridge priority and the bridge MAC address).",
		},
		"designated_bridge_id": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Shows the designated bridge identifier, as determined from the port's priority vector.",
		},
		"designated_cost": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Designated cost.",
		},
		"designated_port_id": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Shows the designated port identifier, as determined from the port's priority vector.",
		},
		"designated_port_number": {
			Type:        schema.TypeInt,
			Computed:    true,
			Description: "Designated port number.",
		},
		KeyDisabled: PropDisabledRw,
		KeyDynamic:  PropDynamicRo,
		"edge": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Set port as edge port or non-edge port, or enable edge discovery. " +
				"Edge ports are connected to a LAN that has no other bridges attached. ",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
			ValidateFunc:     validation.StringInSlice([]string{"auto", "no", "no-discover", "yes", "yes-discover"}, false),
		},
		"edge_port": {
			Type:        schema.TypeBool,
			Computed:    true,
			Description: "Whether port is an edge port or not.",
		},
		"edge_port_discovery": {
			Type:        schema.TypeBool,
			Computed:    true,
			Description: "Whether port is set to automatically detect edge ports.",
		},
		// Where external-fdb (auto | no | yes; Default: auto) ???
		"external_fdb_status": {
			Type:        schema.TypeBool,
			Computed:    true,
			Description: "Whether registration table is used instead of forwarding data base.",
		},
		"fast_leave": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "Enables IGMP Fast leave feature on the port.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"forwarding": {
			Type:        schema.TypeBool,
			Computed:    true,
			Description: "Shows if the port is not blocked by (R/M)STP.",
		},
		"frame_types": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Specifies allowed ingress frame types on a bridge port. " +
				"This property only has effect when vlan-filtering is set to yes.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
			ValidateFunc: validation.StringInSlice([]string{"admit-all",
				"admit-only-untagged-and-priority-tagged",
				"admit-only-vlan-tagged"}, false),
		},
		"horizon": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Use split horizon bridging to prevent bridging loops. Set the same value for group of ports, " +
				"to prevent them from sending data to ports with the same horizon value. Split horizon is a software " +
				"feature that disables hardware offloading. This value is integer '0'..'429496729' or 'none'.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"hw": {
			Type:         schema.TypeBool,
			Computed:     true,
			Optional:     true,
			ComputedWhen: []string{KeyDisabled}, // RouterOS 7.25.3 does not print it for a disabled port
			Description:  "Enable or disable Hardware Offloading of the interface.",
		},
		"hw_offload": {
			Type:        schema.TypeBool,
			Computed:    true,
			Description: "Hardware offloading state.",
		},
		"hw_offload_group": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Switch chip used by the port.",
		},
		KeyInactive: PropInactiveRo,
		"ingress_filtering": {
			Type:     schema.TypeBool,
			Optional: true,
			Computed: true,
			Description: "Enables or disables VLAN ingress filtering, which checks if the ingress port is a member of " +
				"the received VLAN ID in the bridge VLAN table. Should be used with frame-types to specify if the " +
				"ingress traffic should be tagged or untagged. This property only has effect when vlan-filtering " +
				"is set to yes.",
		},
		KeyInterface: PropInterfaceRw,
		"internal_path_cost": {
			Type:     schema.TypeInt,
			Optional: true,
			Description: "Path cost to the interface for MSTI0 inside a region. This property only has effect when " +
				"protocol-mode is set to mstp.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"last_topology_change": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Last topology change timer, records time since the last change.",
		},
		"learn": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Changes MAC learning behaviour on a bridge port ",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
			ValidateFunc:     ValidationAutoYesNo,
		},
		"learning": {
			Type:        schema.TypeBool,
			Computed:    true,
			Description: "Shows whether the port is capable of learning MAC addresses.",
		},
		"managed": {
			Type:     schema.TypeBool,
			Computed: true,
			Description: "Read-only status flag reported by RouterOS 7.24 showing whether the bridge port is managed " +
				"by another subsystem. The property is not described in the MikroTik documentation and is exposed " +
				"here only so that it stops being dropped during the schema conversion.",
		},
		"multicast_router": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Changes the state of a bridge port whether IGMP membership reports are going to be " +
				"forwarded to this port.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
			ValidateFunc:     validation.StringInSlice([]string{"disabled", "permanent", "temporary-query"}, false),
		},
		"mvrp_applicant_state": {
			Type:     schema.TypeString,
			Optional: true,
			//Default:  "normal-participant",
			Description: "MVRP applicant options (available since RouterOS 7.15): " +
				"- non-participant - port does not send any MRP messages; " +
				"- normal-participant - port participates normally in MRP exchanges.",
			ValidateFunc:     validation.StringInSlice([]string{"non-participant", "normal-participant"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"mvrp_registrar_state": {
			Type:     schema.TypeString,
			Optional: true,
			//Default:  "normal",
			Description: "MVRP registrar options (available since RouterOS 7.15): " +
				"- fixed - port ignores all MRP messages, and remains Registered (IN) in all configured vlans. " +
				"- normal - port receives MRP messages and handles them according to the standard.",
			ValidateFunc:     validation.StringInSlice([]string{"fixed", "normal"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		// This field has a string value because on the x86 architecture there is no good way to validate
		// values up to 4294967295. And in this case, an overflow occurs with an errors:
		// "Cannot use 4294967295 (untyped int constant) as int value in argument to validation.IntBetween (overflows)"
		// or "Attribute must be a whole number, got 4.294967295e+09".
		"path_cost": {
			Type:     schema.TypeString,
			Optional: true,
			Description: `Path cost to the interface, used by STP to determine the "best" path, used by MSTP to ` +
				`determine "best" path between regions. This property has no effect when protocol-mode is set to none.`,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"point_to_point": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Specifies if a bridge port is connected to a bridge using a point-to-point link for faster " +
				"convergence in case of failure. This property has no effect when protocol-mode is set to none.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
			ValidateFunc:     ValidationAutoYesNo,
		},
		"point_to_point_port": {
			Type:        schema.TypeBool,
			Computed:    true,
			Description: "Whether the port is connected to a bridge port using full-duplex (true) or half-duplex (false).",
		},
		"port_id": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "In Spanning Tree Protocol each port has a unique Port Identifier. Priority[hex] + port number.",
		},
		"priority": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "The priority of the interface, used by STP to determine the root port, " +
				"used by MSTP to determine root port between regions.",
			// ValidateFunc:     validation.IntBetween(0, 240),
			ValidateDiagFunc: func(i interface{}, p cty.Path) diag.Diagnostics {
				min, max := 0, 240

				v, ok := i.(string)
				if !ok {
					return diag.Diagnostics{
						diag.Diagnostic{
							Severity: diag.Error,
							Summary:  "bad value type",
							Detail:   fmt.Sprintf("Value should be a string: %v (type = %T)", v, v),
						},
					}
				}

				value, err := strconv.ParseInt(v, 0, 64)
				if err != nil {
					return diag.Diagnostics{
						diag.Diagnostic{
							Severity: diag.Error,
							Summary:  err.Error(),
							Detail:   fmt.Sprintf("Value should be dec or hex: %v", v),
						},
					}
				}

				if int(value) < min || int(value) > max {
					return diag.Diagnostics{
						diag.Diagnostic{
							Severity: diag.Error,
							Summary:  "value is out of range",
							Detail:   fmt.Sprintf("Expected `priority` to be in the range (%d - %d), got %v", min, max, v),
						},
					}
				}

				if int(value)&0xF > 0 {
					return diag.Diagnostics{
						diag.Diagnostic{
							Severity: diag.Error,
							Summary:  "wrong priority value",
							Detail:   fmt.Sprintf("Only 4 highest bits can be used in priority, got '%04b %04b'", value&0xFF>>4, value&0xF),
						},
					}
				}

				return nil
			},
			DiffSuppressFunc: HexEqual,
		},
		"pvid": {
			Type:     schema.TypeInt,
			Optional: true,
			Description: "Port VLAN ID (pvid) specifies which VLAN the untagged ingress traffic is assigned to. " +
				"This property only has effect when vlan-filtering is set to yes.",
			ValidateFunc:     validation.IntBetween(1, 4096),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"restricted_role": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "Enable the restricted role on a port, used by STP to forbid a port becoming a root port. " +
				"This property only has effect when protocol-mode is set to stp, rstp or mstp.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"restricted_tcn": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "Disable topology change notification (TCN) sending on a port, used by STP to forbid network " +
				"topology changes to propagate. This property only has effect when protocol-mode is set to stp, rstp or mstp.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"role": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "(R/M)STP algorithm assigned role of the port",
		},
		// https://manual.mikrotik.com/docs/bridging-and-switching/#bridge-port-monitoring
		"root_path_cost": {
			Type:        schema.TypeInt,
			Computed:    true,
			Description: "The total cost of the path to the root-bridge.",
		},
		"sending_rstp": {
			Type:     schema.TypeString,
			Computed: true,
			Description: "Whether the port is sending RSTP or MSTP BPDU types. A port will transit to STP type " +
				"when RSTP/MSTP enabled port receives a STP BPDU",
		},
		"status": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Port status ('in-bridge' - port is enabled).",
		},
		"tag_stacking": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "Forces all packets to be treated as untagged packets. Packets on ingress port will be tagged " +
				"with another VLAN tag regardless if a VLAN tag already exists, packets will be tagged with a VLAN ID " +
				"that matches the pvid value and will use EtherType that is specified in ether-type. " +
				"This property only has effect when vlan-filtering is set to yes.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"trusted": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "When enabled, it allows to forward DHCP packets towards DHCP server through this port. " +
				"Mainly used to limit unauthorized servers to provide malicious information for users. " +
				"This property only has effect when dhcp-snooping is set to yes.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"trusted_dhcpv6": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "When enabled, it allows forwarding DHCPv6 packets towards the DHCP server through this port. " +
				"Mainly used to limit unauthorized servers to provide malicious information for users. " +
				"This property only has an effect when dhcpv6-snooping is set to yes.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"trusted_ra": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "Specifies whether the port is permitted to forward IPv6 Router Advertisement messages; set to " +
				"yes for ports connected to legitimate routers and no to block unauthorized sources. " +
				"This property only has an effect when ra-guard is set to yes.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"unknown_multicast_flood": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "When enabled, bridge floods unknown multicast traffic to all bridge egress ports.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"unknown_unicast_flood": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "When enabled, bridge floods unknown unicast traffic to all bridge egress ports.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
	}

	// The state of the port follows the arguments of the port, and the state of its spanning tree also those of the tree.
	port := []string{"bridge", KeyDisabled, KeyInterface}
	tree := []string{"edge", "internal_path_cost", "path_cost", "point_to_point", "priority", "restricted_role"}
	for name, arguments := range map[string][]string{
		"actual_path_cost":       {"path_cost"},
		"designated_bridge":      tree,
		"designated_bridge_id":   tree,
		"designated_cost":        tree,
		"designated_port_id":     tree,
		"designated_port_number": tree,
		"edge_port":              {"edge"},
		"edge_port_discovery":    {"edge"},
		"external_fdb_status":    {"learn"},
		"forwarding":             append([]string{"auto_isolate"}, tree...),
		"hw_offload":             {"horizon", "hw", "tag_stacking"},
		"hw_offload_group":       {"horizon", "hw", "tag_stacking"},
		KeyInactive:              nil,
		"last_topology_change":   tree,
		"learning":               append([]string{"auto_isolate", "learn"}, tree...),
		"point_to_point_port":    {"point_to_point"},
		"port_id":                {"priority"},
		"role":                   tree,
		"root_path_cost":         {"internal_path_cost", "path_cost"},
		"sending_rstp":           nil,
		"status":                 nil,
	} {
		resSchema[name] = computedWhen(resSchema[name], slices.Concat(port, arguments)...)
	}

	addAPI725Fields(resSchema)
	return &schema.Resource{
		CreateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			return ResourceCreate(ctx, resSchema, d, bridgePortClient{m.(Client), ctx})
		},
		ReadContext: DefaultRead(resSchema),
		UpdateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			return ResourceUpdate(ctx, resSchema, d, bridgePortClient{m.(Client), ctx})
		},
		DeleteContext: DefaultDelete(resSchema),
		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema: resSchema,
	}
}
