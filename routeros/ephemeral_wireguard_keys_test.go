package routeros

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

const testWireguardKeysType = "routeros_wireguard_keys"

type testWireguardKeySet struct{ private, public, preshared string }

// testDecodeWireguardKeys reads the number and the key sets out of the result of an opened ephemeral resource.
func testDecodeWireguardKeys(t *testing.T, value tftypes.Value) (int64, []testWireguardKeySet) {
	t.Helper()

	var attrs map[string]tftypes.Value
	var number big.Float
	var list []tftypes.Value
	if err := value.As(&attrs); err != nil {
		t.Fatal(err)
	}
	if err := attrs["number"].As(&number); err != nil {
		t.Fatal(err)
	}
	if err := attrs["keys"].As(&list); err != nil {
		t.Fatal(err)
	}

	sets := make([]testWireguardKeySet, len(list))
	for i, item := range list {
		var key map[string]tftypes.Value
		if err := item.As(&key); err != nil {
			t.Fatal(err)
		}
		for name, target := range map[string]*string{
			"private": &sets[i].private, "public": &sets[i].public, "preshared": &sets[i].preshared,
		} {
			if err := key[name].As(target); err != nil {
				t.Fatalf("keys[%d].%s: %v", i, name, err)
			}
		}
	}

	n, _ := number.Int64()
	return n, sets
}

func testWireguardKeysConfig(t *testing.T, server tfprotov6.ProviderServer, number any) (tftypes.Type, *tfprotov6.DynamicValue) {
	t.Helper()

	s, ok := testProviderSchema(t, server).EphemeralResourceSchemas[testWireguardKeysType]
	if !ok {
		t.Fatalf("the provider does not serve the ephemeral resource %s", testWireguardKeysType)
	}
	objectType := s.ValueType().(tftypes.Object)

	config, err := tfprotov6.NewDynamicValue(objectType, tftypes.NewValue(objectType, map[string]tftypes.Value{
		"number": tftypes.NewValue(tftypes.Number, number),
		"keys":   tftypes.NewValue(objectType.AttributeTypes["keys"], nil),
	}))
	if err != nil {
		t.Fatalf("failed to encode the configuration: %v", err)
	}

	return objectType, &config
}

// The provider is not configured here: generating keys needs no router.
func TestEphemeralWireguardKeysOpen(t *testing.T) {
	testClearProviderEnv(t)
	server := testMuxServer(t, NewProvider())
	seen := map[string]bool{}

	for _, tc := range []struct {
		name   string
		number any
		want   int64
	}{
		{"default", nil, 1},
		{"three", 3, 3},
		{"three more", 3, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			objectType, config := testWireguardKeysConfig(t, server, tc.number)

			resp, err := server.OpenEphemeralResource(context.Background(),
				&tfprotov6.OpenEphemeralResourceRequest{TypeName: testWireguardKeysType, Config: config})
			if err != nil {
				t.Fatalf("OpenEphemeralResource() failed: %v", err)
			}
			if len(resp.Diagnostics) != 0 {
				t.Fatalf("OpenEphemeralResource() returned diagnostics: %+v", resp.Diagnostics)
			}
			if !resp.RenewAt.IsZero() {
				t.Errorf("RenewAt = %v, want none", resp.RenewAt)
			}

			value, err := resp.Result.Unmarshal(objectType)
			if err != nil {
				t.Fatalf("failed to decode the result: %v", err)
			}
			number, sets := testDecodeWireguardKeys(t, value)
			if number != tc.want || int64(len(sets)) != tc.want {
				t.Fatalf("got number %d and %d key sets, want %d", number, len(sets), tc.want)
			}

			for i, set := range sets {
				for _, key := range []string{set.private, set.public, set.preshared} {
					if seen[key] {
						t.Errorf("keys[%d]: a key was generated twice", i)
					}
					seen[key] = true
				}

				raw, err := base64.StdEncoding.DecodeString(set.private)
				if err != nil {
					t.Fatalf("keys[%d].private is not base64: %v", i, err)
				}
				private, err := NewKey(raw)
				if err != nil {
					t.Fatalf("keys[%d].private: %v", i, err)
				}
				if private[0]&7 != 0 || private[31]&192 != 64 {
					t.Errorf("keys[%d].private is not a Curve25519 private key", i)
				}
				if set.public != private.PublicKey().String() {
					t.Errorf("keys[%d].public does not belong to the private key", i)
				}
				if raw, err := base64.StdEncoding.DecodeString(set.preshared); err != nil || len(raw) != KeyLen {
					t.Errorf("keys[%d].preshared has %d bytes, error %v", i, len(raw), err)
				}
			}
		})
	}
}

