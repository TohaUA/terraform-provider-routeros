package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

/*
{
  "note": "For authorized use only.",
  "show-at-login": "true",
  "show-at-cli-login": "false"
}
*/

// https://manual.mikrotik.com/docs/cli-reference/system/note/
func ResourceSystemNote() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/system/note"),
		MetaId:           PropId(Id),

		"note": {
			Type:             schema.TypeString,
			Required:         true,
			Description:      "Note that will be displayed.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"show_at_login": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "Whether to show system note on each login.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"show_at_cli_login": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "Whether to show system note before telnet login prompt.",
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
