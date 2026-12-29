package routeros

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/go-routeros/routeros/v3/proto"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

const testInterfaceWireguardAddress = "routeros_interface_wireguard.test_wg_interface"

// Two private keys and the public keys that belong to them.
const (
	testWireguardPrivateKeyA = "gLP306E2BCZBeyZ0ILrS5Ubdg4VjkFYiWkg7HpKYM10="
	testWireguardPublicKeyA  = "HhbyDzG6loyFAsB040GvnOcRH1Ks+M44utp6REaWPxo="
	testWireguardPrivateKeyB = "yAnz5TF+lXXJte14tji3zlMNq+hd2rYUIgJBgB3fBmk="
	testWireguardPublicKeyB  = "HIgo9xNzJMWLKASShiTqIybxZ0U3wGLiUeJ1PKf8ykw="
)

// fakeWireguardRouter holds one WireGuard interface and keeps its public key in step with the private key. A set returns
// the changed interface over REST and nothing over the API.
type fakeWireguardRouter struct {
	item   MikrotikItem
	sets   []MikrotikItem
	reject bool // refuse every set
}

func (r *fakeWireguardRouter) set(args MikrotikItem) bool {
	if r.reject {
		return false
	}
	delete(args, ".id")
	r.sets = append(r.sets, args)
	maps.Copy(r.item, args)
	r.item["public-key"] = map[string]string{
		testWireguardPrivateKeyA: testWireguardPublicKeyA, testWireguardPrivateKeyB: testWireguardPublicKeyB,
	}[r.item["private-key"]]
	return true
}

func (r *fakeWireguardRouter) client(t *testing.T, transport string) Client {
	t.Helper()

	if transport == "REST" {
		return newMockRESTClient(t, r.serveREST)
	}

	dialer := &fakeDialer{}
	return &ApiClient{
		ctx:       context.Background(),
		Transport: TransportAPI,
		pool: newAPIPool(func(ctx context.Context, timeout time.Duration) (*apiSession, error) {
			session, err := dialer.dial(ctx, timeout)
			if err != nil {
				return nil, err
			}
			peer := dialer.peer(dialer.count() - 1)
			t.Cleanup(func() { _ = peer.Close() })
			go r.serveAPI(peer)
			return session, nil
		}, 2*time.Second, 1),
	}
}

func (r *fakeWireguardRouter) serveREST(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if req.Method == http.MethodGet {
		_ = json.NewEncoder(w).Encode([]MikrotikItem{r.item})
		return
	}

	var args MikrotikItem
	if err := json.NewDecoder(req.Body).Decode(&args); err != nil || req.Method != http.MethodPatch || !r.set(args) {
		http.Error(w, `{"error":400,"message":"Bad Request","detail":"failure: refused"}`, http.StatusBadRequest)
		return
	}
	_ = json.NewEncoder(w).Encode(r.item)
}

func (r *fakeWireguardRouter) serveAPI(conn net.Conn) {
	reader, w := bufio.NewReader(conn), proto.NewWriter(conn)
	send := func(word string, item MikrotikItem) {
		w.BeginSentence()
		w.WriteWord(word)
		for name, value := range item {
			w.WriteWord("=" + name + "=" + value)
		}
		_ = w.EndSentence()
	}

	for {
		words, err := readAPICommandWords(reader)
		if err != nil {
			return
		}
		args := MikrotikItem{}
		for _, word := range words[1:] {
			name, value, _ := strings.Cut(strings.TrimPrefix(word, "="), "=")
			args[name] = value
		}
		switch {
		case words[0] == "/interface/wireguard/print":
			send("!re", r.item)
		case words[0] != "/interface/wireguard/set" || !r.set(args):
			send("!trap", MikrotikItem{"message": "failure: refused"})
		}
		send("!done", nil)
	}
}

// testWireguardServer plans and applies one routeros_interface_wireguard the way Terraform does.
type testWireguardServer struct {
	tfprotov6.ProviderServer
	t      *testing.T
	schema *tfprotov6.Schema
}

func newTestWireguardServer(t *testing.T, client Client) *testWireguardServer {
	t.Helper()
	testClearProviderEnv(t)

	sdkProvider := NewProvider()
	sdkProvider.SetMeta(client)
	server := testMuxServer(t, sdkProvider)

	return &testWireguardServer{server, t, testProviderSchema(t, server).ResourceSchemas["routeros_interface_wireguard"]}
}

