package fwadapter

import (
	"context"
	"fmt"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/go-cty/cty/msgpack"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	fwdiag "github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/identityschema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// IdentitySchema is the identity schema of the framework.
type IdentitySchema = identityschema.Schema

// managed is the framework resource for any declaration. All decisions are made in internal/schema.
type managed struct {
	name string
	r    *schema.Resource
	meta func() any
}

// identified is a managed resource with an identity. The framework asks for the method.
type identified struct{ *managed }

var (
	_ resource.ResourceWithModifyPlan     = (*managed)(nil)
	_ resource.ResourceWithValidateConfig = (*managed)(nil)
	_ resource.ResourceWithImportState    = (*managed)(nil)
	_ resource.ResourceWithUpgradeState   = (*managed)(nil)
	_ resource.ResourceWithIdentity       = identified{}
)

// NewResource returns the framework resource for r. meta returns the client when an operation needs it.
func NewResource(name string, r *schema.Resource, meta func() any) resource.Resource {
	m := &managed{name: name, r: r, meta: meta}
	if r.Identity != nil {
		return identified{m}
	}
	return m
}

func identitySchema(r *schema.Resource) *IdentitySchema {
	if r.Identity == nil {
		return nil
	}
	attributes := map[string]identityschema.Attribute{}
	for name, s := range r.Identity.SchemaFunc() {
		attributes[name] = identityschema.StringAttribute{RequiredForImport: true, Description: s.Description}
	}
	return &IdentitySchema{Attributes: attributes, Version: r.Identity.Version}
}

func (i identified) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = *identitySchema(i.r)
}

func (m *managed) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = m.name
}

func (m *managed) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = resourceSchema(m.r)
	hideDigitNames(ctx, resp.Schema.Attributes, &resp.Diagnostics)
	refuseDigitNamesInBlocks(ctx, m.r.Schema, path.Empty(), &resp.Diagnostics)
}

func (m *managed) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	config, ok := own(m.r, req.Config.Raw, &resp.Diagnostics)
	if ok {
		addDiagnostics(&resp.Diagnostics, m.r.Validate(ctx, config))
	}
}

type (
	unchangedKey struct{}
	removedKey   struct{}
)

// WithUnchanged returns a context for a plan, which sets unchanged if the plan means the same as the prior state. The
// protocol has an answer for it, but the Framework cannot give it.
func WithUnchanged(ctx context.Context, unchanged *bool) context.Context {
	return context.WithValue(ctx, unchangedKey{}, unchanged)
}

// WithRemoved returns a context for an apply with schema.Values.Removed.
func WithRemoved(ctx context.Context, keys []string) context.Context {
	return context.WithValue(ctx, removedKey{}, keys)
}

func (m *managed) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return // a destroy
	}
	prior, ok := own(m.r, req.State.Raw, &resp.Diagnostics)
	config, okConfig := own(m.r, req.Config.Raw, &resp.Diagnostics)
	if !ok || !okConfig {
		return
	}
	plan, err := m.r.Plan(ctx, prior, config, m.meta())
	if err != nil {
		resp.Diagnostics.AddError(err.Error(), "")
		return
	}
	if unchanged, ok := ctx.Value(unchangedKey{}).(*bool); ok {
		*unchanged = plan.Unchanged
	}
	resp.Plan.Raw = theirs(plan.Planned, req.Plan.Raw.Type(), &resp.Diagnostics)
	for _, p := range plan.RequiresReplace {
		resp.RequiresReplace.Append(frameworkPath(p))
	}
}

func (m *managed) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	m.apply(ctx, tfsdk.State{}, req.Plan, req.Config, req.Identity, &resp.State, resp.Identity, &resp.Diagnostics)
}

func (m *managed) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	m.apply(ctx, req.State, req.Plan, req.Config, req.Identity, &resp.State, resp.Identity, &resp.Diagnostics)
}

func (m *managed) apply(ctx context.Context, prior tfsdk.State, plan tfsdk.Plan, config tfsdk.Config, identity *tfsdk.ResourceIdentity,
	state *tfsdk.State, newIdentity *tfsdk.ResourceIdentity, diags *fwdiag.Diagnostics) {
	values := schema.Values{Identity: identityValues(identity)}
	values.Removed, _ = ctx.Value(removedKey{}).([]string)
	var ok bool
	if prior.Schema != nil {
		if values.State, ok = own(m.r, prior.Raw, diags); !ok {
			return
		}
	}
	if values.Plan, ok = own(m.r, plan.Raw, diags); !ok {
		return
	}
	if values.Config, ok = own(m.r, config.Raw, diags); !ok {
		return
	}
	m.finish(m.r.Apply(ctx, values, m.meta()), plan.Raw.Type(), state, newIdentity, diags)
}

