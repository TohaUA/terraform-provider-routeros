package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

// https://manual.mikrotik.com/docs/cli-reference/radius/
func ResourceRadius() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/radius"),
		MetaId:           PropId(Id),

		"accounting_backup": {
			Type:        schema.TypeBool,
			Optional:    true,
			Default:     false,
			Description: "Whether the RADIUS server gets a copy of every accounting request of its services, in addition to the server that answers. Such a server gets no authentication requests.",
		},
		"accounting_port": {
			Type:         schema.TypeInt,
			Optional:     true,
			Default:      1813,
			Description:  "RADIUS server port used for accounting.",
			ValidateFunc: Validation64k,
		},
		"address": {
			Type:        schema.TypeString,
			Required:    true,
			Description: "IPv4 or IPv6 address of RADIUS server.",
		},
		"authentication_port": {
			Type:         schema.TypeInt,
			Optional:     true,
			Default:      1812,
			Description:  "RADIUS server port used for authentication.",
			ValidateFunc: Validation64k,
		},
		"called_id": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "The RADIUS server is used only for requests with this Called-Station-Id. For PPPoE it is the service name, for PPTP and L2TP the IP address of the server.",
		},
		"certificate": {
			Type:        schema.TypeString,
			Optional:    true,
			Default:     "none",
			Description: "Certificate to use for communication with RADIUS Server with RadSec enabled.",
		},
		KeyComment:  PropCommentRw,
		KeyDisabled: PropDisabledRw,
		"domain": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Microsoft Windows domain of client passed to RADIUS servers that require domain validation.",
		},
		"protocol": {
			Type:         schema.TypeString,
			Optional:     true,
			Default:      "udp",
			Description:  "An option specifies the protocol to use when communicating with the RADIUS Server.",
			ValidateFunc: validation.StringInSlice([]string{"radsec", "udp"}, false),
		},
		"radsec_timeout": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Timeout after which the request should be resent over RadSec protocol.",
			DiffSuppressFunc: TimeEqual,
		},
		"realm": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Explicitly stated realm (user domain), so the users do not have to provide proper ISP domain name in the user name.",
		},
		"require_message_auth": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "An option whether to require `Message-Authenticator` in received Access-Accept/Challenge/Reject messages.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
			ValidateFunc:     validation.StringInSlice([]string{"no", "yes-for-request-resp"}, false),
		},
		"secret": {
			Type:        schema.TypeString,
			Optional:    true,
			Sensitive:   true,
			WriteOnly:   true,
			Description: "The shared secret to access the RADIUS server. This is a write-only attribute (not stored in plan or state); increment `secret_wo_version` to update it.",
		},
		"secret_wo_version": PropWriteOnlyVersion("secret"),
		"service": {
			Type:     schema.TypeSet,
			Optional: true,
			Elem: &schema.Schema{
				Type: schema.TypeString,
				ValidateFunc: validation.StringInSlice([]string{"hotspot", "login", "ppp", "wireless",
					"dhcp", "ipsec", "dot1x"}, false),
			},
			Description: "A set of router services that will use the RADIUS server. Possible values: " +
				"`hotspot`, `login`, `ppp`, `wireless`, `dhcp`, `ipsec`, `dot1x`.",
		},
		"src_address": {
			Type:         schema.TypeString,
			Optional:     true,
			Description:  "Source IPv4/IPv6 address of the packets sent to the RADIUS server.",
			ValidateFunc: validation.IsIPAddress,
		},
		"status": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"timeout": {
			Type:             schema.TypeString,
			Optional:         true,
			Default:          "300ms",
			Description:      "A timeout, after which the request should be resent.",
			DiffSuppressFunc: TimeEqual,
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

		Schema:        resSchema,
		SchemaVersion: 1,
	}
}

// https://manual.mikrotik.com/docs/cli-reference/radius/incoming/
func ResourceRadiusIncoming() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/radius/incoming"),
		MetaId:           PropId(Name),

		"accept": {
			Type:        schema.TypeBool,
			Optional:    true,
			Default:     false,
			Description: "An option whether to accept the unsolicited messages.",
		},
		"port": {
			Type:         schema.TypeInt,
			Optional:     true,
			Default:      3799,
			Description:  "The port number to listen for the requests on.",
			ValidateFunc: Validation64k,
		},
		"vrf": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "VRF on which service is listening for incoming connections. This option is available in RouterOS starting from version 7.4.",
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