func (s *testWireguardServer) encode(value tftypes.Value) *tfprotov6.DynamicValue {
	s.t.Helper()

	encoded, err := tfprotov6.NewDynamicValue(s.schema.ValueType(), value)
	if err != nil {
		s.t.Fatal(err)
	}

	return &encoded
}

func (s *testWireguardServer) decode(encoded *tfprotov6.DynamicValue) tftypes.Value {
	s.t.Helper()

	value, err := encoded.Unmarshal(s.schema.ValueType())
	if err != nil {
		s.t.Fatal(err)
	}

	return value
}

func (s *testWireguardServer) attributes(value tftypes.Value) map[string]tftypes.Value {
	s.t.Helper()

	var attrs map[string]tftypes.Value
	if err := value.As(&attrs); err != nil {
		s.t.Fatal(err)
	}

	return attrs
}

func (s *testWireguardServer) plan(prior, config tftypes.Value) *tfprotov6.PlanResourceChangeResponse {
	s.t.Helper()

	old, proposed := s.attributes(prior), maps.Clone(s.attributes(config))
	for _, attr := range s.schema.Block.Attributes {
		switch {
		case attr.WriteOnly:
			proposed[attr.Name] = tftypes.NewValue(attr.Type, nil)
		case attr.Computed && proposed[attr.Name].IsNull():
			proposed[attr.Name] = old[attr.Name]
		}
	}

	resp, err := s.PlanResourceChange(context.Background(), &tfprotov6.PlanResourceChangeRequest{
		TypeName: "routeros_interface_wireguard", PriorState: s.encode(prior), Config: s.encode(config),
		ProposedNewState: s.encode(tftypes.NewValue(s.schema.ValueType(), proposed)),
	})
	if err != nil {
		s.t.Fatal(err)
	}
	if text := testDiagnosticText(resp.Diagnostics); text != "" {
		s.t.Fatal(text)
	}
	if len(resp.RequiresReplace) != 0 {
		s.t.Fatalf("the plan replaces the interface because of %v", resp.RequiresReplace)
	}

	return resp
}

// apply returns the new state and the text of the diagnostics.
func (s *testWireguardServer) apply(prior, config tftypes.Value) (tftypes.Value, string) {
	s.t.Helper()

	plan := s.plan(prior, config)
	resp, err := s.ApplyResourceChange(context.Background(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName: "routeros_interface_wireguard", PriorState: s.encode(prior), Config: s.encode(config),
		PlannedState: plan.PlannedState, PlannedPrivate: plan.PlannedPrivate,
	})
	if err != nil {
		s.t.Fatal(err)
	}

	return s.decode(resp.NewState), testDiagnosticText(resp.Diagnostics)
}

func (s *testWireguardServer) publicKey(value tftypes.Value) string {
	s.t.Helper()

	var key string
	if err := s.attributes(value)["public_key"].As(&key); err != nil {
		s.t.Fatalf("public_key: %v", err)
	}

	return key
}

// config is a configuration with a private key, a version of it and a comment.
func (s *testWireguardServer) config(private string, version any, comment string) tftypes.Value {
	s.t.Helper()

	return testProviderConfigValue(s.t, s.schema, map[string]any{
		"name": "wg1", "listen_port": 13231, "private_key": private, "private_key_wo_version": version, "comment": comment,
	})
}

// state is the state of an interface that uses testWireguardPrivateKeyA.
func (s *testWireguardServer) state(version any) tftypes.Value {
	s.t.Helper()

	return testProviderConfigValue(s.t, s.schema, map[string]any{
		"id": "*1", "name": "wg1", "listen_port": 13231, "private_key_wo_version": version, "comment": "old",
		"public_key": testWireguardPublicKeyA, "disabled": false, "mtu": "1420", "running": true,
	})
}

