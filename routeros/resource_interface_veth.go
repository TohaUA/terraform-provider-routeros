package routeros

import (
	"strings"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
  {
    ".id": "*8",
    "address": "192.168.100.2/24",
    "comment": "comment",
    "disabled": "false",
    "gateway": "192.168.100.1",
    "name": "veth1",
    "running": "true"
  }
*/

// https://manual.mikrotik.com/docs/containers/veth/
func ResourceInterfaceVeth() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/interface/veth"),
		MetaId:           PropId(Id),

		"address": {
			Type:        schema.TypeSet,
			Optional:    true,
			Description: "Ip address.",
			Elem: &schema.Schema{
				Type:         schema.TypeString,
				ValidateFunc: validation.IsCIDR,
			},
		},
		KeyComment:  PropCommentRw,
		KeyDisabled: PropDisabledRw,
		"dhcp": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "Whether RouterOS runs a DHCP client for the container on this interface and applies the lease inside the container.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"gateway": {
			Type:         schema.TypeString,
			Optional:     true,
			Description:  "Gateway IP address.",
			ValidateFunc: validation.IsIPv4Address,
		},
		"gateway6": {
			Type:         schema.TypeString,
			Optional:     true,
			Description:  "Gateway IPv6 address.",
			ValidateFunc: validation.IsIPv6Address,
		},
		KeyMacAddress: {
			Type:         schema.TypeString,
			Description:  "MAC address.",
			Optional:     true,
			Computed:     true,
			ValidateFunc: validation.IsMACAddress,
			DiffSuppressFunc: func(k, old, new string, d *schema.ResourceData) bool {
				if old != "" && d.GetRawConfig().GetAttr(k).IsNull() {
					return true
				}
				return strings.EqualFold(old, new)
			},
		},
		KeyName:    PropName("Interface name."),
		KeyRunning: PropRunningRo,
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
