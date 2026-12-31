package routeros

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov5"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-mux/tf5to6server"
	"github.com/hashicorp/terraform-plugin-mux/tf6muxserver"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/fwadapter"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/sdkadapter"
)

// NewMuxServer serves everything that p declares as one Protocol v6 provider: the names in frameworkResources and
// frameworkDataSources with the Framework, and the others with SDKv2.
func NewMuxServer(ctx context.Context, p *schema.Provider) (tfprotov6.ProviderServer, error) {
	return newMuxServer(ctx, p, frameworkNames())
}

func newMuxServer(ctx context.Context, p *schema.Provider, served servedNames) (tfprotov6.ProviderServer, error) {
	server, err := newRouterServer(ctx, p, served)
	if err != nil {
		return nil, err
	}

	return newStoppableServer(server), nil
}

func newRouterServer(ctx context.Context, p *schema.Provider, served servedNames) (*routerServer, error) {
	sdkProvider := sdkadapter.Provider(&schema.Provider{
		Schema:         p.Schema,
		ResourcesMap:   without(p.ResourcesMap, served.resources),
		DataSourcesMap: without(p.DataSourcesMap, served.dataSources),
		ConfigureContextFunc: func(ctx context.Context, d *schema.ResourceData) (any, diag.Diagnostics) {
			meta, diags := p.ConfigureContextFunc(ctx, d)
			p.SetMeta(meta)
			return meta, diags
		},
	}, p.Meta)
	upgradedServer, err := tf5to6server.UpgradeServer(ctx, func() tfprotov5.ProviderServer {
		return destroyPlanner{sdkProvider.GRPCProvider()}
	})
	if err != nil {
		return nil, err
	}

	muxServer, err := tf6muxserver.NewMuxServer(ctx,
		func() tfprotov6.ProviderServer { return upgradedServer },
		providerserver.NewProtocol6(newFrameworkProvider(p, served)),
	)
	if err != nil {
		return nil, err
	}

	server, ok := muxServer.ProviderServer().(fullProviderServer)
	if !ok {
		return nil, fmt.Errorf("the mux server %T lacks a part of the protocol", muxServer.ProviderServer())
	}

	framework := map[string]bool{}
	for _, name := range served.resources {
		framework[name] = true
	}

	return &routerServer{fullProviderServer: privateFilter{server, framework}, provider: p, framework: framework}, nil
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

// routerServer adds what this provider does for every resource, whichever plugin library serves it: the record of what a
// configuration sets, the resets, the check for a hosturl, and the generated configuration.
//
// It alone reads and writes its keys in the private data, see privateFilter.
type routerServer struct {
	fullProviderServer
	provider  *schema.Provider
	framework map[string]bool // the resources that the Framework serves

	writes sync.Map // the *menuWrites of each menu
}

// privateFilter hides the private data of SDKv2 and of routerServer from the Framework, which cannot decode it. The keys of
// the Framework begin with a dot. A Framework resource of this provider has none of its own.
type privateFilter struct {
	fullProviderServer
	framework map[string]bool
}

func (s privateFilter) private(typeName string, private []byte) []byte {
	if !s.framework[typeName] {
		return private
	}
	data := map[string]json.RawMessage{}
	if json.Unmarshal(private, &data) != nil {
		return nil
	}
	maps.DeleteFunc(data, func(key string, _ json.RawMessage) bool { return !strings.HasPrefix(key, ".") })
	if len(data) == 0 {
		return nil
	}
	filtered, _ := json.Marshal(data)

	return filtered
}

func (s privateFilter) ReadResource(ctx context.Context, req *tfprotov6.ReadResourceRequest) (*tfprotov6.ReadResourceResponse, error) {
	filtered := *req
	filtered.Private = s.private(req.TypeName, req.Private)
	return s.fullProviderServer.ReadResource(ctx, &filtered)
}

func (s privateFilter) PlanResourceChange(ctx context.Context, req *tfprotov6.PlanResourceChangeRequest) (*tfprotov6.PlanResourceChangeResponse, error) {
	filtered := *req
	filtered.PriorPrivate = s.private(req.TypeName, req.PriorPrivate)
	return s.fullProviderServer.PlanResourceChange(ctx, &filtered)
}

func (s privateFilter) ApplyResourceChange(ctx context.Context, req *tfprotov6.ApplyResourceChangeRequest) (*tfprotov6.ApplyResourceChangeResponse, error) {
	filtered := *req
	filtered.PlannedPrivate = s.private(req.TypeName, req.PlannedPrivate)
	return s.fullProviderServer.ApplyResourceChange(ctx, &filtered)
}

// GetProviderSchema puts back what the Framework does not announce: the limits of a block, and a name that begins with a digit.
func (s *routerServer) GetProviderSchema(ctx context.Context, req *tfprotov6.GetProviderSchemaRequest) (*tfprotov6.GetProviderSchemaResponse, error) {
	resp, err := s.fullProviderServer.GetProviderSchema(fwadapter.WithDigitNames(ctx), req)
	if err != nil {
		return resp, err
	}
	for name, announced := range resp.ResourceSchemas {
		if s.framework[name] {
			fwadapter.RestoreDigitNames(announced.Block)
		}
		if r := s.provider.ResourcesMap[name]; r != nil {
			setBlockLimits(announced.Block, r)
		}
	}
	for name, announced := range resp.DataSourceSchemas {
		if r := s.provider.DataSourcesMap[name]; r != nil {
			setBlockLimits(announced.Block, r)
		}
	}
	return resp, nil
}

func setBlockLimits(announced *tfprotov6.SchemaBlock, r *schema.Resource) {
	for _, nested := range announced.BlockTypes {
		s := r.Schema[nested.TypeName]
		if s == nil { // timeouts
			continue
		}
		if content, ok := s.Block(); ok {
			nested.MinItems, nested.MaxItems = int64(s.MinItems), int64(s.MaxItems)
			setBlockLimits(nested.Block, content)
		}
	}
}

// GenerateResourceConfig follows the rules Terraform applies when a provider does not generate the configuration itself:
// https://github.com/hashicorp/terraform/blob/v1.17.3/internal/genconfig/generate_config.go (ExtractLegacyConfigFromState).
// The mux server always announces this call, so leaving it to Terraform is not possible. The SDK generates the implicit
// "id", which Terraform then rejects, and it can drop the setting in use when two attributes conflict.
func (s *routerServer) GenerateResourceConfig(ctx context.Context, req *tfprotov6.GenerateResourceConfigRequest) (*tfprotov6.GenerateResourceConfigResponse, error) {
	r := s.provider.ResourcesMap[req.TypeName]
	if r == nil || req.State == nil || len(req.State.MsgPack) == 0 {
		return s.fullProviderServer.GenerateResourceConfig(ctx, req)
	}
	states, err := unpackStates(r, req.State)
	if err != nil {
		return nil, err
	}
	if states[0].IsNull() {
		return s.fullProviderServer.GenerateResourceConfig(ctx, req)
	}

	values := generatedAttributes(r.Schema, states[0].AsValueMap())
	if r.Schema["id"] == nil {
		values["id"] = cty.NullVal(cty.String)
	}
	config, err := packState(r, cty.ObjectVal(values))
	if err != nil {
		return nil, err
	}

	return &tfprotov6.GenerateResourceConfigResponse{Config: config}, nil
}

// generatedAttributes takes out what a configuration should not have.
func generatedAttributes(attributes map[string]*schema.Schema, values map[string]cty.Value) map[string]cty.Value {
	for name, s := range attributes {
		value := values[name]
		if value.IsNull() {
			continue
		}
		block, isBlock := s.Elem.(*schema.Resource)
		empty := s.Type == schema.TypeString && s.Optional && value.AsString() == ""
		switch {
		case s.Deprecated != "" || s.ReadOnly() || empty:
			values[name] = cty.NullVal(value.Type())
		case isBlock && value.LengthInt() != 0:
			var elements []cty.Value
			for _, element := range value.AsValueSlice() {
				elements = append(elements, cty.ObjectVal(generatedAttributes(block.Schema, element.AsValueMap())))
			}
			if s.Type == schema.TypeSet {
				values[name] = cty.SetVal(elements)
			} else {
				values[name] = cty.ListVal(elements)
			}
		}
	}
	return values
}