// finish stores a result. The state is stored after an error too: the object can exist.
func (m *managed) finish(result schema.Result, t tftypes.Type, state *tfsdk.State, identity *tfsdk.ResourceIdentity, diags *fwdiag.Diagnostics) {
	addDiagnostics(diags, result.Diagnostics)
	state.Raw = theirs(result.State, t, diags)
	if identity != nil && !result.State.IsNull() {
		setIdentity(identity, result.Identity)
	}
}

func (m *managed) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	prior, ok := own(m.r, req.State.Raw, &resp.Diagnostics)
	if !ok {
		return
	}
	result := m.r.Read(ctx, schema.Values{State: prior, Identity: identityValues(req.Identity)}, m.meta())
	if id := prior.GetAttr("id"); result.State.IsNull() && !id.IsNull() && resp.Identity != nil && resp.Identity.Raw.IsNull() {
		// The Framework takes a null identity for an error, also if the object is gone. Terraform ignores it then.
		values := map[string]string{}
		for name := range m.r.Identity.SchemaFunc() {
			values[name] = id.AsString()
		}
		setIdentity(resp.Identity, values)
	}
	m.finish(result, req.State.Raw.Type(), &resp.State, resp.Identity, &resp.Diagnostics)
}

func (m *managed) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	prior, ok := own(m.r, req.State.Raw, &resp.Diagnostics)
	if !ok {
		return
	}
	result := m.r.Destroy(ctx, schema.Values{State: prior, Identity: identityValues(req.Identity)}, m.meta())
	addDiagnostics(&resp.Diagnostics, result.Diagnostics)
	if !result.State.IsNull() {
		resp.State.Raw = theirs(result.State, req.State.Raw.Type(), &resp.Diagnostics)
	}
}

func (m *managed) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	m.finish(m.r.Import(ctx, req.ID, identityValues(req.Identity), m.meta()), resp.State.Raw.Type(), &resp.State, resp.Identity, &resp.Diagnostics)
}

// UpgradeState reads the state of every older version with the current schema. No version of a resource has changed a type
// so far; terraform-plugin-sdk did the same for a version without an upgrader.
func (m *managed) UpgradeState(ctx context.Context) map[int64]resource.StateUpgrader {
	upgraders := map[int64]resource.StateUpgrader{}
	for version := range int64(m.r.SchemaVersion) {
		upgraders[version] = resource.StateUpgrader{StateUpgrader: func(ctx context.Context, req resource.UpgradeStateRequest, resp *resource.UpgradeStateResponse) {
			t := resp.State.Schema.Type().TerraformType(ctx)
			value, err := req.RawState.UnmarshalWithOpts(t, tfprotov6.UnmarshalOpts{
				ValueFromJSONOpts: tftypes.ValueFromJSONOpts{IgnoreUndefinedAttributes: true},
			})
			if err != nil {
				resp.Diagnostics.AddError("Failed to read the state of an older provider version", err.Error())
				return
			}
			resp.State.Raw = value
		}}
	}
	return upgraders
}

// dataSource is the framework data source for any declaration.
type dataSource struct {
	name string
	r    *schema.Resource
	meta func() any
}

var _ datasource.DataSourceWithValidateConfig = (*dataSource)(nil)

// NewDataSource returns the framework data source for r.
func NewDataSource(name string, r *schema.Resource, meta func() any) datasource.DataSource {
	return &dataSource{name: name, r: r, meta: meta}
}

func (d *dataSource) Metadata(_ context.Context, _ datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = d.name
}

func (d *dataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = dataSourceSchema(d.r)
	refuseDigitNamesInBlocks(ctx, d.r.Schema, path.Empty(), &resp.Diagnostics)
}

func (d *dataSource) ValidateConfig(ctx context.Context, req datasource.ValidateConfigRequest, resp *datasource.ValidateConfigResponse) {
	if config, ok := own(d.r, req.Config.Raw, &resp.Diagnostics); ok {
		addDiagnostics(&resp.Diagnostics, d.r.Validate(ctx, config))
	}
}

func (d *dataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	config, ok := own(d.r, req.Config.Raw, &resp.Diagnostics)
	if !ok {
		return
	}
	result := d.r.ReadData(ctx, config, d.meta())
	addDiagnostics(&resp.Diagnostics, result.Diagnostics)
	if !result.Diagnostics.HasError() {
		resp.State.Raw = theirs(result.State, req.Config.Raw.Type(), &resp.Diagnostics)
	}
}

