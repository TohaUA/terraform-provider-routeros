package routeros

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-mux/tf5to6server"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// tlsRouter puts a fake router behind TLS. It counts every connection, also one that ends in the TLS handshake.
type tlsRouter struct {
	*fakeRouter
	url         string
	certificate []byte // DER
	connections atomic.Int32
}

type countingListener struct {
	net.Listener
	connections *atomic.Int32
}

func (l countingListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err == nil {
		l.connections.Add(1)
	}
	return conn, err
}

func newTLSRouter(t *testing.T, transport string) *tlsRouter {
	t.Helper()

	r := &tlsRouter{fakeRouter: newFakeRouter(t)}
	server := httptest.NewUnstartedServer(http.HandlerFunc(r.serveREST))
	server.Listener = countingListener{server.Listener, &r.connections}
	server.StartTLS()
	t.Cleanup(server.Close)
	r.url, r.certificate = server.URL, server.Certificate().Raw
	if transport == "REST" {
		return r
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = listener.Close()
		r.endSessions()
	})
	go func() {
		accept := tls.NewListener(countingListener{listener, &r.connections}, &tls.Config{Certificates: server.TLS.Certificates})
		for {
			conn, err := accept.Accept()
			if err != nil {
				return
			}
			go r.serveAPI(conn)
		}
	}()
	r.url = "apis://" + listener.Addr().String()

	return r
}

func (r *tlsRouter) fingerprint() string {
	sum := sha256.Sum256(r.certificate)
	return hex.EncodeToString(sum[:])
}

// answered counts what the router did for clients that completed the TLS handshake.
func (r *tlsRouter) answered() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.logins + r.reads + len(r.commands)
}

func (r *tlsRouter) caFile(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: r.certificate}), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// testUnknownSettingsUse sends what Terraform sends after it has configured the provider, and returns the answers.
func testUnknownSettingsUse(t *testing.T, server tfprotov6.ProviderServer) map[string][]*tfprotov6.Diagnostic {
	t.Helper()
	ctx, schemas := context.Background(), testProviderSchema(t, server)
	pack := func(s *tfprotov6.Schema, values map[string]any) *tfprotov6.DynamicValue {
		value := tftypes.NewValue(s.ValueType(), nil)
		if values != nil {
			value = testProviderConfigValue(t, s, values)
		}
		packed, err := tfprotov6.NewDynamicValue(value.Type(), value)
		if err != nil {
			t.Fatal(err)
		}
		return &packed
	}
	const typeName, sourceName = "routeros_system_identity", "routeros_system_resource"
	identity := schemas.ResourceSchemas[typeName]
	state, null := pack(identity, map[string]any{"id": "system.identity", "name": "old"}), pack(identity, nil)

	answers := map[string][]*tfprotov6.Diagnostic{}
	read, err := server.ReadResource(ctx, &tfprotov6.ReadResourceRequest{TypeName: typeName, CurrentState: state})
	if err != nil {
		t.Fatal(err)
	}
	answers["read"] = read.Diagnostics
	source, err := server.ReadDataSource(ctx, &tfprotov6.ReadDataSourceRequest{
		TypeName: sourceName, Config: pack(schemas.DataSourceSchemas[sourceName], map[string]any{}),
	})
	if err != nil {
		t.Fatal(err)
	}
	answers["data source"] = source.Diagnostics
	config := pack(identity, map[string]any{"name": "new"})
	for name, prior := range map[string]*tfprotov6.DynamicValue{"plan of a create": null, "plan of an update": state} {
		plan, err := server.PlanResourceChange(ctx, &tfprotov6.PlanResourceChangeRequest{
			TypeName: typeName, PriorState: prior, Config: config, ProposedNewState: config,
		})
		if err != nil {
			t.Fatal(err)
		}
		answers[name] = plan.Diagnostics
	}
	destroy, err := server.PlanResourceChange(ctx, &tfprotov6.PlanResourceChangeRequest{
		TypeName: typeName, PriorState: state, Config: null, ProposedNewState: null,
	})
	if err != nil {
		t.Fatal(err)
	}
	answers["plan of a destroy"] = destroy.Diagnostics
	applied, err := server.ApplyResourceChange(ctx, &tfprotov6.ApplyResourceChangeRequest{
		TypeName: typeName, PriorState: state, Config: null, PlannedState: null,
	})
	if err != nil {
		t.Fatal(err)
	}
	answers["destroy"] = applied.Diagnostics

	return answers
}