// Terraform generates another ephemeral private key in every run, so a private key without a new version is no change, and
// with a new version its public key cannot be known before the apply.
func TestInterfaceWireguardPublicKeyPlan(t *testing.T) {
	s := newTestWireguardServer(t, nil)

	for _, tc := range []struct {
		name        string
		old         any
		private     string
		new         any
		comment     string
		wantUnknown bool
	}{
		{"version raised", 1, testWireguardPrivateKeyB, 2, "old", true},
		{"version and comment changed", 1, testWireguardPrivateKeyB, 2, "new", true},
		{"version added", nil, testWireguardPrivateKeyB, 1, "old", true},
		{"version removed", 1, testWireguardPrivateKeyB, nil, "old", true},
		{"version unknown", 1, testWireguardPrivateKeyB, tftypes.UnknownValue, "old", true},
		{"first version unknown", nil, testWireguardPrivateKeyB, tftypes.UnknownValue, "old", true},
		{"no change", 1, testWireguardPrivateKeyA, 1, "old", false},
		{"comment changed", 1, testWireguardPrivateKeyA, 1, "new", false},
		{"private key changed", 1, testWireguardPrivateKeyB, 1, "old", false},
		{"private key and comment changed", 1, testWireguardPrivateKeyB, 1, "new", false},
		{"private key changed without a version", nil, testWireguardPrivateKeyB, nil, "old", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			planned := s.decode(s.plan(s.state(tc.old), s.config(tc.private, tc.new, tc.comment)).PlannedState)

			if got := !s.attributes(planned)["public_key"].IsKnown(); got != tc.wantUnknown {
				t.Fatalf("public_key unknown = %v, want %v", got, tc.wantUnknown)
			}
			if !tc.wantUnknown && s.publicKey(planned) != testWireguardPublicKeyA {
				t.Errorf("the plan changes public_key to %s", s.publicKey(planned))
			}
		})
	}
}

func TestInterfaceWireguardKeyReplacement(t *testing.T) {
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			router := &fakeWireguardRouter{item: MikrotikItem{
				".id": "*1", "name": "wg1", "listen-port": "13231", "comment": "old", "disabled": "false", "mtu": "1420",
				"running": "true", "private-key": testWireguardPrivateKeyA, "public-key": testWireguardPublicKeyA,
			}}
			s := newTestWireguardServer(t, router.client(t, transport))

			// One apply is enough for the new public key to reach the state.
			config := s.config(testWireguardPrivateKeyB, 2, "old")
			state, diags := s.apply(s.state(1), config)
			if diags != "" {
				t.Fatal(diags)
			}
			if len(router.sets) != 1 || router.sets[0]["private-key"] != testWireguardPrivateKeyB {
				t.Fatalf("the router did not get exactly the new private key in one set: %d sets", len(router.sets))
			}
			if got := s.publicKey(state); got != testWireguardPublicKeyB {
				t.Fatalf("public_key = %s, want the new one, %s", got, testWireguardPublicKeyB)
			}
			if planned := s.decode(s.plan(state, config).PlannedState); !planned.Equal(state) {
				t.Errorf("the next plan is not empty:\n%s\n%s", state, planned)
			}

			// An unrelated change does not send a private key.
			state, diags = s.apply(state, s.config(testWireguardPrivateKeyA, 2, "new"))
			if diags != "" {
				t.Fatal(diags)
			}
			if _, sent := router.sets[1]["private-key"]; sent || router.item["comment"] != "new" {
				t.Errorf("private key sent = %v, comment = %q", sent, router.item["comment"])
			}
			if got := s.publicKey(state); got != testWireguardPublicKeyB {
				t.Errorf("public_key = %s after an unrelated change, want %s", got, testWireguardPublicKeyB)
			}

			// A refused replacement keeps the state, so that the next apply repeats it.
			router.reject = true
			config = s.config(testWireguardPrivateKeyA, 3, "new")
			after, diags := s.apply(state, config)
			if !strings.Contains(diags, "failure: refused") {
				t.Fatalf("diagnostics = %q, want the error of the router", diags)
			}
			if !after.Equal(state) {
				t.Fatalf("the state changed although the router refused the new key:\n%s\n%s", state, after)
			}
			router.reject = false
			if after, diags = s.apply(after, config); diags != "" {
				t.Fatal(diags)
			}
			if got := s.publicKey(after); got != testWireguardPublicKeyA {
				t.Errorf("public_key = %s after the repeated replacement, want %s", got, testWireguardPublicKeyA)
			}
		})
	}
}

