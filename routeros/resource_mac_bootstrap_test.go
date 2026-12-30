// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package routeros

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/macboot"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

func TestResourceMacBootstrapSchemaAndMeta(t *testing.T) {
	p := Provider()
	if err := providerOnSDK(p).InternalValidate(); err != nil {
		t.Fatalf("Provider().InternalValidate() failed: %v", err)
	}
	res, ok := p.ResourcesMap["routeros_mac_bootstrap"]
	if !ok {
		t.Fatalf("routeros_mac_bootstrap not registered in ResourcesMap")
	}
	checkResourceSchema(res.Schema, t)
	if !res.Schema["password"].WriteOnly || !res.Schema["password"].Sensitive {
		t.Fatalf("password must be WriteOnly and Sensitive")
	}
}

func TestResourceMacBootstrapRejectsWithoutAllowInsecureL2(t *testing.T) {
	res := ResourceMacBootstrap()
	diff, err := onSDK(res).Diff(
		context.Background(),
		nil,
		terraform.NewResourceConfigRaw(map[string]interface{}{
			"interface":         "macbootbr0",
			"mac_address":       "54:05:AB:01:02:03",
			"address":           "172.30.99.2/24",
			"target_interface":  "ether2",
			"username":          "admin",
			"allow_insecure_l2": false,
		}),
		&unconfiguredClient{},
	)
	if err == nil {
		t.Fatalf("expected CustomizeDiff error when allow_insecure_l2=false, got diff=%+v", diff)
	}
	if !strings.Contains(err.Error(), "allow_insecure_l2") {
		t.Fatalf("expected allow_insecure_l2 in error, got %v", err)
	}

	d := schema.TestResourceDataRaw(t, res.Schema, map[string]interface{}{
		"interface":         "macbootbr0",
		"mac_address":       "54:05:AB:01:02:03",
		"address":           "172.30.99.2/24",
		"target_interface":  "ether2",
		"username":          "admin",
		"allow_insecure_l2": false,
		"timeout":           "30s",
	})
	diags := res.CreateContext(context.Background(), d, &unconfiguredClient{})
	if !diags.HasError() {
		t.Fatalf("expected CreateContext error when allow_insecure_l2=false")
	}
}

// stubMacBootstrap replaces the bootstrap and returns the configurations it was called with.
func stubMacBootstrap(t *testing.T, result macboot.BootstrapResult, err error) *[]macboot.BootstrapConfig {
	t.Helper()
	calls := &[]macboot.BootstrapConfig{}
	original := macBootstrapFunc
	t.Cleanup(func() { macBootstrapFunc = original })
	macBootstrapFunc = func(_ context.Context, cfg macboot.BootstrapConfig) (macboot.BootstrapResult, error) {
		*calls = append(*calls, cfg)
		return result, err
	}
	return calls
}

