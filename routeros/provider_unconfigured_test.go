package routeros

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// testDynamicObject encodes an object of the schema with every attribute null except the given ones, and a null object.
func testDynamicObject(t *testing.T, s *tfprotov6.Schema, values map[string]any) (object, null tfprotov6.DynamicValue) {
	t.Helper()

	value := testProviderConfigValue(t, s, values)
	object, err := tfprotov6.NewDynamicValue(value.Type(), value)
	if err != nil {
		t.Fatal(err)
	}
	null, err = tfprotov6.NewDynamicValue(value.Type(), tftypes.NewValue(value.Type(), nil))
	if err != nil {
		t.Fatal(err)
	}

	return object, null
}

func testPlanCreate(t *testing.T, server tfprotov6.ProviderServer, typeName string, values map[string]any) string {
	t.Helper()

	config, null := testDynamicObject(t, testProviderSchema(t, server).ResourceSchemas[typeName], values)
	resp, err := server.PlanResourceChange(context.Background(), &tfprotov6.PlanResourceChangeRequest{
		TypeName: typeName, Config: &config, ProposedNewState: &config, PriorState: &null,
	})
	if err != nil {
		t.Fatal(err)
	}

	return testDiagnosticText(resp.Diagnostics)
}

func TestProviderWithoutHostURL(t *testing.T) {
	testClearProviderEnv(t)
	server := testMuxServer(t, NewProvider())
	if diags := testConfigureServer(t, server, nil); len(diags) != 0 {
		t.Fatalf("ConfigureProvider() returned diagnostics: %+v", diags[0])
	}

	t.Run("resource plan", func(t *testing.T) {
		wantDiagnostic(t, testPlanCreate(t, server, "routeros_ip_address", map[string]any{"address": "10.0.0.1/24", "interface": "ether1"}),
			"Provider not configured", "hosturl is not set", "ROS_HOSTURL")
	})

	t.Run("resource read", func(t *testing.T) {
		state, _ := testDynamicObject(t, testProviderSchema(t, server).ResourceSchemas["routeros_ip_address"],
			map[string]any{"id": "*1", "address": "10.0.0.1/24", "interface": "ether1", "___id___": 1, "___path___": "/ip/address"})
		resp, err := server.ReadResource(context.Background(), &tfprotov6.ReadResourceRequest{TypeName: "routeros_ip_address", CurrentState: &state})
		if err != nil {
			t.Fatal(err)
		}
		wantDiagnostic(t, testDiagnosticText(resp.Diagnostics), "hosturl is not set")
	})

	t.Run("data source", func(t *testing.T) {
		config, _ := testDynamicObject(t, testProviderSchema(t, server).DataSourceSchemas["routeros_ip_addresses"], nil)
		resp, err := server.ReadDataSource(context.Background(), &tfprotov6.ReadDataSourceRequest{TypeName: "routeros_ip_addresses", Config: &config})
		if err != nil {
			t.Fatal(err)
		}
		wantDiagnostic(t, testDiagnosticText(resp.Diagnostics), "hosturl is not set")
	})

	t.Run("action", func(t *testing.T) {
		s := &testActionServer{ProviderServer: server, t: t}
		diags, _ := s.invoke(context.Background(), "routeros_system_reboot", nil)
		wantDiagnostic(t, diags, "Provider not configured", "hosturl is not set")
	})

	for name, values := range map[string]map[string]any{
		"routeros_wireguard_keys": {"number": 1},
		"routeros_mac_bootstrap": {
			"interface": "eth0", "mac_address": "54:05:AB:01:02:03", "address": "10.0.0.1/24", "target_interface": "ether2",
			"username": "admin", "allow_insecure_l2": true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := testPlanCreate(t, server, name, values); got != "" {
				t.Errorf("plan diagnostics = %s, want none", got)
			}
		})
	}
}

// A resource that is local by mistake would skip the check for a missing hosturl.
func TestLocalResources(t *testing.T) {
	resources := NewProvider().ResourcesMap
	local := slices.DeleteFunc(slices.Sorted(maps.Keys(resources)), func(name string) bool { return !isLocalResource(resources[name]) })
	if want := []string{"routeros_mac_bootstrap", "routeros_wireguard_keys"}; !slices.Equal(local, want) {
		t.Errorf("local resources = %v, want %v", local, want)
	}
}

func TestProviderWithoutUsername(t *testing.T) {
	testClearProviderEnv(t)
	url, requests := testRESTRouter(t)

	got := testDiagnosticText(testConfigureServer(t, testMuxServer(t, NewProvider()), map[string]any{"hosturl": url}))
	if !strings.Contains(got, "username is not set") || !strings.Contains(got, "ROS_USERNAME") {
		t.Errorf("diagnostics = %q, want an error about the username", got)
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("the provider sent %d request(s) without a username", n)
	}
}

func TestProviderHostURLFromEnvironment(t *testing.T) {
	testClearProviderEnv(t)
	url, _ := testRESTRouter(t)
	t.Setenv("ROS_HOSTURL", url)
	t.Setenv("ROS_USERNAME", "admin")

	sdkProvider := NewProvider()
	if diags := testConfigureServer(t, testMuxServer(t, sdkProvider), nil); testHasErrorDiagnostic(diags) {
		t.Fatalf("ConfigureProvider() returned an error: %s", testDiagnosticText(diags))
	}
	if _, ok := sdkProvider.Meta().(*RestClient); !ok {
		t.Errorf("Meta() is %T, want *RestClient", sdkProvider.Meta())
	}
}
