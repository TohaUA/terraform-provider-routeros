package routeros

import (
	"context"

	sdk "github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/sdkadapter"
)

// providerOnSDK serves the provider with terraform-plugin-sdk alone, to compare the mux server with it.
func providerOnSDK(p *schema.Provider) *sdk.Provider {
	configured := *p
	configured.ConfigureContextFunc = func(ctx context.Context, d *schema.ResourceData) (any, diag.Diagnostics) {
		meta, diags := p.ConfigureContextFunc(ctx, d)
		p.SetMeta(meta)
		return meta, diags
	}
	return sdkadapter.Provider(&configured, p.Meta)
}