func TestResourceMacBootstrapCreateWriteOnlyAndWarnings(t *testing.T) {
	res := ResourceMacBootstrap()
	fp := strings.Repeat("ab", 32)
	calls := stubMacBootstrap(t, macboot.BootstrapResult{
		TLSFingerprint:  fp,
		Address:         "172.30.99.2/24",
		RouterAddress:   "172.30.99.2",
		Identity:        "MikroTik",
		RouterOSVersion: "7.25.2 (stable)",
	}, nil)

	vals := map[string]cty.Value{}
	for name, aType := range res.ImpliedType().AttributeTypes() {
		vals[name] = cty.NullVal(aType)
	}
	vals["interface"] = cty.StringVal("macbootbr0")
	vals["mac_address"] = cty.StringVal("54:05:ab:01:02:03")
	vals["address"] = cty.StringVal("172.30.99.2/24")
	vals["target_interface"] = cty.StringVal("ether2")
	vals["username"] = cty.StringVal("admin")
	vals["password"] = cty.StringVal("write-only-secret")
	vals["password_wo_version"] = cty.NumberIntVal(1)
	vals["allow_insecure_l2"] = cty.True
	vals["certificate_name"] = cty.StringVal("macboot-tls")
	vals["enable_api_ssl"] = cty.False
	vals["timeout"] = cty.StringVal("30s")

	d := dataOnSDK(res, &terraform.InstanceState{
		RawConfig: cty.ObjectVal(vals),
		Attributes: map[string]string{
			"interface":           "macbootbr0",
			"mac_address":         "54:05:ab:01:02:03",
			"address":             "172.30.99.2/24",
			"target_interface":    "ether2",
			"username":            "admin",
			"password_wo_version": "1",
			"allow_insecure_l2":   "true",
			"certificate_name":    "macboot-tls",
			"enable_api_ssl":      "false",
			"timeout":             "30s",
		},
	})

	diags := res.CreateContext(context.Background(), d, &unconfiguredClient{})
	if diags.HasError() {
		t.Fatalf("unexpected CreateContext error: %+v", diags)
	}
	if len(*calls) != 1 || (*calls)[0].Password != "write-only-secret" {
		t.Fatalf("Bootstrap did not receive the password value; got %+v", *calls)
	}
	if d.Get("password").(string) != "" {
		t.Fatalf("password must remain empty in ResourceData state")
	}
	if d.Get("tls_fingerprint").(string) != fp || d.Get("router_address").(string) != "172.30.99.2" {
		t.Fatalf("unexpected outputs: fp=%q addr=%q", d.Get("tls_fingerprint"), d.Get("router_address"))
	}
	if want := "54:05:AB:01:02:03/172.30.99.2"; d.Id() != want {
		t.Fatalf("Id = %q, want %q", d.Id(), want)
	}

	var warnCount int
	var sawCleartextWarn, sawTOFUWarn bool
	for _, dg := range diags {
		if dg.Severity == diag.Warning {
			warnCount++
			msg := dg.Summary + " " + dg.Detail
			if strings.Contains(msg, "cleartext") {
				sawCleartextWarn = true
			}
			if strings.Contains(msg, "Rotate the router admin password") {
				sawTOFUWarn = true
			}
		}
	}
	if warnCount < 2 || !sawCleartextWarn || !sawTOFUWarn {
		t.Fatalf("expected cleartext + TOFU warnings, got %+v", diags)
	}

	// Read and Delete must be no-op on L2.
	if rDiags := res.ReadContext(context.Background(), d, &unconfiguredClient{}); rDiags.HasError() {
		t.Fatalf("ReadContext failed: %+v", rDiags)
	}
	if dDiags := res.DeleteContext(context.Background(), d, &unconfiguredClient{}); dDiags.HasError() {
		t.Fatalf("DeleteContext failed: %+v", dDiags)
	}
	if d.Id() != "" {
		t.Fatalf("expected empty Id after DeleteContext, got %q", d.Id())
	}
	if len(*calls) != 1 {
		t.Fatalf("Read or Delete started a bootstrap")
	}
}

func TestResourceMacBootstrapFailedCreateLeavesNoState(t *testing.T) {
	stubMacBootstrap(t, macboot.BootstrapResult{TLSFingerprint: strings.Repeat("ab", 32)}, errors.New("the router did not answer"))
	d := schema.TestResourceDataRaw(t, ResourceMacBootstrap().Schema, map[string]interface{}{
		"interface": "eth0", "mac_address": "54:05:AB:01:02:03", "address": "172.30.99.2/24", "target_interface": "ether2",
		"username": "admin", "allow_insecure_l2": true,
	})
	diags := resourceMacBootstrapCreate(context.Background(), d, nil)
	if !diags.HasError() || d.Id() != "" || d.Get("tls_fingerprint") != "" {
		t.Fatalf("diagnostics = %+v, id = %q, tls_fingerprint = %q, want an error and no state", diags, d.Id(), d.Get("tls_fingerprint"))
	}
}

func testMacBootstrapConfig(changes map[string]any) map[string]any {
	config := map[string]any{
		"interface": "eth0", "mac_address": "54:05:AB:01:02:03", "address": "172.30.99.2/24", "target_interface": "ether2",
		"username": "admin", "allow_insecure_l2": true,
	}
	maps.Copy(config, changes)
	return config
}