func TestEphemeralWireguardKeysValidate(t *testing.T) {
	testClearProviderEnv(t)
	server := testMuxServer(t, NewProvider())

	for _, tc := range []struct {
		name    string
		number  any
		wantErr bool
	}{
		{"null", nil, false},
		{"unknown", tftypes.UnknownValue, false},
		{"lowest", 1, false},
		{"highest", 1000, false},
		{"zero", 0, true},
		{"negative", -1, true},
		{"too high", 1001, true},
		{"fraction", 1.5, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, config := testWireguardKeysConfig(t, server, tc.number)

			resp, err := server.ValidateEphemeralResourceConfig(context.Background(),
				&tfprotov6.ValidateEphemeralResourceConfigRequest{TypeName: testWireguardKeysType, Config: config})
			if err != nil {
				t.Fatalf("ValidateEphemeralResourceConfig() failed: %v", err)
			}
			if got := testHasErrorDiagnostic(resp.Diagnostics); got != tc.wantErr {
				t.Fatalf("error = %v, want %v: %+v", got, tc.wantErr, resp.Diagnostics)
			}
			for _, d := range resp.Diagnostics {
				if want := "must be a whole number between 1 and 1000"; !strings.Contains(d.Detail, want) {
					t.Errorf("diagnostic = %q, want it to contain %q", d.Detail, want)
				}
				if want := tftypes.NewAttributePath().WithAttributeName("number"); !d.Attribute.Equal(want) {
					t.Errorf("diagnostic path = %s, want %s", d.Attribute, want)
				}
			}
		})
	}
}

// The names and types have to stay those of the managed resource, so that a configuration can move over.
func TestEphemeralWireguardKeysSchema(t *testing.T) {
	testClearProviderEnv(t)

	resp := testProviderSchema(t, testMuxServer(t, NewProvider()))
	ephemeral, ok := resp.EphemeralResourceSchemas[testWireguardKeysType]
	if !ok {
		t.Fatalf("the provider does not serve the ephemeral resource %s", testWireguardKeysType)
	}
	managed := resp.ResourceSchemas[testWireguardKeysType]

	want := managed.ValueType().(tftypes.Object).AttributeTypes
	maps.DeleteFunc(want, func(name string, _ tftypes.Type) bool { return name == "id" || reMetadataFields.MatchString(name) })
	if got := ephemeral.ValueType(); !got.Equal(tftypes.Object{AttributeTypes: want}) {
		t.Errorf("type = %s, want that of the managed resource without id, %s", got, want)
	}

	sensitive := map[string]bool{}
	for _, attr := range ephemeral.Block.Attributes {
		if attr.NestedType == nil {
			sensitive[attr.Name] = attr.Sensitive
			continue
		}
		for _, nested := range attr.NestedType.Attributes {
			sensitive[attr.Name+"."+nested.Name] = nested.Sensitive
		}
	}
	if want := map[string]bool{
		"number": false, "keys.private": true, "keys.public": false, "keys.preshared": true,
	}; !maps.Equal(sensitive, want) {
		t.Errorf("sensitive attributes = %v, want %v", sensitive, want)
	}

	// The managed resource stays supported.
	if managed.Block.Deprecated {
		t.Error("the managed resource is deprecated")
	}
	for _, attr := range managed.Block.Attributes {
		if attr.Deprecated {
			t.Errorf("the managed resource deprecates %s", attr.Name)
		}
	}
}

// testWireguardKeysRecorder keeps every key set the provider hands to Terraform during an acceptance test, so that the
// plans and states can be searched for the real secrets. It is a plan check and a state check for exactly that.
type testWireguardKeysRecorder struct {
	t    *testing.T
	mu   sync.Mutex
	sets []testWireguardKeySet
}

func (r *testWireguardKeysRecorder) providerFactories() map[string]func() (tfprotov6.ProviderServer, error) {
	return map[string]func() (tfprotov6.ProviderServer, error){
		"routeros": func() (tfprotov6.ProviderServer, error) {
			server, err := testAccProtoV6ProviderFactories["routeros"]()
			return &testWireguardKeysServer{ProviderServer: server, recorder: r}, err
		},
	}
}

type testWireguardKeysServer struct {
	tfprotov6.ProviderServer
	recorder *testWireguardKeysRecorder
}

