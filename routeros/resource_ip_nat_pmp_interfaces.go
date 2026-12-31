package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// ResourceNatPmpInterfaces https://manual.mikrotik.com/docs/cli-reference/ip/nat-pmp/interfaces/
func ResourceNatPmpInterfaces() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath:   PropResourcePath("/ip/nat-pmp/interfaces"),
		MetaId:             PropId(Id),
		MetaSetUnsetFields: PropSetUnsetFields("type"),

		KeyDisabled: PropDisabledRw,
		KeyDynamic:  PropDynamicRo,
		"forced_ip": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Allow specifying what public IP to use if the external interface has more than one IP available.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"interface": {
			Type:        schema.TypeString,
			Required:    true,
			Description: "Interface name on which PMP will be running on",
		},
		"type": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "NAT-PMP interface type:" +
				"\n  * external - the interface a global IP address is assigned to" +
				"\n  * internal - router's local interface the clients are connected to",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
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
