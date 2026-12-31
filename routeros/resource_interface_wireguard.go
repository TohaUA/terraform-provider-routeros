package routeros

import (
	"context"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/customdiff"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
  {
    ".id": "*55",
    "disabled": "false",
    "listen-port": "13231",
    "mtu": "1420",
    "name": "wireguard1",
    "private-key": "gLP306E2BCZBeyZ0ILrS5Ubdg4VjkFYiWkg7HpKYM10=",
    "public-key": "HhbyDzG6loyFAsB040GvnOcRH1Ks+M44utp6REaWPxo=",
    "running": "true"
  }
*/

// ResourceInterfaceWireguard https://manual.mikrotik.com/docs/virtual-private-networks/wireguard/
func ResourceInterfaceWireguard() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/interface/wireguard"),
		MetaId:           PropId(Id),

		KeyComment:  PropCommentRw,
		KeyDisabled: PropDisabledRw,
		"listen_port": {
			Type:         schema.TypeInt,
			Required:     true,
			Description:  "Port for WireGuard service to listen on for incoming sessions.",
			ValidateFunc: validation.IntBetween(1, 65535),
		},
		KeyMtu:  PropMtuRw(),
		KeyName: PropNameForceNewRw,
		"private_key": {
			Type:      schema.TypeString,
			Optional:  true,
			Sensitive: true,
			WriteOnly: true,
			Description: "A base64 private key. If not specified, it will be automatically " +
				"generated upon interface creation. This is a write-only attribute (not stored in plan or state); increment `private_key_wo_version` to update it.",
		},
		"private_key_wo_version": PropWriteOnlyVersion("private_key"),
		"public_key": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "A base64 public key is calculated from the private key.",
		},
		KeyRunning: PropRunningRo,
	}

	return &schema.Resource{
		CreateContext: DefaultCreate(resSchema),
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			diags := ResourceUpdate(ctx, resSchema, d, m)
			if diags.HasError() {
				// Keep the prior state. With the new private_key_wo_version in it, no later apply would send the key.
				d.Partial(true)
				return diags
			}
			if m.(Client).GetTransport() != TransportAPI {
				return diags
			}
			// Unlike REST, the API does not return the changed interface with its new public key.
			return append(diags, ResourceRead(ctx, resSchema, d, m)...)
		},
		DeleteContext: DefaultDelete(resSchema),
		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		// A new private key gives a new public key, and it is not known yet: an ephemeral private key differs between plan
		// and apply. Marking it lets the peers that use public_key wait for it.
		CustomizeDiff: customdiff.ComputedIf("public_key", func(_ context.Context, d *schema.ResourceDiff, _ interface{}) bool {
			return d.HasChange("private_key_wo_version") || !d.NewValueKnown("private_key_wo_version")
		}),

		SchemaVersion: 1,

		Schema: resSchema,
	}
}
