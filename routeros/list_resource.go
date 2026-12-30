package routeros

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/list"
	listschema "github.com/hashicorp/terraform-plugin-framework/list/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-mux/tf5to6server"

	routerdiag "github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/fwadapter"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/sdkadapter"
)

// routerListResource lists the objects of any resource in listedResources for `terraform query`.
type routerListResource struct {
	listedResource
	resource  *schema.Resource
	framework bool // the Framework serves the resource too
	getClient frameworkClientFunc
}

var (
	_ list.ListResourceWithConfigure = (*routerListResource)(nil)
	// Not the raw V5 schemas: a provider that serves protocol 6 never asks for them.
	_ list.ListResourceWithRawV6Schemas = (*routerListResource)(nil)
)

// unlistedFlags mark the objects that RouterOS makes itself, not the user.
var unlistedFlags = []string{KeyDynamic, "builtin"}

func (l *routerListResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = l.typeName
}

func (l *routerListResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	// Terraform validates a configuration before it configures the provider.
	if req.ProviderData == nil {
		return
	}

	getClient, ok := req.ProviderData.(frameworkClientFunc)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("Got %T.", req.ProviderData))
		return
	}
	l.getClient = getClient
}

// RawV6Schemas returns the schemas the mux serves for a resource of SDKv2. They come from a provider with this resource
// only, converted in the same way. Without them, the Framework itself reports an error. It knows the schemas of its own
// resources.
func (l *routerListResource) RawV6Schemas(ctx context.Context, _ list.RawV6SchemaRequest, resp *list.RawV6SchemaResponse) {
	if l.framework {
		return
	}
	provider := &schema.Provider{ResourcesMap: map[string]*schema.Resource{l.typeName: l.resource}}
	server, err := tf5to6server.UpgradeServer(ctx, sdkadapter.Provider(provider, provider.Meta).GRPCProvider)
	if err != nil {
		return
	}
	schemas, err := server.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		return
	}
	identities, err := server.GetResourceIdentitySchemas(ctx, &tfprotov6.GetResourceIdentitySchemasRequest{})
	if err != nil {
		return
	}

	resp.ProtoV6Schema = schemas.ResourceSchemas[l.typeName]
	resp.ProtoV6IdentitySchema = identities.IdentitySchemas[l.typeName]
}

func (l *routerListResource) ListResourceConfigSchema(_ context.Context, _ list.ListResourceSchemaRequest, resp *list.ListResourceSchemaResponse) {
	menu := resourceMenu(l.resource)
	if l.singleton {
		resp.Schema.MarkdownDescription = "Finds the settings in the RouterOS menu `" + menu + "`, which are always one result."
		return
	}

	resp.Schema = listschema.Schema{
		MarkdownDescription: "Lists the objects in the RouterOS menu `" + menu + "`. Objects that RouterOS marks as `dynamic` " +
			"or `builtin` are left out unless the filter has that attribute.",
		Attributes: map[string]listschema.Attribute{
			KeyFilter: listschema.MapAttribute{
				ElementType: types.StringType,
				Optional:    true,
				MarkdownDescription: "Names of resource attributes with the value RouterOS must report for each, for example " +
					"`{ disabled = \"false\" }`. Only objects that match all of them are listed.",
				Validators: []validator.Map{filterValidator{l.resource}},
			},
		},
	}
}

func (l *routerListResource) List(ctx context.Context, req list.ListRequest, stream *list.ListResultsStream) {
	fail := func(summary, detail string) {
		stream.Results = list.ListResultsStreamDiagnostics(diag.Diagnostics{diag.NewErrorDiagnostic(summary, detail)})
	}

	if l.getClient == nil {
		fail("Provider not configured", "The list resource needs a configured provider.")
		return
	}
	client, err := l.getClient()
	if err != nil {
		fail("Provider not configured", err.Error())
		return
	}

	if l.singleton {
		stream.Results = func(push func(list.ListResult) bool) {
			d := l.resource.NewData(schema.Values{})
			diags := l.resource.ReadContext(ctx, d, client)
			push(l.result(ctx, req, d, diags, func(name string) string {
				value, _ := d.Get(KebabToSnake(name)).(string)
				return value
			}))
		}
		return
	}

	var filter types.Map
	if diags := req.Config.GetAttribute(ctx, path.Root(KeyFilter), &filter); diags.HasError() {
		stream.Results = list.ListResultsStreamDiagnostics(diags)
		return
	}

	// The configuration was validated before the values of variables were known.
	var checked validator.MapResponse
	filterValidator{l.resource}.ValidateMap(ctx, validator.MapRequest{Path: path.Root(KeyFilter), ConfigValue: filter}, &checked)
	if checked.Diagnostics.HasError() {
		stream.Results = list.ListResultsStreamDiagnostics(checked.Diagnostics)
		return
	}

	menu := resourceMenu(l.resource)
	renamed := driftAttributeSlice.GetDriftMap(menu, false)
	renamed["id"] = Id.String()
	conditions := map[string]any{}
	for name, value := range filter.Elements() {
		if value, ok := value.(types.String); ok {
			conditions[cmp.Or(renamed[name], name)] = value.ValueString()
		}
	}

	items, err := ReadItemsFiltered(buildReadFilter(conditions), menu, client)
	if err != nil {
		fail("Failed to read "+menu, err.Error())
		return
	}

	stream.Results = func(push func(list.ListResult) bool) {
		var sent int64
		for _, item := range *items {
			if ctx.Err() != nil || (req.Limit > 0 && sent == req.Limit) {
				return
			}
			if isUnlisted(item, conditions) {
				continue
			}

			d := l.resource.NewData(schema.Values{})
			d.SetId(item.GetID(Id))
			var diags routerdiag.Diagnostics
			if req.IncludeResource {
				diags = MikrotikResourceDataToTerraform(item, l.resource.Schema, d)
			}
			if err := l.setIdentity(d, menu); err != nil {
				diags = append(diags, routerdiag.FromErr(err)...)
			}
			if !push(l.result(ctx, req, d, diags, func(name string) string { return item[name] })) {
				return
			}
			sent++
		}
	}
}

