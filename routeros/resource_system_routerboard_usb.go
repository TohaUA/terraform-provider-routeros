package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
{
  "type": "auto",
  "usb-mode": "automatic"
}
*/

// https://manual.mikrotik.com/docs/cli-reference/system/routerboard/usb/
func ResourceSystemRouterboardUsb() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/system/routerboard/usb"),
		MetaId:           PropId(Id),

		"type": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "An option to set the type of the USB port. Possible value: `auto`, `mini-PCIe`, `USB-type-A`.",
			ValidateFunc:     validation.StringInSlice([]string{"auto", "mini-PCIe", "USB-type-A"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"usb_mode": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "An option to set the USB port mode. Possible values: `automatic`, `force-host`.",
			ValidateFunc:     validation.StringInSlice([]string{"automatic", "force-host"}, false),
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