func TestResourceMacBootstrapValidation(t *testing.T) {
	server := testMuxServer(t, NewProvider())
	s := testProviderSchema(t, server).ResourceSchemas["routeros_mac_bootstrap"]

	for _, tc := range []struct {
		name    string
		changes map[string]any
		errText string
		warns   []string
	}{
		{"without a fingerprint", nil, "", []string{"cleartext", "Rotate the router admin password only after that"}},
		{"with a fingerprint", map[string]any{"expected_tls_fingerprint": strings.Repeat("AB", 32)}, "", []string{"cleartext"}},
		{"with a password", map[string]any{"password": "x", "password_wo_version": 1, "expected_tls_fingerprint": strings.Repeat("ab", 32)}, "", []string{"cleartext"}},
		{"unknown opt-in", map[string]any{"allow_insecure_l2": tftypes.UnknownValue}, "", nil},
		{"no opt-in", map[string]any{"allow_insecure_l2": false}, "allow_insecure_l2", nil},
		{"mac_address", map[string]any{"mac_address": "54:05:AB:01:02"}, "mac_address", nil},
		{"address without a prefix", map[string]any{"address": "172.30.99.2"}, "address", nil},
		{"network address", map[string]any{"address": "172.30.99.0/24"}, "address", nil},
		{"target_interface", map[string]any{"target_interface": "ether2\r/system/reboot"}, "target_interface", nil},
		{"empty target_interface", map[string]any{"target_interface": " "}, "target_interface", nil},
		{"certificate_name", map[string]any{"certificate_name": "*1"}, "certificate_name", nil},
		{"fingerprint", map[string]any{"expected_tls_fingerprint": "abcd"}, "expected_tls_fingerprint", nil},
		{"empty fingerprint", map[string]any{"expected_tls_fingerprint": ""}, "expected_tls_fingerprint", nil},
		{"timeout", map[string]any{"timeout": "0s"}, "timeout", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config, _ := testDynamicObject(t, s, testMacBootstrapConfig(tc.changes))
			resp, err := server.ValidateResourceConfig(context.Background(), &tfprotov6.ValidateResourceConfigRequest{
				TypeName: "routeros_mac_bootstrap", Config: &config,
				ClientCapabilities: &tfprotov6.ValidateResourceConfigClientCapabilities{WriteOnlyAttributesAllowed: true},
			})
			if err != nil {
				t.Fatal(err)
			}
			text := testDiagnosticText(resp.Diagnostics)
			if tc.errText != "" {
				if !testHasErrorDiagnostic(resp.Diagnostics) || !strings.Contains(text, tc.errText) {
					t.Errorf("diagnostics = %q, want an error about %s", text, tc.errText)
				}
				return
			}
			if testHasErrorDiagnostic(resp.Diagnostics) || len(resp.Diagnostics) != len(tc.warns) {
				t.Fatalf("diagnostics = %q, want %d warnings", text, len(tc.warns))
			}
			for _, warning := range tc.warns {
				if !strings.Contains(text, warning) {
					t.Errorf("diagnostics = %q, want a warning with %q", text, warning)
				}
			}
		})
	}
}

