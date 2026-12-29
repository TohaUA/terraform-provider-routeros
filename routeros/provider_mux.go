package routeros

import (
	"context"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/go-cty/cty/msgpack"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov5"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-mux/tf5to6server"
	"github.com/hashicorp/terraform-plugin-mux/tf6muxserver"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// NewMuxServer serves the SDKv2 provider and the Framework provider as one Protocol v6 provider.
func NewMuxServer(ctx context.Context, sdkProvider *schema.Provider) (tfprotov6.ProviderServer, error) {
	upgradedServer, err := tf5to6server.UpgradeServer(ctx, func() tfprotov5.ProviderServer {
		return &sdkServer{ProviderServer: sdkProvider.GRPCProvider(), provider: sdkProvider}
	})
	if err != nil {
		return nil, err
	}

	muxServer, err := tf6muxserver.NewMuxServer(ctx,
		func() tfprotov6.ProviderServer { return upgradedServer },
		providerserver.NewProtocol6(newFrameworkProvider(sdkProvider)),
	)
	if err != nil {
		return nil, err
	}

	return muxServer.ProviderServer(), nil
}

// sdkServer works around a regression in terraform-plugin-sdk v2.41: the configuration it generates for an imported
// resource contains the implicit "id" attribute, and Terraform then rejects it with "Invalid or unknown key". Drop this
// type once an SDK release leaves "id" out again; TestMuxServerGeneratedConfigOmitsID covers it.
type sdkServer struct {
	tfprotov5.ProviderServer
	provider *schema.Provider
}

func (s *sdkServer) GenerateResourceConfig(ctx context.Context, req *tfprotov5.GenerateResourceConfigRequest) (*tfprotov5.GenerateResourceConfigResponse, error) {
	resp, err := s.ProviderServer.GenerateResourceConfig(ctx, req)
	if err != nil || resp.Config == nil {
		return resp, err
	}

	configType := s.provider.ResourcesMap[req.TypeName].CoreConfigSchema().ImpliedType()
	config, err := msgpack.Unmarshal(resp.Config.MsgPack, configType)
	if err != nil {
		return nil, err
	}

	attrs := config.AsValueMap()
	attrs["id"] = cty.NullVal(cty.String)

	packed, err := msgpack.Marshal(cty.ObjectVal(attrs), configType)
	if err != nil {
		return nil, err
	}
	resp.Config = &tfprotov5.DynamicValue{MsgPack: packed}

	return resp, nil
}
