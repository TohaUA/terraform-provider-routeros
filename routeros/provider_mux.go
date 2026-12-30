package routeros

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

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
	return newMuxServer(ctx, &sdkServer{ProviderServer: sdkProvider.GRPCProvider(), provider: sdkProvider})
}

func newMuxServer(ctx context.Context, sdk *sdkServer) (tfprotov6.ProviderServer, error) {
	upgradedServer, err := tf5to6server.UpgradeServer(ctx, func() tfprotov5.ProviderServer { return sdk })
	if err != nil {
		return nil, err
	}

	muxServer, err := tf6muxserver.NewMuxServer(ctx,
		func() tfprotov6.ProviderServer { return upgradedServer },
		providerserver.NewProtocol6(newFrameworkProvider(sdk.provider)),
	)
	if err != nil {
		return nil, err
	}

	server, ok := muxServer.ProviderServer().(fullProviderServer)
	if !ok {
		return nil, fmt.Errorf("the mux server %T lacks a part of the protocol", muxServer.ProviderServer())
	}

	return newStoppableServer(server), nil
}

// fullProviderServer is everything the mux server implements. terraform-plugin-go looks for the optional parts with type
// assertions, so a wrapper has to keep them.
type fullProviderServer interface {
	tfprotov6.ProviderServer
	tfprotov6.ActionServer
	tfprotov6.ListResourceServer
	tfprotov6.StateStoreServer
}

// stopGracePeriod is how long StopProvider waits for the running actions. They stop as soon as they are cancelled.
const stopGracePeriod = 10 * time.Second

// stoppableServer delivers the error of an action that Terraform interrupts. terraform-plugin-go v0.31.0 drops every
// event of an action once StopProvider has returned, and Terraform takes the missing result for a success: after a
// Ctrl-C it would go on with a change although the backup before it failed. So StopProvider cancels the running actions
// and waits until they have sent their results. The Framework cancels them too, but not one that has only just started.
type stoppableServer struct {
	fullProviderServer

	mu      sync.Mutex
	stopped bool
	running map[chan struct{}]context.CancelFunc // the channel is closed when the action has sent its result
}

func newStoppableServer(server fullProviderServer) *stoppableServer {
	return &stoppableServer{fullProviderServer: server, running: map[chan struct{}]context.CancelFunc{}}
}

func (s *stoppableServer) InvokeAction(ctx context.Context, req *tfprotov6.InvokeActionRequest) (*tfprotov6.InvokeActionServerStream, error) {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil, fmt.Errorf("%s did not run: Terraform is stopping the provider", req.ActionType)
	}
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(ctx)
	s.running[done] = cancel
	s.mu.Unlock()

	finish := func() {
		s.mu.Lock()
		delete(s.running, done)
		s.mu.Unlock()
		cancel()
		close(done)
	}

	// Terraform validates a configuration only while some values can still be unknown.
	validation, err := s.ValidateActionConfig(ctx, &tfprotov6.ValidateActionConfigRequest{ActionType: req.ActionType, Config: req.Config})
	if err != nil {
		finish()
		return nil, err
	}
	if slices.ContainsFunc(validation.Diagnostics, func(d *tfprotov6.Diagnostic) bool { return d.Severity == tfprotov6.DiagnosticSeverityError }) {
		return &tfprotov6.InvokeActionServerStream{Events: func(push func(tfprotov6.InvokeActionEvent) bool) {
			defer finish()
			push(tfprotov6.InvokeActionEvent{Type: tfprotov6.CompletedInvokeActionEventType{Diagnostics: validation.Diagnostics}})
		}}, nil
	}

	stream, err := s.fullProviderServer.InvokeAction(ctx, req)
	if err != nil {
		finish()
		return nil, err
	}

	return &tfprotov6.InvokeActionServerStream{Events: func(push func(tfprotov6.InvokeActionEvent) bool) {
		defer finish()
		stream.Events(push)
	}}, nil
}

func (s *stoppableServer) StopProvider(ctx context.Context, req *tfprotov6.StopProviderRequest) (*tfprotov6.StopProviderResponse, error) {
	s.mu.Lock()
	// For good: terraform-plugin-go drops the results until after this call has returned. Terraform only stops a provider to end.
	s.stopped = true
	running := slices.Collect(maps.Keys(s.running))
	for _, cancel := range s.running {
		cancel()
	}
	s.mu.Unlock()

	resp, err := s.fullProviderServer.StopProvider(ctx, req)

	ctx, cancel := context.WithTimeout(ctx, stopGracePeriod)
	defer cancel()
	for _, done := range running {
		select {
		case <-done:
		case <-ctx.Done():
		}
	}

	return resp, err
}

// sdkServer replaces the configuration that terraform-plugin-sdk v2.41 generates for `terraform plan -generate-config-out`.
// That one contains the implicit "id", which Terraform then rejects. It also resolves conflicts between attributes, and
// counts an empty string or a zero as a value: it can drop the setting in use without a message.
type sdkServer struct {
	tfprotov5.ProviderServer
	provider *schema.Provider

	writes sync.Map // the *menuWrites of each menu
}

// The mux server answers the plan of a destroy itself unless the server announces PlanDestroy, and the SDK does not. The
// warning of a destroy would never be seen.
func (s *sdkServer) GetMetadata(ctx context.Context, req *tfprotov5.GetMetadataRequest) (*tfprotov5.GetMetadataResponse, error) {
	resp, err := s.ProviderServer.GetMetadata(ctx, req)
	if err == nil {
		resp.ServerCapabilities = withPlanDestroy(resp.ServerCapabilities)
	}
	return resp, err
}

func (s *sdkServer) GetProviderSchema(ctx context.Context, req *tfprotov5.GetProviderSchemaRequest) (*tfprotov5.GetProviderSchemaResponse, error) {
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