// isUnlisted tells whether an object has one of the flags, and the filter none of those the object has.
func isUnlisted(item MikrotikItem, conditions map[string]any) bool {
	unlisted := false
	for _, flag := range unlistedFlags {
		if !BoolFromMikrotikJSON(item[flag]) {
			continue
		}
		if _, asked := conditions[flag]; asked {
			return false
		}
		unlisted = true
	}

	return unlisted
}

// result converts one object. property returns the value of a RouterOS property for the display name.
func (l *routerListResource) result(ctx context.Context, req list.ListRequest, d *schema.ResourceData, diags routerdiag.Diagnostics, property func(name string) string) list.ListResult {
	result := req.NewListResult(ctx)

	var names []string
	for _, name := range l.display {
		if value := property(name); value != "" {
			names = append(names, value)
		}
	}
	result.DisplayName = cmp.Or(strings.Join(names, " "), l.identityValue(d, resourceMenu(l.resource)))

	for _, item := range diags {
		detail := strings.TrimSpace(item.Detail + "\n\nFound in: " + l.typeName + " " + result.DisplayName)
		if item.Severity == routerdiag.Error {
			result.Diagnostics.AddError(item.Summary, detail)
		} else {
			result.Diagnostics.AddWarning(item.Summary, detail)
		}
	}
	if result.Diagnostics.HasError() {
		return result
	}

	object := l.resource.State(d)
	result.Identity.Raw = fwadapter.IdentityValue(object.Identity)
	if !req.IncludeResource {
		return result
	}

	state, err := fwadapter.StateValue(object.State, req.ResourceSchema.Type().TerraformType(ctx))
	if err != nil {
		result.Diagnostics.AddError("Failed to convert "+result.DisplayName, err.Error())
		return result
	}
	// `terraform query -json` prints the values as they are, also the sensitive ones.
	result.Resource.Raw, err = tftypes.Transform(state, func(path *tftypes.AttributePath, value tftypes.Value) (tftypes.Value, error) {
		// The path of a block or of a list element is an error here. Only an attribute can be a secret.
		attribute, err := req.ResourceSchema.AttributeAtTerraformPath(ctx, path)
		if err == nil && (attribute.IsSensitive() || attribute.IsWriteOnly()) {
			return tftypes.NewValue(value.Type(), nil), nil
		}

		return value, nil
	})
	if err != nil {
		result.Diagnostics.AddError("Failed to convert "+result.DisplayName, err.Error())
	}

	return result
}

// filterValidator refuses what would silently list too much or nothing: a condition without a value, and a name that the
// resource does not have.
type filterValidator struct{ resource *schema.Resource }

func (filterValidator) Description(context.Context) string {
	return "every name must be an attribute of the resource, and every value must be set"
}

func (v filterValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v filterValidator) ValidateMap(_ context.Context, req validator.MapRequest, resp *validator.MapResponse) {
	for name, value := range req.ConfigValue.Elements() {
		_, known := v.resource.Schema[name]
		known = known && !strings.HasPrefix(name, "___") // the metadata, such as MetaResourcePath
		if !known && name != "id" && !slices.Contains(unlistedFlags, name) {
			resp.Diagnostics.AddAttributeError(req.Path.AtMapKey(name), "Invalid attribute name",
				fmt.Sprintf("The resource has no attribute %q.", name))
		} else if value.IsNull() {
			resp.Diagnostics.AddAttributeError(req.Path.AtMapKey(name), "Missing filter value",
				fmt.Sprintf("The value of %q is null. Leave the attribute out to list objects with any value.", name))
		}
	}
}
