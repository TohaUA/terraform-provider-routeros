package routeros

import (
	"context"
	"testing"

	sdkdiag "github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	sdk "github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/sdkadapter"
)

// These helpers run a declaration in terraform-plugin-sdk, as Terraform does for a name that is not moved yet.

type sdkResource struct{ *sdk.Resource }

func onSDK(r *schema.Resource) sdkResource { return sdkResource{sdkadapter.Resource(r)} }

func (r sdkResource) Apply(ctx context.Context, s *terraform.InstanceState, d *terraform.InstanceDiff, meta any) (*terraform.InstanceState, diag.Diagnostics) {
	state, diags := r.Resource.Apply(ctx, s, d, meta)
	return state, ownDiagnostics(diags)
}

func (r sdkResource) RefreshWithoutUpgrade(ctx context.Context, s *terraform.InstanceState, meta any) (*terraform.InstanceState, diag.Diagnostics) {
	state, diags := r.Resource.RefreshWithoutUpgrade(ctx, s, meta)
	return state, ownDiagnostics(diags)
}

func ownDiagnostics(diags sdkdiag.Diagnostics) diag.Diagnostics {
	var own diag.Diagnostics
	for _, d := range diags {
		severity := diag.Error
		if d.Severity == sdkdiag.Warning {
			severity = diag.Warning
		}
		own = append(own, diag.Diagnostic{Severity: severity, Summary: d.Summary, Detail: d.Detail, AttributePath: d.AttributePath})
	}
	return own
}

func providerOnSDK(p *schema.Provider) *sdk.Provider {
	configured := *p
	configured.ConfigureContextFunc = func(ctx context.Context, d *schema.ResourceData) (any, diag.Diagnostics) {
		meta, diags := p.ConfigureContextFunc(ctx, d)
		p.SetMeta(meta)
		return meta, diags
	}
	return sdkadapter.Provider(&configured, p.Meta)
}

func dataOnSDK(r *schema.Resource, state *terraform.InstanceState) *schema.ResourceData {
	return sdkadapter.Data(onSDK(r).Data(state), r.Schema)
}

func dataOfDiff(t *testing.T, r *schema.Resource, state *terraform.InstanceState, diff *terraform.InstanceDiff) *schema.ResourceData {
	t.Helper()
	d, err := sdk.InternalMap(onSDK(r).Schema).Data(state, diff)
	if err != nil {
		t.Fatal(err)
	}
	return sdkadapter.Data(d, r.Schema)
}

// stateOf returns the state of data that dataOnSDK or dataOfDiff has made.
func stateOf(d *schema.ResourceData) *terraform.InstanceState {
	return d.Backend.(interface {
		State() *terraform.InstanceState
	}).State()
}