func (s *testWireguardKeysServer) OpenEphemeralResource(ctx context.Context, req *tfprotov6.OpenEphemeralResourceRequest) (*tfprotov6.OpenEphemeralResourceResponse, error) {
	resp, err := s.ProviderServer.OpenEphemeralResource(ctx, req)
	if err != nil || testHasErrorDiagnostic(resp.Diagnostics) {
		return resp, err
	}

	schemas, err := s.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		return nil, err
	}
	value, err := resp.Result.Unmarshal(schemas.EphemeralResourceSchemas[req.TypeName].ValueType())
	if err != nil {
		return nil, err
	}

	s.recorder.mu.Lock()
	defer s.recorder.mu.Unlock()
	_, sets := testDecodeWireguardKeys(s.recorder.t, value)
	s.recorder.sets = append(s.recorder.sets, sets...)

	return resp, nil
}

func (r *testWireguardKeysRecorder) recorded() []testWireguardKeySet {
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]testWireguardKeySet(nil), r.sets...)
}

func (r *testWireguardKeysRecorder) checkNoSecret(artifact any) error {
	raw, err := json.Marshal(artifact)
	if err != nil {
		return err
	}

	sets := r.recorded()
	if len(sets) == 0 {
		return errors.New("no key set was generated, there is nothing to search for")
	}
	for _, set := range sets {
		if strings.Contains(string(raw), set.private) || strings.Contains(string(raw), set.preshared) {
			return errors.New("found a generated private or preshared key")
		}
	}

	return nil
}

func (r *testWireguardKeysRecorder) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	resp.Error = r.checkNoSecret(req.Plan)
}

func (r *testWireguardKeysRecorder) CheckState(_ context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	resp.Error = r.checkNoSecret(req.State)
}

func (r *testWireguardKeysRecorder) planChecks() resource.ConfigPlanChecks {
	checks := []plancheck.PlanCheck{r}
	return resource.ConfigPlanChecks{PreApply: checks, PostApplyPreRefresh: checks, PostApplyPostRefresh: checks}
}

// The search has to find a key that is there, or the acceptance tests below prove nothing.
func TestWireguardKeysRecorderFindsSecrets(t *testing.T) {
	r := &testWireguardKeysRecorder{t: t}
	if r.checkNoSecret("anything") == nil {
		t.Error("accepted an artifact without any recorded key")
	}

	r.sets = []testWireguardKeySet{{private: "a+b/c=", public: "public", preshared: "d+e/f="}}
	for _, value := range []string{"a+b/c=", "d+e/f="} {
		if r.checkNoSecret(map[string]any{"nested": []string{"x " + value}}) == nil {
			t.Errorf("did not find %q", value)
		}
	}
	if err := r.checkNoSecret("public"); err != nil {
		t.Errorf("rejected a public key: %v", err)
	}
}

func TestAccEphemeralWireguardKeys_basic(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			recorder := &testWireguardKeysRecorder{t: t}
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_10_0)},
				ProtoV6ProviderFactories: recorder.providerFactories(),
				Steps: []resource.TestStep{
					{
						Config: providerConfig + `
ephemeral "routeros_wireguard_keys" "test" {
  number = 2
}

output "test" {
  value     = ephemeralasnull(ephemeral.routeros_wireguard_keys.test.keys)
  sensitive = true
}
`,
						ConfigPlanChecks:  recorder.planChecks(),
						ConfigStateChecks: []statecheck.StateCheck{recorder},
					},
				},
			})
		})
	}
}

