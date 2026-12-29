package routeros

import (
	"context"
	"math/big"

	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// ephemeralWireguardKeys is the counterpart of ResourceWireguardKeys that leaves nothing in the state. It has no Configure
// method, because it does not need the router.
type ephemeralWireguardKeys struct{}

type ephemeralWireguardKeysModel struct {
	Number types.Number                 `tfsdk:"number"`
	Keys   []ephemeralWireguardKeyModel `tfsdk:"keys"`
}

type ephemeralWireguardKeyModel struct {
	Private   string `tfsdk:"private"`
	Public    string `tfsdk:"public"`
	Preshared string `tfsdk:"preshared"`
}

func newEphemeralWireguardKeys() ephemeral.EphemeralResource { return ephemeralWireguardKeys{} }

func (ephemeralWireguardKeys) Metadata(_ context.Context, req ephemeral.MetadataRequest, resp *ephemeral.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_wireguard_keys"
}

func (ephemeralWireguardKeys) Schema(_ context.Context, _ ephemeral.SchemaRequest, resp *ephemeral.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Generates key sets for WireGuard tunnels without storing them in the Terraform plan or state.",
		Attributes: map[string]schema.Attribute{
			// Not Int64Attribute: for a fraction it reports an error in the provider.
			"number": schema.NumberAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "The number of key sets, from 1 to 1000. Defaults to 1.",
				Validators:          []validator.Number{wireguardKeysNumberValidator{}},
			},
			"keys": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The generated key sets.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"private": schema.StringAttribute{
							Computed:            true,
							Sensitive:           true,
							MarkdownDescription: "Private key in base64.",
						},
						"public": schema.StringAttribute{
							Computed:            true,
							MarkdownDescription: "Public key in base64, calculated from the private key.",
						},
						"preshared": schema.StringAttribute{
							Computed:            true,
							Sensitive:           true,
							MarkdownDescription: "Preshared key in base64. It is independent of the other two keys.",
						},
					},
				},
			},
		},
	}
}

func (ephemeralWireguardKeys) Open(ctx context.Context, req ephemeral.OpenRequest, resp *ephemeral.OpenResponse) {
	var data ephemeralWireguardKeysModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if data.Number.IsNull() {
		data.Number = types.NumberValue(big.NewFloat(1))
	}

	number, _ := data.Number.ValueBigFloat().Int64()
	for range number {
		private, err := GeneratePrivateKey()
		if err != nil {
			resp.Diagnostics.AddError("Failed to generate a WireGuard private key", err.Error())
			return
		}
		preshared, err := GenerateKey()
		if err != nil {
			resp.Diagnostics.AddError("Failed to generate a WireGuard preshared key", err.Error())
			return
		}

		data.Keys = append(data.Keys, ephemeralWireguardKeyModel{
			Private:   private.String(),
			Public:    private.PublicKey().String(),
			Preshared: preshared.String(),
		})
	}

	resp.Diagnostics.Append(resp.Result.Set(ctx, &data)...)
}

type wireguardKeysNumberValidator struct{}

func (wireguardKeysNumberValidator) Description(context.Context) string {
	return "value must be a whole number between 1 and 1000"
}

func (v wireguardKeysNumberValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v wireguardKeysNumberValidator) ValidateNumber(ctx context.Context, req validator.NumberRequest, resp *validator.NumberResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}

	number := req.ConfigValue.ValueBigFloat()
	if !number.IsInt() || number.Cmp(big.NewFloat(1)) < 0 || number.Cmp(big.NewFloat(1000)) > 0 {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid Attribute Value",
			"The "+v.Description(ctx)+", got: "+req.ConfigValue.String())
	}
}