// Another bootstrap needs layer 2 and the password, which a finished stage 1 no longer has.
func TestResourceMacBootstrapChanges(t *testing.T) {
	testClearProviderEnv(t)
	calls := stubMacBootstrap(t, macboot.BootstrapResult{}, errors.New("a bootstrap was started"))
	server := testMuxServer(t, NewProvider())
	if diags := testConfigureServer(t, server, nil); len(diags) != 0 {
		t.Fatalf("ConfigureProvider() returned diagnostics: %+v", diags[0])
	}
	s := testProviderSchema(t, server).ResourceSchemas["routeros_mac_bootstrap"]
	fp := strings.Repeat("ab", 32)

	defaults := map[string]any{
		"___id___": int(Name), "___path___": localResourcePath,
		"certificate_name": "macboot-tls", "enable_api_ssl": false, "timeout": "1m0s",
	}
	for _, tc := range []struct {
		name    string
		changes map[string]any
		replace bool
	}{
		{"nothing", nil, false},
		{"case of mac_address", map[string]any{"mac_address": "54-05-ab-01-02-03"}, false},
		{"interface", map[string]any{"interface": "en7"}, false},
		{"username", map[string]any{"username": "other"}, false},
		{"timeout", map[string]any{"timeout": "90s"}, false},
		{"the known fingerprint", map[string]any{"expected_tls_fingerprint": "sha256:" + strings.ToUpper(fp)}, false},
		{"another fingerprint", map[string]any{"expected_tls_fingerprint": strings.Repeat("cd", 32)}, true},
		{"mac_address", map[string]any{"mac_address": "54:05:AB:01:02:04"}, true},
		{"address", map[string]any{"address": "172.30.99.3/24"}, true},
		{"target_interface", map[string]any{"target_interface": "ether3"}, true},
		{"certificate_name", map[string]any{"certificate_name": "other"}, true},
		{"enable_api_ssl", map[string]any{"enable_api_ssl": true}, true},
		{"password_wo_version", map[string]any{"password_wo_version": 2}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			computed := map[string]any{
				"id": "54:05:AB:01:02:03/172.30.99.2", "tls_fingerprint": fp, "router_address": "172.30.99.2",
				"identity": "MikroTik", "routeros_version": "7.25.3 (stable)",
			}
			state := testMacBootstrapConfig(defaults)
			maps.Copy(state, computed)
			proposed := maps.Clone(state)
			maps.Copy(proposed, tc.changes)

			prior, _ := testDynamicObject(t, s, state)
			next, _ := testDynamicObject(t, s, proposed)
			config, _ := testDynamicObject(t, s, testMacBootstrapConfig(tc.changes))
			plan, err := server.PlanResourceChange(context.Background(), &tfprotov6.PlanResourceChangeRequest{
				TypeName: "routeros_mac_bootstrap", PriorState: &prior, ProposedNewState: &next, Config: &config,
			})
			if err != nil {
				t.Fatal(err)
			}
			if testHasErrorDiagnostic(plan.Diagnostics) {
				t.Fatalf("plan failed: %s", testDiagnosticText(plan.Diagnostics))
			}
			if replace := len(plan.RequiresReplace) != 0; replace != tc.replace {
				t.Fatalf("RequiresReplace = %v, want a replacement: %v", plan.RequiresReplace, tc.replace)
			}
			if tc.replace {
				return
			}

			apply, err := server.ApplyResourceChange(context.Background(), &tfprotov6.ApplyResourceChangeRequest{
				TypeName: "routeros_mac_bootstrap", PriorState: &prior, PlannedState: plan.PlannedState, Config: &config, PlannedPrivate: plan.PlannedPrivate,
			})
			if err != nil {
				t.Fatal(err)
			}
			if testHasErrorDiagnostic(apply.Diagnostics) {
				t.Fatalf("apply failed: %s", testDiagnosticText(apply.Diagnostics))
			}
			value, err := apply.NewState.Unmarshal(s.ValueType())
			if err != nil {
				t.Fatal(err)
			}
			attrs := map[string]tftypes.Value{}
			if err := value.As(&attrs); err != nil {
				t.Fatal(err)
			}
			for name, want := range computed {
				var got string
				if err := attrs[name].As(&got); err != nil || got != want {
					t.Errorf("%s = %q, %v after the update, want %q", name, got, err, want)
				}
			}
		})
	}
	if len(*calls) != 0 {
		t.Errorf("an update started %d bootstraps", len(*calls))
	}
}

func TestResourceMacBootstrapUpdateChecksTheFingerprint(t *testing.T) {
	d := dataOnSDK(ResourceMacBootstrap(), &terraform.InstanceState{ID: "x", Attributes: map[string]string{
		"tls_fingerprint": strings.Repeat("ab", 32), "expected_tls_fingerprint": strings.Repeat("cd", 32),
	}})
	if diags := resourceMacBootstrapUpdate(context.Background(), d, nil); !diags.HasError() {
		t.Error("an update stored an expected fingerprint that the router does not have")
	}
}

