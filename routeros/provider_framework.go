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
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// frameworkClientFunc is the provider data handed to Framework resources, list resources and actions. It returns the
// client of the SDKv2 provider, so both providers share one connection pool. Call it when an operation runs, not in the
// resource's Configure: that is where an unknown provider value or a missing client becomes an error.
type frameworkClientFunc func() (Client, error)

// frameworkProvider is the Plugin Framework half of the muxed provider. It has no managed resources of its own yet.
type frameworkProvider struct {
	sdkProvider *schema.Provider
}

var (
	_ provider.ProviderWithActions            = (*frameworkProvider)(nil)
	_ provider.ProviderWithFunctions          = (*frameworkProvider)(nil)
	_ provider.ProviderWithEphemeralResources = (*frameworkProvider)(nil)
	_ provider.ProviderWithListResources      = (*frameworkProvider)(nil)
)

func newFrameworkProvider(sdkProvider *schema.Provider) provider.Provider {
	return &frameworkProvider{sdkProvider: sdkProvider}
}

func (p *frameworkProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "routeros"
}

// Schema converts the SDKv2 provider schema, because the mux rejects the provider unless both schemas are identical.
func (p *frameworkProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	attributes := make(map[string]fwschema.Attribute, len(p.sdkProvider.Schema))

	for name, s := range p.sdkProvider.Schema {
		// The SDK exports a Required attribute as Optional while its DefaultFunc returns a value (or an error), that
		// is, when ROS_HOSTURL or ROS_USERNAME is set. See coreConfigSchemaAttribute in helper/schema/core_schema.go.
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
			// Not Int64Attribute: for a fraction it adds a "report this to the provider developer" error to the SDK's own.
			attributes[name] = fwschema.NumberAttribute{
				Required: required, Optional: !required, Sensitive: s.Sensitive, Description: s.Description,
			}
		default:
			resp.Diagnostics.AddError("Unsupported provider attribute type",
				fmt.Sprintf("Attribute %q has type %s, which the Framework provider does not convert.", name, s.Type))
		}
	}

	resp.Schema = fwschema.Schema{Attributes: attributes}
}

// Configure never connects to the router and never fails on an unknown value: both are left to frameworkClientFunc. In the
// muxed provider NewClient has already refused an unknown value.
func (p *frameworkProvider) Configure(_ context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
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

	getClient := frameworkClientFunc(func() (Client, error) {
		if len(unknown) > 0 {
			return nil, fmt.Errorf("the provider configuration is not known yet: %s", strings.Join(unknown, ", "))
		}

		client, ok := p.sdkProvider.Meta().(Client)
		if !ok {
			return nil, errors.New("the provider is not configured")
		}
		if _, ok := client.(*unconfiguredClient); ok {
			return nil, errNoHostURL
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
	return nil
}

func (p *frameworkProvider) Resources(context.Context) []func() resource.Resource {
	return nil
}

func (p *frameworkProvider) ListResources(context.Context) []func() list.ListResource {
	constructors := make([]func() list.ListResource, 0, len(listedResources))
	for _, listed := range listedResources {
		constructors = append(constructors, func() list.ListResource {
			return &routerListResource{listedResource: listed, resource: p.sdkProvider.ResourcesMap[listed.typeName]}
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
