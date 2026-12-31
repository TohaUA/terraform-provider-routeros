package routeros

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov5"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-mux/tf5to6server"
	"github.com/hashicorp/terraform-plugin-mux/tf6muxserver"
	sdk "github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/sdkadapter"
)

// serverOf serves the provider with the library that a test wants. SDKv2 is there to compare the Framework with it.
func serverOf(t *testing.T, p *schema.Provider, framework bool) *routerServer {
	t.Helper()
	if framework {
		return newRouterServer(p)
	}
	upgraded, err := tf5to6server.UpgradeServer(context.Background(), func() tfprotov5.ProviderServer {
		return destroyPlanner{providerOnSDK(p).GRPCProvider()}
	})
	if err != nil {
		t.Fatal(err)
	}
	server, err := tf6muxserver.NewMuxServer(context.Background(), func() tfprotov6.ProviderServer { return upgraded })
	if err != nil {
		t.Fatal(err)
	}

	return &routerServer{fullProviderServer: server.ProviderServer().(fullProviderServer), provider: p, onSDK: true}
}

// destroyPlanner announces PlanDestroy, which the SDK does not. Without it the mux server answers the plan of a destroy
// itself, and the warning of a destroy would never be seen.
type destroyPlanner struct{ tfprotov5.ProviderServer }

func (s destroyPlanner) GetMetadata(ctx context.Context, req *tfprotov5.GetMetadataRequest) (*tfprotov5.GetMetadataResponse, error) {
	resp, err := s.ProviderServer.GetMetadata(ctx, req)
	if err == nil {
		resp.ServerCapabilities = withPlanDestroy(resp.ServerCapabilities)
	}
	return resp, err
}

func (s destroyPlanner) GetProviderSchema(ctx context.Context, req *tfprotov5.GetProviderSchemaRequest) (*tfprotov5.GetProviderSchemaResponse, error) {
	resp, err := s.ProviderServer.GetProviderSchema(ctx, req)
	if err == nil {
		resp.ServerCapabilities = withPlanDestroy(resp.ServerCapabilities)
	}
	return resp, err
}

func withPlanDestroy(announced *tfprotov5.ServerCapabilities) *tfprotov5.ServerCapabilities {
	capabilities := tfprotov5.ServerCapabilities{}
	if announced != nil {
		capabilities = *announced
	}
	capabilities.PlanDestroy = true
	return &capabilities
}

// providerOnSDK serves the provider with terraform-plugin-sdk alone.
func providerOnSDK(p *schema.Provider) *sdk.Provider {
	configured := *p
	configured.ConfigureContextFunc = func(ctx context.Context, d *schema.ResourceData) (any, diag.Diagnostics) {
		meta, diags := p.ConfigureContextFunc(ctx, d)
		p.SetMeta(meta)
		return meta, diags
	}
	return sdkadapter.Provider(&configured, p.Meta)
}
