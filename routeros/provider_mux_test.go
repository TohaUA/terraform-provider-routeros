package routeros

import (
	"context"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-mux/tf5to6server"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// Every attribute whose unknown value must keep the Framework side from handing out a client.
var testConnectionAttributes = []string{"hosturl", "username", "password", "ca_certificate", "tls_fingerprint"}

func testClearProviderEnv(t *testing.T) {
	t.Helper()

	for _, env := range []string{
		"ROS_HOSTURL",
		"ROS_USERNAME",
		"ROS_PASSWORD",
		"ROS_CA_CERTIFICATE",
		"ROS_INSECURE",
		"ROS_TLS_FINGERPRINT",
		"ROS_SUPPRESS_SYSO_DEL_WARN",
	} {
		t.Setenv(env, "")
	}
}

func testMuxServer(t *testing.T, sdkProvider *schema.Provider) tfprotov6.ProviderServer {
	t.Helper()

	server, err := NewMuxServer(context.Background(), sdkProvider)
	if err != nil {
		t.Fatalf("NewMuxServer() failed: %v", err)
	}

	return server
}

func testProviderSchema(t *testing.T, server tfprotov6.ProviderServer) *tfprotov6.GetProviderSchemaResponse {
	t.Helper()

	resp, err := server.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatalf("GetProviderSchema() failed: %v", err)
	}
	for _, d := range resp.Diagnostics {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			t.Fatalf("GetProviderSchema() returned an error: %s: %s", d.Summary, d.Detail)
		}
	}

	return resp
}

// testProviderConfigValue is a provider configuration with every attribute null except the given ones.
func testProviderConfigValue(t *testing.T, s *tfprotov6.Schema, values map[string]any) tftypes.Value {
	t.Helper()

	objectType, ok := s.ValueType().(tftypes.Object)
	if !ok {
		t.Fatalf("the provider schema is not an object: %T", s.ValueType())
	}

	attrs := map[string]tftypes.Value{}
	for name, attrType := range objectType.AttributeTypes {
		attrs[name] = tftypes.NewValue(attrType, values[name])
	}

	return tftypes.NewValue(objectType, attrs)
}

func testConfigureServer(t *testing.T, server tfprotov6.ProviderServer, values map[string]any) []*tfprotov6.Diagnostic {
	t.Helper()

	value := testProviderConfigValue(t, testProviderSchema(t, server).Provider, values)
	config, err := tfprotov6.NewDynamicValue(value.Type(), value)
	if err != nil {
		t.Fatalf("failed to encode the provider configuration: %v", err)
	}

	resp, err := server.ConfigureProvider(context.Background(), &tfprotov6.ConfigureProviderRequest{Config: &config})
	if err != nil {
		t.Fatalf("ConfigureProvider() failed: %v", err)
	}

	return resp.Diagnostics
}

func testHasErrorDiagnostic(diags []*tfprotov6.Diagnostic) bool {
	return slices.ContainsFunc(diags, func(d *tfprotov6.Diagnostic) bool {
		return d.Severity == tfprotov6.DiagnosticSeverityError
	})
}

// testRESTRouter answers the version query NewClient makes and counts the requests it gets.
func testRESTRouter(t *testing.T) (string, *atomic.Int32) {
	t.Helper()
	isolateClientGlobals(t)

	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/rest/system/resource" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"version":"7.25.3 (stable)"}`))
	}))
	t.Cleanup(server.Close)

	return server.URL, &requests
}

