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
			Type:       schema.TypeInt,
			Optional:   true,
			Deprecated: refusedArgument("port of routeros_interface_vxlan"),
			Description: "RouterOS 7.25 has no such property, so it cannot be used: RouterOS refuses every create or update that " +
				"sends it. Use `port` of `routeros_interface_vxlan`.",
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
		UpdateContext: updateWithoutRemoved(resSchema),
		DeleteContext: DefaultDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema: resSchema,
	}
}
