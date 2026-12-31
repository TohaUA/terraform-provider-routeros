package routeros

import (
	"net"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
  {
    ".id": "*7",
    "allow-fast-path": "true",
    "arp": "enabled",
    "arp-timeout": "auto",
    "comment": "Comment",
    "disabled": "false",
    "dont-fragment": "disabled",
    "l2mtu": "65535",
    "loop-protect": "default",
    "loop-protect-disable-time": "5m",
    "loop-protect-send-interval": "5s",
    "loop-protect-status": "off",
    "mac-address": "8A:36:70:DA:F7:FA",
    "max-fdb-size": "4096",
    "mtu": "1500",
    "name": "vxlan1",
    "port": "8472",
    "running": "true",
    "vni": "1",
    "vrf": "main",
    "vteps-ip-version": "ipv4"
  }
*/

// https://manual.mikrotik.com/docs/bridging-and-switching/vxlan/
func ResourceInterfaceVxlan() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/interface/vxlan"),
		MetaId:           PropId(Id),
		// RouterOS refuses an empty value for both, and accepts the removal only of both together.
		MetaSetUnsetFields: PropSetUnsetFields("group", "interface"),

		"allow_fast_path": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "Whether to allow Fast Path processing. Fragmented and flooded packets over VXLAN are redirected " +
				"via a slow path. Fast Path is disabled for VXLAN interface that uses VRF. The setting " +
				"is available since RouterOS version 7.8.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyArp:        PropArpRw,
		KeyArpTimeout: PropArpTimeoutRw,
		KeyComment:    PropCommentRw,
		"checksum": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "Setting controls whether a UDP checksum is calculated in the transmitted outer VXLAN packets:" +
				"\n    - `no` - the UDP checksum is set to zero in transmitted outer packets. This also allows receiving " +
				"VXLAN packets over IPv6 that have a zero UDP checksum." +
				"\n    - `yes` - the UDP checksum is calculated in transmitted outer packets." +
				"\nIf hardware offloading is used for packet transmission, this setting is ignored, and the behavior " +
				"defaults to sending packets with a zero UDP checksum.",
		},
		KeyDisabled: PropDisabledRw,
		"dont_fragment": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "The Don't Fragment (DF) flag controls whether a packet can be broken into smaller packets, " +
				"called fragments, before being sent over a network. When configuring VXLAN, this setting determines " +
				"the presence of the DF flag on the outer IPv4 header and can control packet fragmentation if the encapsulated " +
				"packet exceeds the outgoing interface MTU. This setting has four options:\n  * disabled - the DF flag is " +
				"not set on the outer IPv4 header, which means that packets can be fragmented if they are too large to " +
				"be sent over the outgoing interface. This also allows packet fragmentation when VXLAN uses IPv6 underlay. " +
				"\n  * enabled - the DF flag is always set on the outer IPv4 header, which means that packets will not be fragmented " +
				"and will be dropped if they exceed the outgoing interface's MTU. This also avoids packet fragmentation " +
				"when VXLAN uses IPv6 underlay.\n  * auto - the same as enabled for a hardware-offloaded VXLAN on supported devices, and the " +
				"same as inherit without hardware offload. RouterOS returns `auto` for both `auto` and `inherit`, so the provider " +
				"plans no change between the two.\n  * inherit - The DF flag on the outer IPv4 header is based on the inner " +
				"IPv4 DF flag. If the inner IPv4 header has the DF flag set, the outer IPv4 header will also have it " +
				"set. If the packet exceeds the outgoing interface's MTU and DF is set, it will be dropped. If the inner " +
				"packet is non-IP, the outer IPv4 header will not have the DF flag set and packets can be fragmented. " +
				"If the inner packet is IPv6, the outer IPv4 header will always set the DF flag and packets cannot be " +
				"fragmented. Note that when VXLAN uses IPv6 underlay, this setting does not have any effect and is treated " +
				"the same as disabled. The setting is available since RouterOS version 7.8.",
			ValidateFunc: validation.StringInSlice([]string{"disabled", "enabled", "auto", "inherit"}, false),
			DiffSuppressFunc: func(k, old, new string, d *schema.ResourceData) bool {
				return AlwaysPresentNotUserProvided(k, old, new, d) || AliasEqual("inherit", "auto")(k, old, new, d)
			},
		},
		"group": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "When specified, a multicast group address can be used to forward broadcast, unknown-unicast, " +
				"and multicast traffic between VTEPs. This property requires specifying the interface setting. The interface " +
				"will use IGMP or MLD to join the specified multicast group, make sure to add the necessary PIM and IGMP/MLD " +
				"configuration. When this property is set, the vteps-ip-version automatically gets updated to the used " +
				"multicast IP version. An IPv4 or IPv6 multicast address. To change the IP version of an existing group, also set " +
				"`vteps_ip_version`.",
			ValidateFunc: validation.IsIPAddress,
			// RouterOS returns the short form of an IPv6 address.
			DiffSuppressFunc: func(k, old, new string, d *schema.ResourceData) bool {
				ip := net.ParseIP(old)
				return ip != nil && ip.Equal(net.ParseIP(new))
			},
		},
		"hw": {
			Type:             schema.TypeBool,
			Optional:         true,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyHwOffloaded: computedWhen(PropHwOffloadedRo, "hw"),
		"interface": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Interface name used for multicast forwarding. This property requires specifying the group " +
				"setting.",
		},
		KeyL2Mtu: computedWhen(PropL2MtuRo, KeyInterface),
		"learning": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "Setting controls whether inner source MAC addresses and remote VTEP IP/IPv6 addresses " +
				"are learned dynamically from received packets.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"local_address": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Specifies the local source address for the VXLAN interface. If not set, one IP address of " +
				"the egress interface will be selected as a source address for VXLAN packets. When the property is set, " +
				"the vteps-ip-version automatically gets updated to the used local IP version. The setting is available " +
				"since RouterOS version 7.7.",
		},
		KeyLoopProtect:             PropLoopProtectRw,
		KeyLoopProtectDisableTime:  PropLoopProtectDisableTimeRw,
		KeyLoopProtectSendInterval: PropLoopProtectSendIntervalRw,
		KeyLoopProtectStatus:       computedWhen(PropLoopProtectStatusRo, KeyLoopProtect),
		KeyMacAddress:              PropMacAddressRw("Static MAC address of the interface. A randomly generated MAC address will be assigned when not specified.", false),
		"max_fdb_size": {
			Type:     schema.TypeInt,
			Optional: true,
			Description: "Limits the maximum number of MAC addresses that VXLAN can store in the forwarding database " +
				"(FDB).",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyMtu:     PropMtuRw(),
		KeyName:    PropName("Name of the interface."),
		KeyRunning: PropRunningRo,
		"port": {
			Type:             schema.TypeInt,
			Optional:         true,
			Description:      "Used UDP port number.",
			ValidateFunc:     Validation64k,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"rem_csum": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Changes the Remote Checksum Offload (RCO) settings for VXLAN interface. RCO is a " +
				"technique for eliding the inner checksum of an encapsulated datagram, allowing the outer checksum " +
				"to be offloaded by network driver. It does, however, involve a change to the encapsulation protocols, " +
				"which the receiver must also support. For this reason, it is disabled by default and setting is " +
				"available to ensure compatibility with systems that rely on this feature.\n" +
				"If hardware offloading is used, this setting is ignored, and the behavior defaults to `none`.",
			ValidateFunc:     validation.StringInSlice([]string{"both", "none", "rx", "tx"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"ttl": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"vni": {
			Type:             schema.TypeInt,
			Optional:         true,
			Description:      "VXLAN Network Identifier (VNI).",
			ValidateFunc:     validation.IntAtLeast(1),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyVrf: PropVrfRw,
		"vteps_ip_version": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Used IP protocol version for statically configured VTEPs. The RouterOS VXLAN interface does " +
				"not support dual-stack, any configured remote VTEPs with the opposite IP version will be ignored. When " +
				"multicast group or local-address properties are set, the vteps-ip-version automatically gets updated " +
				"to the used IP version. The setting is available since RouterOS version 7.6.",
			ValidateFunc:     validation.StringInSlice([]string{"ipv4", "ipv6"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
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

		Schema: resSchema,
	}
}