// The SDK exports a Required attribute as Optional while its DefaultFunc returns a value, so the schema the Framework
// provider has to match depends on the environment.
func TestMuxServerProviderSchema(t *testing.T) {
	for _, tc := range []struct {
		name              string
		hosturl, username string
	}{
		{name: "variables unset"},
		{name: "ROS_HOSTURL set", hosturl: "router.local"},
		{name: "ROS_USERNAME set", username: "admin"},
		{name: "both set", hosturl: "router.local", username: "admin"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testClearProviderEnv(t)
			t.Setenv("ROS_HOSTURL", tc.hosturl)
			t.Setenv("ROS_USERNAME", tc.username)

			resp := testProviderSchema(t, testMuxServer(t, NewProvider()))

			required := map[string]bool{"hosturl": tc.hosturl == "", "username": tc.username == ""}
			var names []string
			for _, attr := range resp.Provider.Block.Attributes {
				names = append(names, attr.Name)
				if attr.Required != required[attr.Name] || attr.Optional == attr.Required {
					t.Errorf("%s: required = %v, optional = %v, want required = %v",
						attr.Name, attr.Required, attr.Optional, required[attr.Name])
				}
				if attr.Sensitive != (attr.Name == "password") {
					t.Errorf("%s: sensitive = %v", attr.Name, attr.Sensitive)
				}
			}

			slices.Sort(names)
			if want := slices.Sorted(maps.Keys(Provider().Schema)); !slices.Equal(names, want) {
				t.Errorf("provider attributes = %v, want %v", names, want)
			}
		})
	}
}

func TestMuxServerServesSDKResources(t *testing.T) {
	testClearProviderEnv(t)

	sdkProvider := NewProvider()
	resp := testProviderSchema(t, testMuxServer(t, sdkProvider))

	if got, want := slices.Sorted(maps.Keys(resp.ResourceSchemas)), slices.Sorted(maps.Keys(sdkProvider.ResourcesMap)); !slices.Equal(got, want) {
		t.Errorf("resources differ from the SDKv2 provider: got %d, want %d", len(got), len(want))
	}
	if got, want := slices.Sorted(maps.Keys(resp.DataSourceSchemas)), slices.Sorted(maps.Keys(sdkProvider.DataSourcesMap)); !slices.Equal(got, want) {
		t.Errorf("data sources differ from the SDKv2 provider: got %d, want %d", len(got), len(want))
	}
}

func TestMuxServerServesFrameworkTypes(t *testing.T) {
	testClearProviderEnv(t)

	resp := testProviderSchema(t, testMuxServer(t, NewProvider()))

	if got, want := slices.Sorted(maps.Keys(resp.Functions)), []string{"format_duration", "normalize_mac", "parse_duration"}; !slices.Equal(got, want) {
		t.Errorf("functions = %v, want %v", got, want)
	}
	if got, want := slices.Sorted(maps.Keys(resp.EphemeralResourceSchemas)), []string{"routeros_wireguard_keys"}; !slices.Equal(got, want) {
		t.Errorf("ephemeral resources = %v, want %v", got, want)
	}
	if got, want := slices.Sorted(maps.Keys(resp.ActionSchemas)), []string{
		"routeros_export",
		"routeros_system_backup_save",
		"routeros_system_certificate_sign",
		"routeros_system_package_update_install",
		"routeros_system_reboot",
	}; !slices.Equal(got, want) {
		t.Errorf("actions = %v, want %v", got, want)
	}
	if len(resp.ListResourceSchemas) != 0 {
		t.Errorf("got %d list resources, want none", len(resp.ListResourceSchemas))
	}
}

// An attribute only this SDKv2 instance has makes the mux report a schema difference if the Framework provider wraps
// another instance, one that is never configured and has no client to share.
func TestMuxServerSharesSDKProvider(t *testing.T) {
	testClearProviderEnv(t)

	sdkProvider := NewProvider()
	sdkProvider.Schema["test_marker"] = &schema.Schema{Type: schema.TypeString, Optional: true}

	testProviderSchema(t, testMuxServer(t, sdkProvider))
}