// The documented flow, with both ends of the tunnel on one router. Write-only arguments need Terraform 1.11.
func TestAccEphemeralWireguardKeys_tunnel(t *testing.T) {
	const left, right = "routeros_interface_wireguard.left", "routeros_interface_wireguard.right"
	const leftPeer, rightPeer = "routeros_interface_wireguard_peer.left", "routeros_interface_wireguard_peer.right"

	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			recorder := &testWireguardKeysRecorder{t: t}
			var publicKey, presharedKey string

			// The interfaces use generated keys, and publicKey follows the one on the left. The state has the public keys of
			// the router right after the apply, without a refresh.
			checkInterfaces := func(rotated bool) resource.TestCheckFunc {
				return func(s *terraform.State) error {
					public := map[string]bool{}
					for _, set := range recorder.recorded() {
						public[set.public] = true
					}
					var interfaces [2]MikrotikItem
					for i, address := range []string{left, right} {
						if err := testCheckResourceExists(address, "/interface/wireguard", &interfaces[i])(s); err != nil {
							return err
						}
						if !public[interfaces[i]["public-key"]] {
							return fmt.Errorf("the public key of %s belongs to no generated private key", address)
						}
						if err := resource.TestCheckResourceAttr(address, "public_key", interfaces[i]["public-key"])(s); err != nil {
							return err
						}
					}

					previous := publicKey
					publicKey = interfaces[0]["public-key"]
					if (publicKey != previous) != rotated {
						return fmt.Errorf("private key replaced = %v, want %v", !rotated, rotated)
					}
					return nil
				}
			}
			// Both peers got the same generated preshared key.
			checkPeers := func(rotated bool) resource.TestCheckFunc {
				return func(s *terraform.State) error {
					var peers [2]MikrotikItem
					for i, address := range []string{leftPeer, rightPeer} {
						if err := testCheckResourceExists(address, "/interface/wireguard/peers", &peers[i])(s); err != nil {
							return err
						}
					}

					previous := presharedKey
					presharedKey = peers[0]["preshared-key"]
					if presharedKey != peers[1]["preshared-key"] {
						return errors.New("the peers have different preshared keys")
					}
					generated := false
					for _, set := range recorder.recorded() {
						generated = generated || set.preshared == presharedKey
					}
					if !generated {
						return errors.New("the preshared key of the peers was not generated by the ephemeral resource")
					}
					if (presharedKey != previous) != rotated {
						return fmt.Errorf("preshared key replaced = %v, want %v", !rotated, rotated)
					}
					return nil
				}
			}
			checkPublicKeys := resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttrPair(leftPeer, "public_key", right, "public_key"),
				resource.TestCheckResourceAttrPair(rightPeer, "public_key", left, "public_key"),
			)

			step := func(privateVersion, presharedVersion int, comment string, checks ...resource.TestCheckFunc) resource.TestStep {
				return resource.TestStep{
					Config:            testAccEphemeralWireguardKeysTunnelConfig(privateVersion, presharedVersion, comment),
					Check:             resource.ComposeTestCheckFunc(checks...),
					ConfigPlanChecks:  recorder.planChecks(),
					ConfigStateChecks: []statecheck.StateCheck{recorder},
				}
			}

			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
				ProtoV6ProviderFactories: recorder.providerFactories(),
				CheckDestroy:             testCheckResourceDestroy("/interface/wireguard", "routeros_interface_wireguard"),
				Steps: []resource.TestStep{
					step(1, 1, "", checkInterfaces(true), checkPeers(true), checkPublicKeys),
					// An unrelated change does not send the keys generated for this run.
					step(1, 1, "changed", checkInterfaces(false), checkPeers(false), checkPublicKeys),
					// The peers get the new public keys in the apply that replaces the private keys. After every step, the test
					// framework checks that the next plan is empty.
					step(2, 1, "changed", checkInterfaces(true), checkPeers(false), checkPublicKeys),
					step(2, 2, "changed", checkInterfaces(false), checkPeers(true), checkPublicKeys),
					step(3, 3, "changed", checkInterfaces(true), checkPeers(true), checkPublicKeys),
				},
			})
		})
	}
}

func testAccEphemeralWireguardKeysTunnelConfig(privateVersion, presharedVersion int, comment string) string {
	return providerConfig + fmt.Sprintf(`
ephemeral "routeros_wireguard_keys" "test" {
  number = 2
}

resource "routeros_interface_wireguard" "left" {
  name                   = "test_wg_ephemeral_left"
  comment                = %[3]q
  listen_port            = 13241
  private_key            = ephemeral.routeros_wireguard_keys.test.keys[0].private
  private_key_wo_version = %[1]d
}

resource "routeros_interface_wireguard" "right" {
  name                   = "test_wg_ephemeral_right"
  comment                = %[3]q
  listen_port            = 13242
  private_key            = ephemeral.routeros_wireguard_keys.test.keys[1].private
  private_key_wo_version = %[1]d
}

resource "routeros_interface_wireguard_peer" "left" {
  interface                = routeros_interface_wireguard.left.name
  comment                  = %[3]q
  public_key               = routeros_interface_wireguard.right.public_key
  allowed_address          = ["10.99.0.2/32"]
  preshared_key            = ephemeral.routeros_wireguard_keys.test.keys[0].preshared
  preshared_key_wo_version = %[2]d
}

resource "routeros_interface_wireguard_peer" "right" {
  interface                = routeros_interface_wireguard.right.name
  comment                  = %[3]q
  public_key               = routeros_interface_wireguard.left.public_key
  allowed_address          = ["10.99.0.1/32"]
  preshared_key            = ephemeral.routeros_wireguard_keys.test.keys[0].preshared
  preshared_key_wo_version = %[2]d
}
`, privateVersion, presharedVersion, comment)
}
