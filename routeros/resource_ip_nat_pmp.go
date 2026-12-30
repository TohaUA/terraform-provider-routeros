package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// ResourceNatPmpSettings https://manual.mikrotik.com/docs/cli-reference/ip/nat-pmp/
func ResourceNatPmpSettings() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/ip/nat-pmp"),
		MetaId:           PropId(Id),

		KeyEnabled: PropEnabled("Enable NAT-PMP service."),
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
