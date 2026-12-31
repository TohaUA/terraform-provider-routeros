package routeros

import (
	"strings"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// ResourceInterfaceWireguardPeer https://manual.mikrotik.com/docs/cli-reference/interface/wireguard/peers/
func ResourceInterfaceWireguardPeer() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/interface/wireguard/peers"),
		MetaId:           PropId(Id),

		"allowed_address": {
			Type:     schema.TypeList,
			Required: true,
			Description: "List of IP (v4 or v6) addresses with CIDR masks from which incoming traffic for this peer " +
				"is allowed and to which outgoing traffic for this peer is directed. The catch-all 0.0.0.0/0 may be " +
				"specified for matching all IPv4 addresses, and ::/0 may be specified for matching all IPv6 addresses.",
			Elem: &schema.Schema{
				Type: schema.TypeString,
				// ValidateFunc: ValidationIpAddress,
			},
		},
		"client_allowed_address": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "The `AllowedIPs` written into the generated client configuration (the QR code / exported " +
				"peer config), not the router's own `allowed-address`. Accepts a comma separated list of IPv4/IPv6 " +
				"prefixes; the exported configuration defaults to `0.0.0.0/0, ::/0`. Configurable since RouterOS 7.21.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"client_address": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "When imported using a qr code for a client (for example, a phone), then this address for the " +
				"wg interface is set on that device.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"client_dns": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "DNS servers included in the generated client configuration. This does not change the DNS configuration of the router.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"client_endpoint": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "IP address or hostname used as the endpoint in the generated client configuration. The listen port of the WireGuard interface is appended to it.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"client_keepalive": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Same as persistent-keepalive but from peer side.",
			ValidateFunc:     ValidationTime,
			DiffSuppressFunc: TimeEqual,
		},
		"client_listen_port": {
			Type:     schema.TypeInt,
			Optional: true,
			Description: "The local port upon which this WireGuard tunnel will listen for incoming traffic from peers, " +
				"and the port from which it will source outgoing packets.",
			ValidateFunc:     Validation64k,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"client_mtu": {
			Type:             schema.TypeInt,
			Optional:         true,
			Description:      "MTU written into the generated client configuration. Requires RouterOS 7.25.1 or later.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"current_endpoint_address": {
			Type:         schema.TypeString,
			Computed:     true,
			ComputedWhen: []string{"endpoint_address", "endpoint_port"},
			Description:  "The most recent source IP address of correctly authenticated packets from the peer.",
		},
		"current_endpoint_port": {
			Type:         schema.TypeInt,
			Computed:     true,
			ComputedWhen: []string{"endpoint_address", "endpoint_port"},
			Description:  "The most recent source IP port of correctly authenticated packets from the peer.",
		},
		KeyComment:  PropCommentRw,
		KeyDisabled: PropDisabledRw,
		KeyDynamic:  PropDynamicRo,
		"endpoint_address": {
			Type:        schema.TypeString,
			Optional:    true,
			Computed:    true,
			Description: "An endpoint IP or hostname can be left blank to allow remote connection from any address.",
		},
		"endpoint_port": {
			Type:        schema.TypeString,
			Optional:    true,
			Computed:    true,
			Description: "An endpoint port can be left blank to allow remote connection from any port.",
		},
		KeyInterface: PropInterfaceRw,
		"is_responder": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "Specifies if peer is intended to be connection initiator or only responder. Should be used on " +
				"WireGuard devices that are used as `servers` for other devices as clients to connect to. Otherwise the router will " +
				"repeatedly try to connect to `endpoint-address` " +
				"or `current-endpoint-address` causing " +
				"unnecessary system logs to be written.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"last_handshake": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Time in seconds after the last successful handshake.",
		},
		KeyName: PropNameOptional("Name of the peer, used as a reference in WireGuard logs."),
		"persistent_keepalive": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "A seconds interval, between 1 and 65535 inclusive, of how often to send an authenticated " +
				"empty packet to the peer for the purpose of keeping a stateful firewall or NAT mapping valid " +
				"persistently. For example, if the interface very rarely sends traffic, but it might at anytime " +
				"receive traffic from a peer, and it is behind NAT, the interface might benefit from having a " +
				"persistent keepalive interval of 25 seconds.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
			ValidateFunc:     ValidationDurationBetween(1, 65535),
		},
		"preshared_key": {
			Type:      schema.TypeString,
			Optional:  true,
			Sensitive: true,
			WriteOnly: true,
			Description: "A **base64** preshared key. Optional, and may be omitted. This option adds an additional layer " +
				"of symmetric-key cryptography to be mixed into the already existing public-key cryptography, for " +
				"post-quantum resistance. This is a write-only attribute (not stored in plan or state); increment `preshared_key_wo_version` to update it.",
		},
		"preshared_key_wo_version": PropWriteOnlyVersion("preshared_key"),
		"private_key": {
			Type:        schema.TypeString,
			Sensitive:   true,
			WriteOnly:   true,
			Optional:    true,
			Description: "A base64 private key. If not specified, it will be automatically generated upon peer creation. This is a write-only attribute (not stored in plan or state); increment `private_key_wo_version` to update it.",
		},
		"private_key_wo_version": PropWriteOnlyVersion("private_key"),
		"public_key": {
			Type:        schema.TypeString,
			Required:    true,
			Description: "The remote peer's calculated public key. Surrounding ASCII whitespace is normalized, matching RouterOS 7.25.2.",
			StateFunc: func(value interface{}) string {
				// RouterOS accepts ASCII padding, but rejects Unicode whitespace.
				return strings.Trim(value.(string), " \t\r\n\v\f")
			},
		},
		"rx": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "The total amount of bytes received from the peer.",
		},
		"tx": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "The total amount of bytes transmitted to the peer.",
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
