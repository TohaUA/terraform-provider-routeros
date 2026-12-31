package routeros

import (
	"maps"
	"regexp"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// Up to v2.23.0 these attributes were numbers and a boolean. Terraform hands a saved state to the SDK as JSON, and the SDK
// writes such a value as text, so no state upgrader is needed. A higher SchemaVersion would only stop v2.23.0 from
// reading any state of these resources again.
func TestValueTypesUpgradeState(t *testing.T) {
	const absent = "absent"
	hotspotUser := func(settings unsetConfig) unsetConfig {
		config := unsetConfig{"name": cty.StringVal("test")}
		maps.Copy(config, settings)
		return config
	}
	text := func(name, value string) unsetConfig { return hotspotUser(unsetConfig{name: cty.StringVal(value)}) }
	l2tpClient := unsetConfig{"name": cty.StringVal("test"), "connect_to": cty.StringVal("127.0.0.1")}
	certificate := unsetConfig{"name": cty.StringVal("test"), "common_name": cty.StringVal("test")}
	const user, client, cert = "routeros_ip_hotspot_user", "routeros_interface_l2tp_client", "routeros_system_certificate"

	for _, test := range []struct {
		name, typeName, attribute string
		saved                     any    // what v2.23.0 left in the state
		upgraded                  string // empty: null
		router, refreshed         string // what RouterOS prints, and what the state then has
		config                    unsetConfig
	}{
		{"time", user, "limit_uptime", 3600, "3600", "1h", "1h", text("limit_uptime", "3600")},
		{"time as text", user, "limit_uptime", 3600, "3600", "1h", "1h", text("limit_uptime", "1h")},
		{"time as clock", user, "limit_uptime", 3600, "3600", "1h", "1h", text("limit_uptime", "01:00:00")},
		{"longest time", user, "limit_uptime", 4294967295, "4294967295", "7101w3d6h28m15s", "7101w3d6h28m15s", text("limit_uptime", "4294967295")},
		{"no limit", user, "limit_uptime", 0, "0", "", "0", text("limit_uptime", "0")}, // not printed
		{"time null", user, "limit_uptime", nil, "", "", "", hotspotUser(nil)},
		{"time absent", user, "limit_uptime", absent, "", "", "", hotspotUser(nil)},
		{"time of the router", user, "limit_uptime", nil, "", "1h", "1h", hotspotUser(nil)},
		{"MAC", user, "mac_address", 112233445566, "112233445566", "11:22:33:44:55:66", "11:22:33:44:55:66", text("mac_address", "112233445566")},
		{"MAC null", user, "mac_address", nil, "", "", "", hotspotUser(nil)},
		{"MAC absent", user, "mac_address", absent, "", "", "", hotspotUser(nil)},
		{"MAC of the router", user, "mac_address", nil, "", "11:22:33:44:55:AA", "11:22:33:44:55:AA", hotspotUser(nil)},
		{"address", user, "address", 5, "5", "", "5", text("address", "5")},
		{"address null", user, "address", nil, "", "", "", hotspotUser(nil)},
		{"address absent", user, "address", absent, "", "", "", hotspotUser(nil)},
		{"address of the router", user, "address", nil, "", "192.168.1.5", "192.168.1.5", hotspotUser(nil)},
		{"cookie", client, "l2tpv3_cookie_length", 0, "0", "0", "0", l2tpClient},
		{"cookie of the router", client, "l2tpv3_cookie_length", 0, "0", "4-bytes", "4-bytes", l2tpClient},
		{"cookie null", client, "l2tpv3_cookie_length", nil, "", "", "", l2tpClient},
		{"cookie absent", client, "l2tpv3_cookie_length", absent, "", "", "", l2tpClient},
		{"digest", cert, "digest_algorithm", false, "false", "sha256", "sha256", certificate},
		{"digest true", cert, "digest_algorithm", true, "true", "sha256", "sha256", certificate},
		{"digest null", cert, "digest_algorithm", nil, "", "sha256", "sha256", certificate},
		{"digest absent", cert, "digest_algorithm", absent, "", "", "", certificate},
	} {
		t.Run(test.name, func(t *testing.T) {
			row := MikrotikItem{".id": "*1", "name": "test"}
			state := map[string]any{"id": "*1", "name": "test"}
			for name, value := range test.config {
				if name != test.attribute {
					row[SnakeToKebab(name)], state[name] = value.AsString(), value.AsString()
				}
			}
			if test.router != "" {
				row[SnakeToKebab(test.attribute)] = test.router
			}
			if test.saved != absent {
				state[test.attribute] = test.saved
			}
			forEachResetTransport(t, test.typeName, ExtraParams{}, row, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
				if core.resource.SchemaVersion != 0 {
					t.Errorf("SchemaVersion = %d", core.resource.SchemaVersion)
				}
				want := func(when, value string) {
					t.Helper()
					wanted := cty.NullVal(cty.String)
					if value != "" {
						wanted = cty.StringVal(value)
					}
					if got := core.state.GetAttr(test.attribute); !got.RawEquals(wanted) {
						t.Errorf("%s: %s = %#v, want %#v", when, test.attribute, got, wanted)
					}
					core.wantEmptyPlan(test.config)
				}

				core.upgradeState(state)
				want("after the upgrade", test.upgraded)
				core.read()
				want("after the refresh", test.refreshed)
			})
		})
	}
}

