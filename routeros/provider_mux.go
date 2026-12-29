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

// sdkServer replaces the configuration that terraform-plugin-sdk v2.41 generates for `terraform plan -generate-config-out`.
// That one contains the implicit "id", which Terraform then rejects. It also resolves conflicts between attributes, and
// counts an empty string or a zero as a value: it can drop the setting in use without a message.
type sdkServer struct {
	tfprotov5.ProviderServer
	provider *schema.Provider
}

// GenerateResourceConfig follows the rules Terraform applies when a provider does not generate the configuration itself:
// https://github.com/hashicorp/terraform/blob/v1.17.3/internal/genconfig/generate_config.go (ExtractLegacyConfigFromState).
// The mux server always announces this call, so leaving it to Terraform is not possible.
func (s *sdkServer) GenerateResourceConfig(ctx context.Context, req *tfprotov5.GenerateResourceConfigRequest) (*tfprotov5.GenerateResourceConfigResponse, error) {
	resource := s.provider.ResourcesMap[req.TypeName]
	if resource == nil || req.State == nil || len(req.State.MsgPack) == 0 {
		return s.ProviderServer.GenerateResourceConfig(ctx, req)
	}

	block := resource.CoreConfigSchema()
	state, err := msgpack.Unmarshal(req.State.MsgPack, block.ImpliedType())
	if err != nil {
		return nil, err
	}
	if state.IsNull() {
		return s.ProviderServer.GenerateResourceConfig(ctx, req)
	}

	config, err := cty.Transform(state, func(path cty.Path, value cty.Value) (cty.Value, error) {
		if len(path) == 0 || value.IsNull() {
			return value, nil
		}
		// The path without the steps into a list, set or map. A step into an attribute finds nothing: it has no schema of
		// its own.
		current := block
		for i, step := range path {
			attrStep, ok := step.(cty.GetAttrStep)
			if !ok {
				if i == len(path)-1 {
					return value, nil
				}
				continue
			}
			if nested := current.BlockTypes[attrStep.Name]; nested != nil {
				if i == len(path)-1 && nested.Deprecated {
					return cty.NullVal(value.Type()), nil
				}
				current = &nested.Block
				continue
			}

			attr := current.Attributes[attrStep.Name]
			if attr == nil || i < len(path)-1 {
				return value, nil
			}
			implicitID := len(path) == 1 && attrStep.Name == "id" && attr.Computed && attr.Optional
			empty := value.Type() == cty.String && attr.Optional && value.AsString() == ""
			if attr.Deprecated || (attr.Computed && !attr.Optional) || implicitID || empty {
				return cty.NullVal(value.Type()), nil
			}
		}

		return value, nil
	})
	if err != nil {
		return nil, err
	}

	packed, err := msgpack.Marshal(config, block.ImpliedType())
	if err != nil {
		return nil, err
	}

	return &tfprotov5.GenerateResourceConfigResponse{Config: &tfprotov5.DynamicValue{MsgPack: packed}}, nil
}