// The provider must not connect with only a part of its settings, neither on its own nor behind the mux. Every use of a
// router fails and names the settings. Only the plan of a destroy works: Terraform can make it while a value is unknown that
// it knows again when it destroys.
func TestProviderRefusesUnknownSettings(t *testing.T) {
	unknown := any(tftypes.UnknownValue)

	for _, transport := range testNames {
		for name, tc := range map[string]struct {
			values map[string]any
			env    map[string]string
			want   []string
		}{
			"hosturl":        {values: map[string]any{"hosturl": unknown, "insecure": true}, want: []string{"hosturl"}},
			"username":       {values: map[string]any{"username": unknown, "insecure": true}, want: []string{"username"}},
			"password":       {values: map[string]any{"password": unknown, "insecure": true}, want: []string{"password"}},
			"ca_certificate": {values: map[string]any{"ca_certificate": unknown}, want: []string{"ca_certificate"}},
			"ca_certificate with insecure": {
				values: map[string]any{"ca_certificate": unknown, "insecure": true}, want: []string{"ca_certificate"},
			},
			"tls_fingerprint": {values: map[string]any{"tls_fingerprint": unknown}, want: []string{"tls_fingerprint"}},
			"tls_fingerprint with insecure": {
				values: map[string]any{"tls_fingerprint": unknown, "insecure": true}, want: []string{"tls_fingerprint"},
			},
			"insecure":     {values: map[string]any{"insecure": unknown}, want: []string{"insecure"}},
			"rest_timeout": {values: map[string]any{"rest_timeout": unknown, "insecure": true}, want: []string{"rest_timeout"}},
			// A value in the configuration wins over the environment, also before it is known.
			"environment": {
				values: map[string]any{"hosturl": unknown, "tls_fingerprint": unknown},
				env:    map[string]string{"ROS_HOSTURL": "router", "ROS_TLS_FINGERPRINT": "pin"},
				want:   []string{"hosturl", "tls_fingerprint"},
			},
			"all": {
				values: map[string]any{
					"hosturl": unknown, "username": unknown, "password": unknown, "ca_certificate": unknown,
					"tls_fingerprint": unknown, "insecure": unknown, "rest_timeout": unknown, "suppress_syso_del_warn": unknown,
				},
				want: []string{"ca_certificate", "hosturl", "insecure", "password", "rest_timeout", "tls_fingerprint", "username"},
			},
		} {
			t.Run(transport+"/"+name, func(t *testing.T) {
				testClearProviderEnv(t)
				r := newTLSRouter(t, transport)
				for key, value := range tc.env {
					t.Setenv(key, strings.NewReplacer("router", r.url, "pin", r.fingerprint()).Replace(value))
				}

				values := map[string]any{"hosturl": r.url, "username": "admin", "password": "secret"}
				maps.Copy(values, tc.values)

				sdkOnly, err := tf5to6server.UpgradeServer(context.Background(), providerOnSDK(NewProvider()).GRPCProvider)
				if err != nil {
					t.Fatalf("UpgradeServer() failed: %v", err)
				}
				for name, server := range map[string]tfprotov6.ProviderServer{"SDK": sdkOnly, "mux": testMuxServer(t, NewProvider())} {
					if diags := testConfigureServer(t, server, values); len(diags) != 0 {
						t.Errorf("%s: ConfigureProvider() returned %s", name, testDiagnosticText(diags))
					}
					for use, diags := range testUnknownSettingsUse(t, server) {
						use := name + ", " + use
						if strings.HasSuffix(use, "plan of a destroy") {
							if testHasErrorDiagnostic(diags) {
								t.Errorf("%s: diagnostics = %s, want no error", use, testDiagnosticText(diags))
							}
							continue
						}
						if name == "SDK" && strings.Contains(use, "plan of") {
							continue // only the mux checks plans; the SDK never connects for one
						}
						if len(diags) != 1 || diags[0].Severity != tfprotov6.DiagnosticSeverityError {
							t.Errorf("%s: diagnostics = %s, want one error", use, testDiagnosticText(diags))
							continue
						}
						got := diags[0].Summary + ". " + diags[0].Detail
						for _, want := range []string{"not known yet: " + strings.Join(tc.want, ", ") + ". ", "-target", "separate root module"} {
							if !strings.Contains(got, want) {
								t.Errorf("%s: error = %q, want it to contain %q", use, got, want)
							}
						}
					}
				}
				if got := r.connections.Load(); got != 0 {
					t.Errorf("the router got %d connection(s), want none", got)
				}
			})
		}
	}
}