// RouterOS takes a time and a MAC address in many forms and prints one.
func TestHotspotUserSpellings(t *testing.T) {
	forEachResetTransport(t, "routeros_ip_hotspot_user", ExtraParams{}, MikrotikItem{
		".id": "*1", "name": "test", "limit-uptime": "1h", "mac-address": "11:22:33:44:55:AA", "address": "192.168.1.5",
	}, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
		core.upgradeState(map[string]any{"id": "*1", "name": "test"})
		core.read()
		config := func(name, value string) unsetConfig {
			return unsetConfig{"name": cty.StringVal("test"), name: cty.StringVal(value)}
		}
		for name, values := range map[string]struct{ same, other []string }{
			"limit_uptime": {[]string{"1h", "60m", "3600", "01:00:00"}, []string{"2h", "3601", "0s"}},
			"mac_address": {
				[]string{"11:22:33:44:55:AA", "11:22:33:44:55:aa", "11-22-33-44-55-aa", "1122.3344.55aa", "1122334455aa"},
				[]string{"11:22:33:44:55:AB", "00:00:00:00:00:00"},
			},
			"address": {[]string{"192.168.1.5"}, []string{"192.168.1.6", "0.0.0.0"}},
		} {
			for _, value := range values.same {
				core.wantEmptyPlan(config(name, value))
			}
			for _, value := range values.other {
				if planned, _ := core.plan(config(name, value)); planned.RawEquals(core.state) {
					t.Errorf("%s = %q plans nothing", name, value)
				}
			}
		}
	})
}

// valueTypesRelease is the last release where these attributes were numbers and a boolean. Terraform installs it from the
// registry.
var valueTypesRelease = map[string]resource.ExternalProvider{
	"routeros": {Source: "TohaUA/routeros", VersionConstraint: "2.23.0"},
}

// testAccUpgrade runs the first steps with the released provider and the last one with the provider under test, which has
// to plan nothing.
func testAccUpgrade(t *testing.T, path, typeName string, steps ...resource.TestStep) {
	// The state names TohaUA/routeros, so the provider under test has to run under the same address.
	t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "TohaUA")
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			last := len(steps) - 1
			steps := append([]resource.TestStep{}, steps...)
			for i := range steps[:last] {
				steps[i].ExternalProviders = valueTypesRelease
			}
			steps[last].ProtoV6ProviderFactories = testAccProtoV6ProviderFactories
			steps[last].ConfigPlanChecks = resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			}
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				CheckDestroy: testCheckResourceDestroy(path, typeName),
				Steps:        steps,
			})
		})
	}
}

func TestAccValueTypesUpgrade_certificate(t *testing.T) {
	const name = "routeros_system_certificate.test"
	config := providerConfig + `
resource "routeros_system_certificate" "test" {
  name        = "value-types"
  common_name = "value-types"
  key_usage   = ["key-cert-sign", "crl-sign"]
  sign {}
}
`
	testAccUpgrade(t, "/certificate", "routeros_system_certificate",
		// Only the released provider reports false.
		resource.TestStep{Config: config, Check: resource.TestCheckResourceAttr(name, "digest_algorithm", "false")},
		resource.TestStep{Config: config, Check: resource.TestCheckResourceAttr(name, "digest_algorithm", "sha256")},
	)
}

// RouterOS prints the cookie length of a client with L2TPv3 only.
func TestAccValueTypesUpgrade_l2tpClient(t *testing.T) {
	const name = "routeros_interface_l2tp_client.test"
	config := testAccValueTypesL2tpClient("")
	testAccUpgrade(t, "/interface/l2tp-client", "routeros_interface_l2tp_client",
		resource.TestStep{Config: config, Check: resource.TestCheckResourceAttr(name, "l2tpv3_cookie_length", "0")},
		resource.TestStep{Config: config, Check: resource.TestCheckResourceAttr(name, "l2tpv3_cookie_length", "0")},
	)
}

func TestAccValueTypesUpgrade_hotspotUser(t *testing.T) {
	config := testAccValueTypesHotspotUser("")
	testAccUpgrade(t, "/ip/hotspot/user", "routeros_ip_hotspot_user",
		resource.TestStep{Config: config}, resource.TestStep{Config: config},
	)
}

// RouterOS does not print "no limit", so the released provider can handle this number.
func TestAccValueTypesUpgrade_hotspotUserNoLimit(t *testing.T) {
	config := testAccValueTypesHotspotUser("limit_uptime = 0")
	testAccUpgrade(t, "/ip/hotspot/user", "routeros_ip_hotspot_user",
		resource.TestStep{Config: config}, resource.TestStep{Config: config},
	)
}

