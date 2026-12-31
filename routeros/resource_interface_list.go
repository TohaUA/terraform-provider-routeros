package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

func ResourceInterfaceList() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/interface/list"),
		MetaId:           PropId(Id),

		"builtin": {
			Type:     schema.TypeBool,
			Computed: true,
		},
		"comment": PropCommentRw,
		"dynamic": PropDynamicRo,
		"exclude": {
			Type:     schema.TypeString,
			Optional: true,
		},
		"include": {
			Type:     schema.TypeString,
			Optional: true,
		},
		"name": PropNameForceNewRw,
	}

	return &schema.Resource{
		CreateContext: DefaultCreate(resSchema),
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: DefaultUpdate(resSchema),
		DeleteContext: DefaultDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		SchemaVersion: 1,

		Schema: resSchema,
	}
}
