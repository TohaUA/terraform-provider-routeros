package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
  {
    ".id": "*3",
    "interface": "vxlan1",
    "port": "8472",
    "remote-ip": "::"
  }
*/

// https://manual.mikrotik.com/docs/cli-reference/interface/vxlan/vteps/
func ResourceInterfaceVxlanVteps() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/interface/vxlan/vteps"),
		MetaId:           PropId(Id),

		KeyComment:     PropCommentRw,
		KeyDisabled:    PropDisabledRw,
		KeyHwOffloaded: PropHwOffloadedRo,
		KeyInterface:   PropInterfaceRw,
		"port": {
			Type:             schema.TypeInt,
			Optional:         true,
			Description:      "Used UDP port number.",
			ValidateFunc:     Validation64k,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"remote_ip": {
			Type:         schema.TypeString,
			Optional:     true,
			Description:  "The IPv4 or IPv6 destination address of remote VTEP.",
			ValidateFunc: validation.IsIPAddress,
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