// With other numbers the released provider writes to the router and to the state, and then cannot read what RouterOS made
// of them.
func TestAccValueTypesUpgrade_hotspotUserNumbers(t *testing.T) {
	const name = "routeros_ip_hotspot_user.test"
	config := testAccValueTypesHotspotUser("limit_uptime = 3600\n  mac_address = 112233445566")
	testAccUpgrade(t, "/ip/hotspot/user", "routeros_ip_hotspot_user",
		resource.TestStep{Config: testAccValueTypesHotspotUser("")},
		resource.TestStep{Config: config, ExpectError: regexp.MustCompile(`strconv.Atoi: parsing\s+"1(h|1:22:33:44:55:66)"`)},
		resource.TestStep{Config: config, Check: resource.ComposeTestCheckFunc(
			resource.TestCheckResourceAttr(name, "limit_uptime", "1h"),
			resource.TestCheckResourceAttr(name, "mac_address", "11:22:33:44:55:66"),
		)},
	)
}

func TestAccValueTypes_hotspotUser(t *testing.T) {
	const name = "routeros_ip_hotspot_user.test"
	check := func(limit, mac, address string) resource.TestCheckFunc {
		var user MikrotikItem
		return resource.ComposeTestCheckFunc(
			testCheckResourceExists(name, "/ip/hotspot/user", &user),
			testCheckMikrotikItemAttr(name, &user, "limit-uptime", limit),
			testCheckMikrotikItemAttr(name, &user, "mac-address", mac),
			testCheckMikrotikItemAttr(name, &user, "address", address),
			resource.TestCheckResourceAttr(name, "limit_uptime", limit),
			resource.TestCheckResourceAttr(name, "mac_address", mac),
			resource.TestCheckResourceAttr(name, "address", address),
		)
	}
	testAccValueTypes(t, "/ip/hotspot/user", "routeros_ip_hotspot_user",
		resource.TestStep{ // the refresh of the next step stores the form of the router
			Config: testAccValueTypesHotspotUser("limit_uptime = 3600\n  mac_address = \"11-22-33-44-55-aa\"\n  address = \"192.168.1.5\""),
		},
		resource.TestStep{
			Config: testAccValueTypesHotspotUser("limit_uptime = 3600\n  mac_address = \"11-22-33-44-55-aa\"\n  address = \"192.168.1.5\""),
			Check:  check("1h", "11:22:33:44:55:AA", "192.168.1.5"),
		},
		resource.TestStep{
			Config: testAccValueTypesHotspotUser("limit_uptime = \"1h30m\"\n  mac_address = \"11:22:33:44:55:AB\"\n  address = \"192.168.1.6\""),
			Check:  check("1h30m", "11:22:33:44:55:AB", "192.168.1.6"),
		},
		resource.TestStep{ResourceName: name, ImportState: true, ImportStateVerify: true},
	)
}

func TestAccValueTypes_l2tpClient(t *testing.T) {
	const name = "routeros_interface_l2tp_client.test"
	check := func(length string) resource.TestCheckFunc {
		var client MikrotikItem
		return resource.ComposeTestCheckFunc(
			testCheckResourceExists(name, "/interface/l2tp-client", &client),
			testCheckMikrotikItemAttr(name, &client, "l2tpv3-cookie-length", length),
			resource.TestCheckResourceAttr(name, "l2tpv3_cookie_length", length),
		)
	}
	testAccValueTypes(t, "/interface/l2tp-client", "routeros_interface_l2tp_client",
		resource.TestStep{Config: testAccValueTypesL2tpClient(`l2tpv3_cookie_length = "4-bytes"`), Check: check("4-bytes")},
		resource.TestStep{Config: testAccValueTypesL2tpClient(`l2tpv3_cookie_length = "8-bytes"`), Check: check("8-bytes")},
		resource.TestStep{ResourceName: name, ImportState: true, ImportStateVerify: true},
		resource.TestStep{Config: testAccValueTypesL2tpClient(`l2tpv3_cookie_length = 0`), Check: check("0")},
	)
}

func testAccValueTypes(t *testing.T, path, typeName string, steps ...resource.TestStep) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy(path, typeName),
				Steps:                    steps,
			})
		})
	}
}

func testAccValueTypesHotspotUser(settings string) string {
	return providerConfig + `
resource "routeros_ip_hotspot_user" "test" {
  name = "value-types"
  ` + settings + `
}
`
}

func testAccValueTypesL2tpClient(settings string) string {
	return providerConfig + `
resource "routeros_interface_l2tp_client" "test" {
  name               = "value-types"
  connect_to         = "127.0.0.1"
  user               = "aaa"
  l2tp_proto_version = "l2tpv3-udp"
  l2tpv3_circuit_id  = "test"
  ` + settings + `
}
`
}