// testAccL2PreCheck returns the local interface that shares a segment with the test router.
func testAccL2PreCheck(t *testing.T) string {
	t.Helper()
	if os.Getenv("TF_ACC") == "" || os.Getenv("ROS_L2_INTERFACE") == "" {
		t.Skip("layer-2 acceptance test: set TF_ACC and ROS_L2_INTERFACE to run it")
	}
	return os.Getenv("ROS_L2_INTERFACE")
}

func testAccL2Env(t *testing.T, name string) string {
	t.Helper()
	value := os.Getenv(name)
	if value == "" {
		t.Fatalf("%s must be set for the layer-2 tests", name)
	}
	return value
}

func TestAccMacBootstrap(t *testing.T) {
	iface := testAccL2PreCheck(t)
	mac, address, target := testAccL2Env(t, "ROS_L2_MAC"), testAccL2Env(t, "ROS_L2_ADDRESS"), testAccL2Env(t, "ROS_L2_TARGET_INTERFACE")
	host, _, _ := strings.Cut(address, "/")
	variables := config.Variables{"password": config.StringVariable(os.Getenv("ROS_PASSWORD"))}
	// Stage 1 must work without a configured provider.
	testClearProviderEnv(t)

	stage1 := fmt.Sprintf(`
provider "routeros" {}

variable "password" {
  type      = string
  sensitive = true
}

resource "routeros_mac_bootstrap" "test" {
  interface           = %q
  mac_address         = %q
  address             = %q
  target_interface    = %q
  username            = "admin"
  password            = var.password
  password_wo_version = 1
  allow_insecure_l2   = true
  enable_api_ssl      = true
}
`, iface, mac, address, target)

	var fingerprint string
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:          stage1,
				ConfigVariables: variables,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("routeros_mac_bootstrap.test", "router_address", host),
					resource.TestCheckNoResourceAttr("routeros_mac_bootstrap.test", "password"),
					resource.TestCheckResourceAttrWith("routeros_mac_bootstrap.test", "tls_fingerprint", func(value string) error {
						fingerprint = value
						return nil
					}),
				),
			},
			{Config: stage1, ConfigVariables: variables, PlanOnly: true},
		},
	})
	if t.Failed() {
		return
	}

	for _, scheme := range []string{"https", "apis"} {
		t.Run(scheme, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{{
					Config: fmt.Sprintf(`
variable "password" {
  type      = string
  sensitive = true
}

provider "routeros" {
  hosturl         = "%s://%s"
  username        = "admin"
  password        = var.password
  tls_fingerprint = %q
}

data "routeros_system_resource" "test" {}
`, scheme, host, fingerprint),
					ConfigVariables: variables,
					Check:           resource.TestCheckResourceAttrSet("data.routeros_system_resource.test", "version"),
				}},
			})
		})
	}
}

func TestMacBootstrapReplacementAttributes(t *testing.T) {
	var got []string
	for name, s := range ResourceMacBootstrap().Schema {
		if s.ForceNew && !strings.HasPrefix(name, "___") {
			got = append(got, name)
		}
	}
	slices.Sort(got)
	want := []string{"address", "certificate_name", "enable_api_ssl", "mac_address", "password_wo_version", "target_interface"}
	if !slices.Equal(got, want) {
		t.Errorf("attributes that force a replacement = %v, want %v", got, want)
	}
}

// The example is for a router without the default configuration. Its MAC-WinBox list is "all".
func TestMacBootstrapStage2ExampleAcknowledgesTheLockout(t *testing.T) {
	example, err := os.ReadFile("../examples/guides/l2_mac_bootstrap/stage2_lockdown.tf")
	if err != nil {
		t.Fatal(err)
	}
	ack := regexp.MustCompile(`lockout_ack += "([^"]*)"`).FindSubmatch(example)
	if ack == nil {
		t.Fatal("the example has no lockout_ack")
	}
	router := &lockoutMockClient{readItem: MikrotikItem{"allowed-interface-list": "all"}}
	if err := checkMacWinboxLockout(context.Background(), false, "", "none", string(ack[1]), router); err != nil {
		t.Error(err)
	}
}