func TestAccInterfaceWireguardTest_basic(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/interface/wireguard", "routeros_interface_wireguard"),
				Steps: []resource.TestStep{
					{
						Config: testAccInterfaceWireguardConfig("", 0),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testInterfaceWireguardAddress),
							resource.TestCheckResourceAttr(testInterfaceWireguardAddress, "listen_port", "13231"),
							resource.TestCheckResourceAttrSet(testInterfaceWireguardAddress, "public_key"),
							resource.TestCheckNoResourceAttr(testInterfaceWireguardAddress, "private_key"),
						),
					},
					{
						Config: testAccInterfaceWireguardConfig(testWireguardPrivateKeyA, 1),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testInterfaceWireguardAddress),
							resource.TestCheckResourceAttr(testInterfaceWireguardAddress, "listen_port", "13231"),
							resource.TestCheckResourceAttr(testInterfaceWireguardAddress, "private_key_wo_version", "1"),
							resource.TestCheckResourceAttr(testInterfaceWireguardAddress, "public_key", testWireguardPublicKeyA),
							resource.TestCheckNoResourceAttr(testInterfaceWireguardAddress, "private_key"),
						),
					},
				},
			})

		})
	}
}

func testAccInterfaceWireguardConfig(privateKey string, version int) string {
	extra := ""
	if privateKey != "" {
		extra = fmt.Sprintf("\tprivate_key            = %q\n\tprivate_key_wo_version = %d\n", privateKey, version)
	}
	return providerConfig + fmt.Sprintf(`

resource "routeros_interface_wireguard" "test_wg_interface" {
	name        = "test_wg_interface"
	listen_port = "13231"
%s}

`, extra)
}

// A peer that uses public_key gets the new one in the apply that replaces the private key. The peer is on the other end of
// the tunnel, a second interface. After every step, the test framework checks that the next plan is empty.
func TestAccInterfaceWireguard_keyReplacement(t *testing.T) {
	const peer = "routeros_interface_wireguard_peer.test"
	publicKey := tfjsonpath.New("public_key")

	step := func(private string, version int, comment, wantPublic string, checks ...plancheck.PlanCheck) resource.TestStep {
		return resource.TestStep{
			Config: providerConfig + fmt.Sprintf(`
resource "routeros_interface_wireguard" "test_wg_interface" {
	name                   = "test_wg_interface"
	listen_port            = 13231
	private_key            = %q
	private_key_wo_version = %d
	comment                = %q
}

resource "routeros_interface_wireguard" "remote" {
	name        = "test_wg_remote"
	listen_port = 13232
}

resource "routeros_interface_wireguard_peer" "test" {
	interface       = routeros_interface_wireguard.remote.name
	public_key      = routeros_interface_wireguard.test_wg_interface.public_key
	allowed_address = ["10.99.1.0/24"]
}
`, private, version, comment),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: checks},
			Check: func(s *terraform.State) error {
				for address, path := range map[string]string{
					testInterfaceWireguardAddress: "/interface/wireguard", peer: "/interface/wireguard/peers",
				} {
					var item MikrotikItem
					if err := testCheckResourceExists(address, path, &item)(s); err != nil {
						return err
					}
					if item["public-key"] != wantPublic {
						return fmt.Errorf("%s has the public key %s on the router, want %s", address, item["public-key"], wantPublic)
					}
					if err := resource.TestCheckResourceAttr(address, "public_key", wantPublic)(s); err != nil {
						return err
					}
				}
				return nil
			},
		}
	}

	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/interface/wireguard", "routeros_interface_wireguard"),
				Steps: []resource.TestStep{
					step(testWireguardPrivateKeyA, 1, "one", testWireguardPublicKeyA),
					step(testWireguardPrivateKeyB, 2, "one", testWireguardPublicKeyB,
						plancheck.ExpectUnknownValue(testInterfaceWireguardAddress, publicKey),
						plancheck.ExpectUnknownValue(peer, publicKey)),
					// Without a new version, the other private key is not sent, and the peer does not change.
					step(testWireguardPrivateKeyA, 2, "two", testWireguardPublicKeyB,
						plancheck.ExpectResourceAction(testInterfaceWireguardAddress, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(testInterfaceWireguardAddress, publicKey, knownvalue.StringExact(testWireguardPublicKeyB)),
						plancheck.ExpectResourceAction(peer, plancheck.ResourceActionNoop)),
				},
			})
		})
	}
}
