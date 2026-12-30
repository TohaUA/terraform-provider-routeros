package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

/*
{
    ".id": "*1",
    "disabled": "false",
    "name": "steering1",
    "neighbor-group": "something",
    "rrm": "true",
    "wnm": "true"
}
*/

// https://manual.mikrotik.com/docs/cli-reference/interface/wifi/steering/
func ResourceWifiSteering() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/interface/wifi/steering"),
		MetaId:           PropId(Id),

		KeyComment:  PropCommentRw,
		KeyDisabled: PropDisabledRw,
		KeyName:     PropName("Name of the steering profile."),
		"neighbor_group": {
			Type:        schema.TypeList,
			Optional:    true,
			Elem:        &schema.Schema{Type: schema.TypeString},
			Description: "Neighbor group of potential roaming candidates.",
		},
		"rrm": {
			Type:        schema.TypeBool,
			Optional:    true,
			Description: "An option to enable sending 802.11k neighbor reports.",
		},
		"wnm": {
			Type:        schema.TypeBool,
			Optional:    true,
			Description: "An option to enable sending 802.11v BSS transition management requests.",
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