// ValidateProvider checks the provider block.
func ValidateProvider(ctx context.Context, p *schema.Provider, block tfsdk.Config, diags *fwdiag.Diagnostics) {
	if config, ok := converted(block.Raw, p.Type(), diags); ok {
		addDiagnostics(diags, p.Validate(ctx, config))
	}
}

// ConfigureProvider makes the client of p.
func ConfigureProvider(ctx context.Context, p *schema.Provider, block tfsdk.Config, diags *fwdiag.Diagnostics) {
	if config, ok := converted(block.Raw, p.Type(), diags); ok {
		addDiagnostics(diags, p.Configure(ctx, config))
	}
}

// own converts a value of the framework to one of internal/schema. Both are the same bytes in the protocol.
func own(r *schema.Resource, value tftypes.Value, diags *fwdiag.Diagnostics) (cty.Value, bool) {
	return converted(value, r.ImpliedType(), diags)
}

func converted(value tftypes.Value, t cty.Type, diags *fwdiag.Diagnostics) (cty.Value, bool) {
	packed, err := tfprotov6.NewDynamicValue(value.Type(), value)
	if err == nil {
		var result cty.Value
		if result, err = msgpack.Unmarshal(packed.MsgPack, t); err == nil {
			return result, true
		}
	}
	diags.AddError("Failed to convert a value", err.Error())
	return cty.NilVal, false
}

func theirs(value cty.Value, t tftypes.Type, diags *fwdiag.Diagnostics) tftypes.Value {
	packed, err := msgpack.Marshal(value, value.Type())
	if err == nil {
		var result tftypes.Value
		if result, err = (tfprotov6.DynamicValue{MsgPack: packed}).Unmarshal(t); err == nil {
			return result
		}
	}
	diags.AddError("Failed to convert a value", err.Error())
	return tftypes.NewValue(t, nil)
}

// StateValue converts a state for a result that is not one of a managed resource.
func StateValue(value cty.Value, t tftypes.Type) (tftypes.Value, error) {
	var diags fwdiag.Diagnostics
	result := theirs(value, t, &diags)
	if diags.HasError() {
		return result, fmt.Errorf("%s", diags[0].Detail())
	}
	return result, nil
}

func identityValues(identity *tfsdk.ResourceIdentity) map[string]string {
	result := map[string]string{}
	if identity == nil || identity.Raw.IsNull() {
		return result
	}
	var values map[string]tftypes.Value
	if identity.Raw.As(&values) != nil {
		return result
	}
	for name, value := range values {
		var text string
		if value.IsKnown() && !value.IsNull() && value.As(&text) == nil {
			result[name] = text
		}
	}
	return result
}

// setIdentity leaves the identity null if it has no value.
func setIdentity(identity *tfsdk.ResourceIdentity, values map[string]string) {
	attributes, types, empty := map[string]tftypes.Value{}, map[string]tftypes.Type{}, true
	for name, value := range values {
		types[name] = tftypes.String
		attributes[name] = tftypes.NewValue(tftypes.String, nil)
		if value != "" {
			attributes[name] = tftypes.NewValue(tftypes.String, value)
			empty = false
		}
	}
	if !empty {
		identity.Raw = tftypes.NewValue(tftypes.Object{AttributeTypes: types}, attributes)
	}
}

// IdentityValue returns an identity as a value of the protocol.
func IdentityValue(values map[string]string) tftypes.Value {
	identity := &tfsdk.ResourceIdentity{}
	setIdentity(identity, values)
	return identity.Raw
}

func addDiagnostics(diags *fwdiag.Diagnostics, own diag.Diagnostics) {
	for _, d := range own {
		at := frameworkPath(d.AttributePath)
		switch {
		case d.Severity == diag.Warning && len(d.AttributePath) != 0:
			diags.AddAttributeWarning(at, d.Summary, d.Detail)
		case d.Severity == diag.Warning:
			diags.AddWarning(d.Summary, d.Detail)
		case len(d.AttributePath) != 0:
			diags.AddAttributeError(at, d.Summary, d.Detail)
		default:
			diags.AddError(d.Summary, d.Detail)
		}
	}
}

func frameworkPath(p cty.Path) path.Path {
	result := path.Empty()
	for _, step := range p {
		switch step := step.(type) {
		case cty.GetAttrStep:
			result = result.AtName(step.Name)
		case cty.IndexStep:
			switch step.Key.Type() {
			case cty.Number:
				index, _ := step.Key.AsBigFloat().Int64()
				result = result.AtListIndex(int(index))
			case cty.String:
				result = result.AtMapKey(step.Key.AsString())
			default:
				return result
			}
		}
	}
	return result
}
