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

	server, ok := muxServer.ProviderServer().(fullProviderServer)
	if !ok {
		return nil, fmt.Errorf("the mux server %T lacks a part of the protocol", muxServer.ProviderServer())
	}

	return &stoppableServer{fullProviderServer: server, running: map[chan struct{}]struct{}{}}, nil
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
// Ctrl-C it would go on with a change although the backup before it failed. The Framework cancels the action within
// StopProvider, so it is enough to wait there until the action has sent its result.
type stoppableServer struct {
	fullProviderServer

	mu       sync.Mutex
	stopping int
	running  map[chan struct{}]struct{} // closed when the action has sent its result
}

func (s *stoppableServer) InvokeAction(ctx context.Context, req *tfprotov6.InvokeActionRequest) (*tfprotov6.InvokeActionServerStream, error) {
	s.mu.Lock()
	if s.stopping > 0 {
		s.mu.Unlock()
		return nil, fmt.Errorf("%s did not run: Terraform is stopping the provider", req.ActionType)
	}
	done := make(chan struct{})
	s.running[done] = struct{}{}
	s.mu.Unlock()

	finish := func() {
		s.mu.Lock()
		delete(s.running, done)
		s.mu.Unlock()
		close(done)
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
	s.stopping++
	running := slices.Collect(maps.Keys(s.running))
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.stopping--
		s.mu.Unlock()
	}()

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
