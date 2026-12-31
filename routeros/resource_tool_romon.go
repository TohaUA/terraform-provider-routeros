package routeros

import (
	"context"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/customdiff"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

/*
	   enabled: yes
	        id: 00:00:00:00:00:00
	current-id: DC:2C:6E:E7:10:6B
*/

// https://manual.mikrotik.com/docs/management-tools/romon/
func ResourceToolRomon() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/tool/romon"),
		MetaId:           PropId(Id),
		// Terraform reserves the name `id`.
		MetaTransformSet: PropTransformSet("romon_id: id"),

		"current_id": {
			Type:     schema.TypeString,
			Computed: true,
			Description: "RoMON ID currently in use. RouterOS selects it from the MAC address of a port when no " +
				"`romon_id` is set.",
		},
		KeyEnabled: PropEnabled("Whether RoMON is enabled."),
		"romon_id": PropMacAddressRw("MAC address to use as the RoMON ID of this router. This is the RouterOS property "+
			"`id`, which has another name here because Terraform reserves `id`. RouterOS reports `00:00:00:00:00:00` "+
			"when no ID is set.", false),
		"secrets":            propRomonSecrets("A port with its own secrets in `routeros_tool_romon_port` uses those instead."),
		"secrets_wo_version": PropWriteOnlyVersion("secrets"),
	}

	return &schema.Resource{
		Description: "Manage the RoMON (Router Management Overlay Network) settings in `/tool/romon`. " +
			"Destroying the resource leaves the settings on the router: set `enabled = false` to turn RoMON off.",

		CreateContext: DefaultSystemCreate(resSchema),
		ReadContext:   romonClearCurrentID(DefaultSystemRead(resSchema)),
		UpdateContext: romonUpdate(romonClearCurrentID(DefaultSystemUpdate(resSchema))),
		DeleteContext: DefaultSystemDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: schema.ImportStatePassthroughContext,
		},

		// HasChange would also report a romon_id that differs only in upper and lower case.
		CustomizeDiff: customdiff.ComputedIf("current_id", func(_ context.Context, d *schema.ResourceDiff, _ interface{}) bool {
			return len(d.GetChangedKeysPrefix(KeyEnabled)) != 0 || len(d.GetChangedKeysPrefix("romon_id")) != 0
		}),

		Schema: resSchema,
	}
}

// romonClearCurrentID drops the RoMON ID in use before next reads the router: an ID that the router no longer reports must
// not stay in the state.
func romonClearCurrentID(
	next func(context.Context, *schema.ResourceData, interface{}) diag.Diagnostics,
) func(context.Context, *schema.ResourceData, interface{}) diag.Diagnostics {
	return func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		if err := d.Set("current_id", ""); err != nil {
			return diag.FromErr(err)
		}
		return next(ctx, d, m)
	}
}

// romonUpdate keeps the prior state when an update fails. With the new secrets_wo_version in it, no later apply would
// send the secrets, and a refresh cannot correct a version that the router does not have.
func romonUpdate(update schema.UpdateContextFunc) schema.UpdateContextFunc {
	return func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		diags := update(ctx, d, m)
		if diags.HasError() {
			d.Partial(true)
		}
		return diags
	}
}

// propRomonSecrets is a string because the SDK does not support write-only lists.
func propRomonSecrets(scope string) *schema.Schema {
	return &schema.Schema{
		Type:      schema.TypeString,
		Optional:  true,
		Sensitive: true,
		WriteOnly: true,
		Description: "Comma-separated list of secrets that authenticate RoMON messages. The router hashes the messages " +
			"it sends with the first secret and accepts messages hashed with any of them. " + scope + " This is a " +
			"write-only attribute (not stored in plan or state); increment `secrets_wo_version` to update it.",
	}
}
