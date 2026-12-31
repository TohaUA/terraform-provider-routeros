package routeros

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/list"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	fwschema "github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/fwadapter"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// frameworkClientFunc is the provider data handed to Framework resources, list resources and actions. It returns the
// client of the configured provider. Call it when an operation runs, not in the
// resource's Configure: that is where an unknown provider value or a missing client becomes an error.
type frameworkClientFunc func() (Client, error)

// frameworkProvider serves a declaration with the Plugin Framework.
type frameworkProvider struct{ provider *schema.Provider }

var (
	_ provider.ProviderWithActions            = (*frameworkProvider)(nil)
	_ provider.ProviderWithFunctions          = (*frameworkProvider)(nil)
	_ provider.ProviderWithEphemeralResources = (*frameworkProvider)(nil)
	_ provider.ProviderWithListResources      = (*frameworkProvider)(nil)
	_ provider.ProviderWithMetaSchema         = (*frameworkProvider)(nil)
	_ provider.ProviderWithValidateConfig     = (*frameworkProvider)(nil)
)

func newFrameworkProvider(p *schema.Provider) provider.Provider {
	return &frameworkProvider{p}
}

func (p *frameworkProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "routeros"
}

// MetaSchema has nothing in it, but without it Terraform refuses a provider_meta block, which the releases accept if it is empty.
func (p *frameworkProvider) MetaSchema(context.Context, provider.MetaSchemaRequest, *provider.MetaSchemaResponse) {
}

// Schema converts the declared provider block.
func (p *frameworkProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	attributes := make(map[string]fwschema.Attribute, len(p.provider.Schema))

	for name, s := range p.provider.Schema {
		// Terraform would ask for a Required attribute although an environment variable has its value.
		required := s.Required
		if required {
			value, err := s.DefaultValue()
			required = err == nil && value == nil
		}

		switch s.Type {
		case schema.TypeString:
			attributes[name] = fwschema.StringAttribute{
				Required: required, Optional: !required, Sensitive: s.Sensitive, Description: s.Description,
			}
		case schema.TypeBool:
			attributes[name] = fwschema.BoolAttribute{
				Required: required, Optional: !required, Sensitive: s.Sensitive, Description: s.Description,
			}
		case schema.TypeInt:
			// Not Int64Attribute: for a fraction it asks the user to "report this to the provider developer".
			attributes[name] = fwschema.NumberAttribute{
				Required: required, Optional: !required, Sensitive: s.Sensitive, Description: s.Description,
			}
		default:
			resp.Diagnostics.AddError("Unsupported provider attribute type",
				fmt.Sprintf("Attribute %q has type %s, which the provider does not convert.", name, s.Type))
		}
	}

	resp.Schema = fwschema.Schema{Attributes: attributes}
}

func (p *frameworkProvider) ValidateConfig(ctx context.Context, req provider.ValidateConfigRequest, resp *provider.ValidateConfigResponse) {
	fwadapter.ValidateProvider(ctx, p.provider, req.Config, &resp.Diagnostics)
}

// Configure never fails on an unknown value: that is left to frameworkClientFunc.
func (p *frameworkProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var settings map[string]tftypes.Value
	if err := req.Config.Raw.As(&settings); err != nil {
		resp.Diagnostics.AddError("Failed to read the provider configuration", err.Error())
		return
	}
	var unknown []string
	for _, name := range connectionSettings {
		if !settings[name].IsKnown() {
			unknown = append(unknown, name)
		}
	}

	fwadapter.ConfigureProvider(ctx, p.provider, req.Config, &resp.Diagnostics)

	getClient := frameworkClientFunc(func() (Client, error) {
		if len(unknown) > 0 {
			return nil, fmt.Errorf("the provider configuration is not known yet: %s", strings.Join(unknown, ", "))
		}

		client, ok := p.provider.Meta().(Client)
		if !ok {
			return nil, errors.New("the provider is not configured")
		}
		if refusing, ok := client.(*unconfiguredClient); ok {
			return nil, refusing.err()
		}

		return client, nil
	})

	resp.ResourceData = getClient
	resp.DataSourceData = getClient
	resp.ActionData = getClient
	resp.ListResourceData = getClient
}

func (p *frameworkProvider) Actions(context.Context) []func() action.Action {
	return []func() action.Action{
		newExportAction,
		newInterfaceWifiRadioProvisionAction,
		newInterfaceWifiRegistrationTableRemoveAction,
		newSystemBackupSaveAction,
		newSystemCertificateSignAction,
		newSystemPackageUpdateInstallAction,
		newSystemRebootAction,
	}
}

func (p *frameworkProvider) DataSources(context.Context) []func() datasource.DataSource {
	constructors := make([]func() datasource.DataSource, 0, len(p.provider.DataSourcesMap))
	for name, declared := range p.provider.DataSourcesMap {
		constructors = append(constructors, func() datasource.DataSource {
			return fwadapter.NewDataSource(name, declared, p.provider.Meta)
		})
	}
	return constructors
}

func (p *frameworkProvider) Resources(context.Context) []func() resource.Resource {
	constructors := make([]func() resource.Resource, 0, len(p.provider.ResourcesMap))
	for name, declared := range p.provider.ResourcesMap {
		constructors = append(constructors, func() resource.Resource {
			return fwadapter.NewResource(name, declared, p.provider.Meta)
		})
	}
	return constructors
}

func (p *frameworkProvider) ListResources(context.Context) []func() list.ListResource {
	constructors := make([]func() list.ListResource, 0, len(listedResources))
	for _, listed := range listedResources {
		constructors = append(constructors, func() list.ListResource {
			return &routerListResource{listedResource: listed, resource: p.provider.ResourcesMap[listed.typeName]}
		})
	}

	return constructors
}

func (p *frameworkProvider) Functions(context.Context) []func() function.Function {
	return []func() function.Function{
		newFormatDurationFunction,
		newNormalizeMACFunction,
		newParseDurationFunction,
	}
}

func (p *frameworkProvider) EphemeralResources(context.Context) []func() ephemeral.EphemeralResource {
	return []func() ephemeral.EphemeralResource{
		newEphemeralWireguardKeys,
	}
}