// The SDKv2 provider already rejects a fractional number. The Framework side must not add an error of its own.
func TestMuxServerValidateFractionalNumberMatchesSDK(t *testing.T) {
	testClearProviderEnv(t)

	validate := func(server tfprotov6.ProviderServer) []*tfprotov6.Diagnostic {
		value := testProviderConfigValue(t, testProviderSchema(t, server).Provider,
			map[string]any{"hosturl": "https://router.local", "username": "admin", "rest_timeout": 10.5})
		config, err := tfprotov6.NewDynamicValue(value.Type(), value)
		if err != nil {
			t.Fatalf("failed to encode the provider configuration: %v", err)
		}

		resp, err := server.ValidateProviderConfig(context.Background(), &tfprotov6.ValidateProviderConfigRequest{Config: &config})
		if err != nil {
			t.Fatalf("ValidateProviderConfig() failed: %v", err)
		}

		return resp.Diagnostics
	}

	sdkServer, err := tf5to6server.UpgradeServer(context.Background(), NewProvider().GRPCProvider)
	if err != nil {
		t.Fatalf("UpgradeServer() failed: %v", err)
	}
	want := validate(sdkServer)
	if !testHasErrorDiagnostic(want) {
		t.Fatalf("the SDKv2 provider accepted a fractional rest_timeout: %+v", want)
	}

	if got := validate(testMuxServer(t, NewProvider())); !reflect.DeepEqual(got, want) {
		for _, d := range got {
			t.Logf("%s: %s: %s", d.Severity, d.Summary, d.Detail)
		}
		t.Errorf("mux returned %d diagnostics, want the SDKv2 provider's %d", len(got), len(want))
	}
}

func testFrameworkConfigure(t *testing.T, sdkProvider *schema.Provider, values map[string]any) provider.ConfigureResponse {
	t.Helper()

	p := newFrameworkProvider(sdkProvider)

	var schemaResp provider.SchemaResponse
	p.Schema(context.Background(), provider.SchemaRequest{}, &schemaResp)
	if schemaResp.Diagnostics.HasError() {
		t.Fatalf("Schema() returned an error: %v", schemaResp.Diagnostics)
	}

	raw := testProviderConfigValue(t, testProviderSchema(t, testMuxServer(t, sdkProvider)).Provider, values)

	var resp provider.ConfigureResponse
	p.Configure(context.Background(), provider.ConfigureRequest{
		Config: tfsdk.Config{Schema: schemaResp.Schema, Raw: raw},
	}, &resp)

	return resp
}

func TestFrameworkConfigureUnknownValues(t *testing.T) {
	for _, name := range testConnectionAttributes {
		t.Run(name, func(t *testing.T) {
			testClearProviderEnv(t)
			url, requests := testRESTRouter(t)

			// A client left from an earlier configuration must not be handed out either.
			sdkProvider := NewProvider()
			sdkProvider.SetMeta(&RestClient{})

			values := map[string]any{"hosturl": url, "username": "admin", "password": "secret"}
			values[name] = tftypes.UnknownValue
			resp := testFrameworkConfigure(t, sdkProvider, values)

			if len(resp.Diagnostics) != 0 {
				t.Fatalf("Configure() returned diagnostics: %v", resp.Diagnostics)
			}
			if got := requests.Load(); got != 0 {
				t.Errorf("Configure() sent %d request(s) to the router, want 0", got)
			}

			client, err := resp.ResourceData.(frameworkClientFunc)()
			if err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("client error = %v, want one naming %s", err, name)
			}
			if client != nil {
				t.Errorf("got a client %T for an unknown %s", client, name)
			}
		})
	}
}

func TestFrameworkConfigureSharesSDKClient(t *testing.T) {
	testClearProviderEnv(t)

	sdkProvider := NewProvider()
	resp := testFrameworkConfigure(t, sdkProvider, map[string]any{"hosturl": "https://router.local", "username": "admin"})
	if len(resp.Diagnostics) != 0 {
		t.Fatalf("Configure() returned diagnostics: %v", resp.Diagnostics)
	}
	getClient := resp.ResourceData.(frameworkClientFunc)

	if client, err := getClient(); err == nil || client != nil {
		t.Errorf("got client %v, error %v before the SDKv2 provider was configured", client, err)
	}

	// The client is looked up when it is used, so the order in which the mux configures the providers does not matter.
	want := &RestClient{}
	sdkProvider.SetMeta(want)

	client, err := getClient()
	if err != nil {
		t.Fatalf("failed to get the client: %v", err)
	}
	if client != Client(want) {
		t.Errorf("got client %p, want the SDKv2 provider's %p", client, want)
	}
}