// A new provider setting has to be put into connectionSettings, or here if a connection does not depend on it.
func TestConnectionSettingsCoverTheSchema(t *testing.T) {
	want := []string{"suppress_syso_del_warn"}
	want = slices.Sorted(slices.Values(append(want, connectionSettings...)))

	if got := slices.Sorted(maps.Keys(Provider().Schema)); !slices.Equal(got, want) {
		t.Errorf("provider settings = %v, want %v", got, want)
	}
}

func TestProviderValidatesUnknownSettings(t *testing.T) {
	testClearProviderEnv(t)
	server := testMuxServer(t, NewProvider())

	values := map[string]any{}
	for name := range Provider().Schema {
		values[name] = tftypes.UnknownValue
	}
	value := testProviderConfigValue(t, testProviderSchema(t, server).Provider, values)
	config, err := tfprotov6.NewDynamicValue(value.Type(), value)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := server.ValidateProviderConfig(context.Background(), &tfprotov6.ValidateProviderConfigRequest{Config: &config})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Diagnostics) != 0 {
		t.Errorf("ValidateProviderConfig() returned %s", testDiagnosticText(resp.Diagnostics))
	}
}

// A setting that is null takes its environment variable and does not count as unknown. A connection does not depend on
// suppress_syso_del_warn, so that one may be unknown.
func TestProviderSettingsFromEnvironment(t *testing.T) {
	pin := func(t *testing.T, r *tlsRouter) { t.Setenv("ROS_TLS_FINGERPRINT", r.fingerprint()) }

	for _, transport := range testNames {
		for name, tc := range map[string]struct {
			env    func(t *testing.T, r *tlsRouter)
			values map[string]any
			want   string
		}{
			"pin": {env: pin},
			"pin, unknown suppress_syso_del_warn": {
				env: pin, values: map[string]any{"suppress_syso_del_warn": tftypes.UnknownValue},
			},
			"wrong pin": {
				env:  func(t *testing.T, _ *tlsRouter) { t.Setenv("ROS_TLS_FINGERPRINT", strings.Repeat("0", 64)) },
				want: "tls_fingerprint verification failed",
			},
			"CA":         {env: func(t *testing.T, r *tlsRouter) { t.Setenv("ROS_CA_CERTIFICATE", r.caFile(t)) }},
			"insecure":   {env: func(t *testing.T, _ *tlsRouter) { t.Setenv("ROS_INSECURE", "true") }},
			"full check": {env: func(*testing.T, *tlsRouter) {}, want: "failed to verify certificate"},
		} {
			t.Run(transport+"/"+name, func(t *testing.T) {
				testClearProviderEnv(t)
				r := newTLSRouter(t, transport)
				t.Setenv("ROS_HOSTURL", r.url)
				t.Setenv("ROS_USERNAME", "admin")
				t.Setenv("ROS_PASSWORD", "secret")
				tc.env(t, r)

				sdkProvider := NewProvider()
				diags := testConfigureServer(t, testMuxServer(t, sdkProvider), tc.values)

				if tc.want != "" {
					if got := testDiagnosticText(diags); !testHasErrorDiagnostic(diags) || !strings.Contains(got, tc.want) {
						t.Errorf("diagnostics = %q, want an error with %q", got, tc.want)
					}
					if got := r.answered(); got != 0 {
						t.Errorf("the router got %d request(s) without a trusted certificate", got)
					}
					return
				}
				if len(diags) != 0 {
					t.Fatalf("ConfigureProvider() returned %s", testDiagnosticText(diags))
				}
				var username, password string
				switch client := sdkProvider.Meta().(type) {
				case *ApiClient:
					username, password = client.Username, client.Password
				case *RestClient:
					username, password = client.Username, client.Password
				}
				if username != "admin" || password != "secret" {
					t.Errorf("credentials = %q, %q, want the ones from the environment", username, password)
				}
			})
		}
	}
}

// testPinConfig is a resource whose output Terraform knows only once the resource has been applied.
func testPinConfig(fingerprint string) string {
	return fmt.Sprintf(`
resource "terraform_data" "pin" {
  input = %q
}
`, fingerprint)
}

// Runs the terraform binary, as only Terraform itself decides which values are unknown and how they are sent.
func TestTerraformRefusesUnknownFingerprint(t *testing.T) {
	// Without this check resource.UnitTest would download Terraform.
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("needs the terraform binary")
	}

	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			testClearProviderEnv(t)
			t.Setenv("ROS_USERNAME", "admin")
			t.Setenv("ROS_PASSWORD", "secret")
			t.Setenv("ROS_INSECURE", "true") // as in CI; "insecure = false" in the configuration wins
			r := newTLSRouter(t, transport)
			r.handle("/system/identity/set", func(map[string]string) fakeReply { return fakeReply{} })

			config := func(pin string) string {
				return testPinConfig(r.fingerprint()) + fmt.Sprintf(`
provider "routeros" {
  hosturl         = %q
  insecure        = false
  tls_fingerprint = %s
}

resource "routeros_system_identity" "test" {
  name = "fake"
}
`, r.url, pin)
			}
			refused := func(pin string) resource.TestStep {
				return resource.TestStep{
					Config:      config(pin),
					ExpectError: regexp.MustCompile(`(?s)not known yet: tls_fingerprint.*-target`),
				}
			}
			noConnection := func(*terraform.State) error {
				if got := r.connections.Load(); got != 0 {
					return fmt.Errorf("the router got %d connection(s), want none", got)
				}
				return nil
			}

			sdkProvider := NewProvider()
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: map[string]func() (tfprotov6.ProviderServer, error){
					"routeros": func() (tfprotov6.ProviderServer, error) { return NewMuxServer(context.Background(), sdkProvider) },
				},
				Steps: []resource.TestStep{
					refused("terraform_data.pin.output"),
					// Terraform knows how this one starts.
					refused(`"sha256:${terraform_data.pin.output}"`),
					{Config: testPinConfig(r.fingerprint()), Check: noConnection},
					{
						Config: config("terraform_data.pin.output"),
						Check:  resource.TestCheckResourceAttr("routeros_system_identity.test", "name", "fake"),
					},
				},
			})
			if got := r.paths(); !slices.Contains(got, "/system/identity/set") {
				t.Errorf("commands = %v, want the identity to be set through the pinned connection", got)
			}
		})
	}
}

func TestAccProviderUnknownFingerprint(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			testAccPreCheck(t)
			testSetTransportEnv(t, name)
			t.Setenv("ROS_CA_CERTIFICATE", "")

			routerURL, err := url.Parse(os.Getenv("ROS_HOSTURL"))
			if err != nil {
				t.Fatal(err)
			}
			_, port, host, err := resolveConnectionEndpoint(routerURL)
			if err != nil {
				t.Fatal(err)
			}
			conn, err := tls.Dial("tcp", net.JoinHostPort(host, fmt.Sprint(port)), &tls.Config{InsecureSkipVerify: true})
			if err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(conn.ConnectionState().PeerCertificates[0].Raw)
			_ = conn.Close()
			fingerprint := hex.EncodeToString(sum[:])

			config := testPinConfig(fingerprint) + `
provider "routeros" {
  insecure        = false
  tls_fingerprint = terraform_data.pin.output
}

data "routeros_system_resource" "test" {
}
`
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{
					{Config: config, ExpectError: regexp.MustCompile(`not known yet: tls_fingerprint`)},
					{Config: testPinConfig(fingerprint)},
					{Config: config, Check: testAccCheckBuild(t, name, nil)},
				},
			})
		})
	}
}