func TestMuxServerConfigureOpensOneConnection(t *testing.T) {
	testClearProviderEnv(t)
	url, requests := testRESTRouter(t)

	sdkProvider := NewProvider()
	diags := testConfigureServer(t, testMuxServer(t, sdkProvider), map[string]any{"hosturl": url, "username": "admin"})
	if testHasErrorDiagnostic(diags) {
		t.Fatalf("ConfigureProvider() returned an error: %v", diags)
	}

	if _, ok := sdkProvider.Meta().(*RestClient); !ok {
		t.Errorf("the wrapped SDKv2 provider was not configured: Meta() is %T", sdkProvider.Meta())
	}
	if got := requests.Load(); got != 1 {
		t.Errorf("configuration sent %d requests to the router, want only the SDKv2 version check", got)
	}
}

// Unknown values reach the SDKv2 NewClient as empty strings. The mux has to report exactly what the SDKv2 provider
// reports on its own.
func TestMuxServerConfigureUnknownValuesMatchesSDK(t *testing.T) {
	for _, name := range testConnectionAttributes {
		t.Run(name, func(t *testing.T) {
			testClearProviderEnv(t)
			url, _ := testRESTRouter(t)

			values := map[string]any{"hosturl": url, "username": "admin", "password": "secret"}
			values[name] = tftypes.UnknownValue

			sdkServer, err := tf5to6server.UpgradeServer(context.Background(), NewProvider().GRPCProvider)
			if err != nil {
				t.Fatalf("UpgradeServer() failed: %v", err)
			}
			want := testConfigureServer(t, sdkServer, values)
			got := testConfigureServer(t, testMuxServer(t, NewProvider()), values)

			if !reflect.DeepEqual(got, want) {
				t.Errorf("mux diagnostics = %+v, want %+v", got, want)
			}
			if gotErr, wantErr := testHasErrorDiagnostic(got), name == "hosturl"; gotErr != wantErr {
				t.Errorf("error diagnostic = %v, want %v: %+v", gotErr, wantErr, got)
			}
			for _, d := range got {
				t.Logf("%s: %s: %s", d.Severity, d.Summary, d.Detail)
			}
		})
	}
}

// Terraform writes this configuration for `terraform plan -generate-config-out`. An "id" in it fails validation, because
// no resource declares one.
func TestMuxServerGeneratedConfigOmitsID(t *testing.T) {
	testClearProviderEnv(t)

	server := testMuxServer(t, NewProvider())
	const typeName = "routeros_interface_list"
	stateType := testProviderSchema(t, server).ResourceSchemas[typeName].ValueType()

	values := map[string]tftypes.Value{}
	for name, attrType := range stateType.(tftypes.Object).AttributeTypes {
		values[name] = tftypes.NewValue(attrType, nil)
	}
	values["id"] = tftypes.NewValue(tftypes.String, "*1")
	values["name"] = tftypes.NewValue(tftypes.String, "lan")

	state, err := tfprotov6.NewDynamicValue(stateType, tftypes.NewValue(stateType, values))
	if err != nil {
		t.Fatalf("failed to encode the state: %v", err)
	}

	resp, err := server.GenerateResourceConfig(context.Background(),
		&tfprotov6.GenerateResourceConfigRequest{TypeName: typeName, State: &state})
	if err != nil {
		t.Fatalf("GenerateResourceConfig() failed: %v", err)
	}
	if len(resp.Diagnostics) != 0 {
		t.Fatalf("GenerateResourceConfig() returned diagnostics: %+v", resp.Diagnostics)
	}

	config, err := resp.Config.Unmarshal(stateType)
	if err != nil {
		t.Fatalf("failed to decode the configuration: %v", err)
	}
	values["id"] = tftypes.NewValue(tftypes.String, nil)
	if want := tftypes.NewValue(stateType, values); !config.Equal(want) {
		t.Errorf("generated configuration = %s, want %s", config, want)
	}
}
