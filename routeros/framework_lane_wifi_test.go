package routeros

import (
	"fmt"
	"maps"
	"os"
	"reflect"
	"strconv"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/go-cty/cty/convert"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

var wifiUpgrades = []upgradeCase{
	{
		name: "routeros_wifi_aaa",
		config: `
resource "routeros_wifi_aaa" "test" {
  name            = "aaa-upgrade"
  called_format   = "S"
  calling_format  = "AA-AA-AA-AA-AA-AA"
  comment         = ""
  disabled        = false
  interim_update  = "5m"
  nas_identifier  = "upgrade"
  password_format = ""
  username_format = "AA:AA:AA:AA:AA:AA"
}
`,
		importOf: "routeros_wifi_aaa.test", importID: "name=aaa-upgrade",
		change: [2]string{`= "5m"`, `= "10m"`},
	},
	{
		name: "routeros_wifi_access_list",
		config: `
resource "routeros_wifi_access_list" "test" {
  action                    = "accept"
  allow_signal_out_of_range = "10s"
  client_isolation          = false
  comment                   = "upgrade"
  disabled                  = false
  interface                 = "any"
  mac_address               = "02:00:00:00:51:01"
  passphrase                = "tf-acc-upgrade"
  passphrase_wo_version     = 1
  radius_accounting         = false
  signal_range              = "-120..-85"
  ssid_regexp               = ""
  time                      = "6m-20m"
  vlan_id                   = 7
}
`,
		importOf: "routeros_wifi_access_list.test", importID: "comment=upgrade",
		change:        [2]string{`"-120..-85"`, `"-120..-80"`},
		importUpdates: []string{"passphrase_wo_version"},
	},
	{
		name: "routeros_wifi_access_list",
		config: `
resource "routeros_wifi_access_list" "minimal" {
  comment = "upgrade-min"
}
`,
		importOf: "routeros_wifi_access_list.minimal", importID: "comment=upgrade-min",
	},
	{
		name: "routeros_wifi_cap",
		config: `
resource "routeros_wifi_datapath" "cap" {
  name = "datapath-upgrade-cap"
}

resource "routeros_wifi_cap" "test" {
  enabled              = false
  caps_man_addresses   = ["192.0.2.1"]
  caps_man_names       = []
  discovery_interfaces = ["bridge"]
  lock_to_caps_man     = false
  mld_datapath         = ""
  mld_static           = false
  slaves_datapath      = routeros_wifi_datapath.cap.name
  slaves_static        = false
}
`,
		importOf: "routeros_wifi_cap.test", importID: ".",
		change: [2]string{`["192.0.2.1"]`, `["192.0.2.1", "192.0.2.2"]`},
	},
	{
		name: "routeros_wifi_capsman",
		config: `
resource "routeros_wifi_capsman" "test" {
  enabled                  = false
  interfaces               = ["bridge"]
  package_path             = ""
  require_peer_certificate = false
  upgrade_policy           = "none"
}
`,
		importOf: "routeros_wifi_capsman.test", importID: ".",
		change: [2]string{`"none"`, `"suggest-same-version"`},
	},
	{
		name: "routeros_wifi_channel",
		config: `
resource "routeros_wifi_channel" "test" {
  name                = "channel-upgrade"
  afc                 = false
  band                = "2ghz-n"
  comment             = ""
  disabled            = false
  frequency           = ["2412"]
  preamble_puncturing = ""
  reselect_interval   = "1h"
  secondary_frequency = ["disabled"]
  skip_dfs_channels   = "disabled"
  width               = "20mhz"
}
`,
		importOf: "routeros_wifi_channel.test", importID: "name=channel-upgrade",
		change: [2]string{`["2412"]`, `["2412", "2437"]`},
	},
	{
		name: "routeros_wifi_datapath",
		config: `
resource "routeros_wifi_datapath" "test" {
  name             = "datapath-upgrade"
  bridge           = "bridge"
  bridge_cost      = "1"
  client_isolation = false
  comment          = ""
  disabled         = false
  vlan_id          = 7
}
`,
		importOf: "routeros_wifi_datapath.test", importID: "name=datapath-upgrade",
		change: [2]string{"= 7", "= 8"},
	},
	{
		name: "routeros_wifi_steering",
		config: `
resource "routeros_wifi_steering" "test" {
  name           = "steering-upgrade"
  comment        = ""
  disabled       = false
  neighbor_group = ["upgrade"]
  rrm            = false
  wnm            = true
}
`,
		importOf: "routeros_wifi_steering.test", importID: "name=steering-upgrade",
		change: [2]string{"wnm            = true", "wnm            = false"},
	},
	{
		name: "routeros_wifi_security",
		config: `
resource "routeros_wifi_security" "test" {
  name                    = "security-upgrade"
  authentication_types    = ["wpa3-psk", "wpa2-psk"]
  beacon_protection       = ""
  comment                 = ""
  connect_priority        = "0"
  disable_pmkid           = false
  disabled                = false
  eap_password            = "tf-acc-upgrade-eap"
  eap_password_wo_version = 1
  eap_username            = "upgrade"
  encryption              = ["gcmp", "ccmp"]
  ft                      = true
  ft_mobility_domain      = "0xADC4"
  ft_over_ds              = false
  ft_r0_key_lifetime      = "60m"
  group_key_update        = "3600s"
  passphrase              = "tf-acc-upgrade"
  passphrase_wo_version   = 1
  wps                     = "disable"
}
`,
		importOf: "routeros_wifi_security.test", importID: "name=security-upgrade",
		change:        [2]string{`["gcmp", "ccmp"]`, `["ccmp"]`},
		importUpdates: []string{"comment", "eap_password_wo_version", "passphrase_wo_version"},
	},
	{
		name: "routeros_wifi_security",
		config: `
resource "routeros_wifi_security" "minimal" {
  name = "security-upgrade-min"
}
`,
		importOf: "routeros_wifi_security.minimal", importID: "name=security-upgrade-min",
	},
	{
		name: "routeros_wifi_security_multi_passphrase",
		config: `
resource "routeros_wifi_security_multi_passphrase" "test" {
  comment               = "upgrade"
  disabled              = false
  group                 = "group-upgrade"
  isolation             = false
  passphrase            = "tf-acc-upgrade"
  passphrase_wo_version = 1
  vlan_id               = 7
}
`,
		importOf: "routeros_wifi_security_multi_passphrase.test", importID: "comment=upgrade",
		change:        [2]string{"= 7", "= 8"},
		importUpdates: []string{"passphrase_wo_version"},
	},
	{
		name: "routeros_wifi_configuration",
		config: `
resource "routeros_wifi_channel" "configuration" {
  name = "channel-upgrade-configuration"
}

resource "routeros_wifi_security" "configuration" {
  name = "security-upgrade-configuration"
}

resource "routeros_wifi_configuration" "test" {
  name               = "configuration-upgrade"
  antenna_gain       = 0
  beacon_interval    = "1s"
  chains             = [1, 0]
  comment            = ""
  country            = "Netherlands"
  disabled           = false
  distance           = "1.2345"
  dtim_period        = 2
  hide_ssid          = false
  hw_protection_mode = "rts-cts"
  max_clients        = 12
  mode               = "ap"
  ssid               = "upgrade"
  station_roaming    = false
  tx_power           = 10
  channel = {
    config    = routeros_wifi_channel.configuration.name
    frequency = "2412"
  }
  datapath = {
    vlan_id = "7"
  }
  security = {
    config     = routeros_wifi_security.configuration.name
    passphrase = "tf-acc-upgrade"
  }
}
`,
		importOf: "routeros_wifi_configuration.test", importID: "name=configuration-upgrade",
		change: [2]string{"    frequency = \"2412\"\n", ""},
	},
	{
		name: "routeros_wifi_configuration",
		config: `
resource "routeros_wifi_configuration" "minimal" {
  name    = "configuration-upgrade-min"
  ssid    = ""
  channel = {}
}
`,
		importOf: "routeros_wifi_configuration.minimal", importID: "name=configuration-upgrade-min",
	},
	{
		name: "routeros_wifi_provisioning",
		config: `
resource "routeros_wifi_configuration" "provisioning" {
  name = "configuration-upgrade-provisioning"
}

resource "routeros_wifi_provisioning" "test" {
  action               = "create-disabled"
  address_ranges       = ["192.0.2.1-192.0.2.9"]
  comment              = "upgrade"
  disabled             = true
  identity_regexp      = ""
  master_configuration = routeros_wifi_configuration.provisioning.name
  multi_link_mode      = "all"
  name_format          = "upgrade:"
  radio_mac            = "02:00:00:00:51:02"
  slave_configurations = [routeros_wifi_configuration.provisioning.name]
  supported_bands      = ["2ghz-n", "2ghz-g"]
  supported_hw_caps    = ["mlo"]
}
`,
		importOf: "routeros_wifi_provisioning.test", importID: "comment=upgrade",
		change: [2]string{`["2ghz-n", "2ghz-g"]`, `["2ghz-n"]`},
	},
	{
		name: "routeros_wifi", // a logical MLD, because other interfaces need a radio
		config: `
resource "routeros_wifi_configuration" "wifi" {
  name = "configuration-upgrade-wifi"
}

resource "routeros_wifi" "test" {
  name        = "wifi-upgrade"
  arp         = "proxy-arp"
  comment     = ""
  disabled    = true
  mac_address = "02:00:00:00:51:03"
  mld_name    = "wifi-upgrade"
  configuration = {
    config = routeros_wifi_configuration.wifi.name
    mode   = "ap"
    ssid   = "upgrade"
  }
  channel = {
    band = "2ghz-n"
  }
}
`,
		importOf: "routeros_wifi.test", importID: "name=wifi-upgrade",
		change: [2]string{`= "upgrade"`, `= "changed"`},
	},
	{
		name: "routeros_interface_wifi_network",
		config: `
resource "routeros_interface_wifi_network" "test" {
  ssid                          = "upgrade"
  aaa_nas_identifier            = "upgrade"
  comment                       = ""
  disabled                      = false
  hide_ssid                     = false
  interworking_domain_names     = ["example.test"]
  interworking_internet         = true
  mode                          = "ap"
  security_authentication_types = ["wpa2-psk"]
  security_passphrase           = "tf-acc-upgrade"
  steering_rrm                  = true
}
`,
		importOf: "routeros_interface_wifi_network.test", importID: "ssid=upgrade",
		change: [2]string{"steering_rrm                  = true", "steering_rrm                  = false"},
	},
	{
		name:   "routeros_interface_wifi_network_radio",
		config: wifiNetworkRadioUpgrade,
		change: [2]string{`"1.2345"`, `"2"`},
	},
}

const wifiNetworkRadioUpgrade = `
resource "routeros_interface_wifi_network_radio" "test" {
  channel_afc                   = false
  channel_band                  = "6ghz-be"
  channel_preamble_puncturing   = ""
  channel_width                 = "20/40/80/160/320mhz"
  comment                       = ""
  configuration_distance        = "1.2345"
  disabled                      = true
  extra_labels                  = ["upgrade-extra"]
  labels                        = "upgrade"
  security_authentication_types = ["wpa3-psk"]
}
`

func TestAccUpgradeWifi(t *testing.T) {
	testUpgrades(t, wifiUpgrades)
	if os.Getenv("TF_ACC") == "" {
		return
	}
	// A destroy leaves the settings of the CAP, and TestAccWifi7CAP needs the router without them.
	testSetTransportEnv(t, "REST")
	clean := MikrotikItem{"caps-man-addresses": "", "discovery-interfaces": "", "!slaves-datapath": ""}
	if err := configureTestAccClient(t).SendRequest(crudPost, &URL{Path: "/interface/wifi/cap/set"}, clean, nil); err != nil {
		t.Error(err)
	}
}

// An import of these takes only an id, and only the router knows the id.
func TestAccUpgradeWifiImportByID(t *testing.T) {
	testUpgradeOfImportByID(t, "routeros_interface_wifi_network_radio", "/interface/wifi/network/radio", wifiNetworkRadioUpgrade, MikrotikItem{
		"channel.afc": "no", "channel.band": "6ghz-be", "channel.width": "20/40/80/160/320mhz", "configuration.distance": "1.2345",
		"disabled": "yes", "extra-labels": "upgrade-extra", "labels": "upgrade", "security.authentication-types": "wpa3-psk",
	})
}

// testUpgradeOfImportByID creates the object of the configuration by hand, because an import needs its id. Then v2.24.0 has to
// import it, and the new code has to plan nothing.
func testUpgradeOfImportByID(t *testing.T, name, menu, config string, row MikrotikItem) {
	t.Helper()
	testAccPreCheck(t)
	for _, transport := range testNames {
		t.Run(name+"/"+transport, func(t *testing.T) {
			testSetTransportEnv(t, transport)
			t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "tohaua")
			created, err := CreateItem(t.Context(), row, menu, configureTestAccClient(t))
			if err != nil {
				t.Fatal(err)
			}
			released := map[string]resource.ExternalProvider{"routeros": {Source: "TohaUA/routeros", VersionConstraint: releasedVersion}}
			resource.Test(t, resource.TestCase{Steps: []resource.TestStep{
				{
					ExternalProviders: released,
					Config:            providerConfig + config + fmt.Sprintf("\nimport {\n  to = %s.test\n  id = %q\n}\n", name, created.GetID(Id)),
				},
				{
					ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
					Config:                   providerConfig + config,
					ConfigPlanChecks: resource.ConfigPlanChecks{
						PreApply:             []plancheck.PlanCheck{noChange{}, plancheck.ExpectEmptyPlan()},
						PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
					},
				},
			}})
		})
	}
}

// testMoveOffline replaces an upgrade case for an object that the test router cannot have: the SDK creates it, and the Framework
// takes over the state. Then it plans nothing, and the change is an update. A create by the Framework has to
// do the same. printed is what the router adds to each object.
func testMoveOffline(t *testing.T, typeName, transport string, rows map[string]MikrotikItem, printed MikrotikItem, before, after map[string]cty.Value) {
	t.Helper()
	sdk, framework := newLife(t, typeName, transport, false), newLife(t, typeName, transport, true)
	sdk.router.rows, sdk.router.always = rows, printed
	created := newLife(t, typeName, transport, true)
	created.router.rows, created.router.always = map[string]MikrotikItem{}, printed
	for id, row := range rows {
		created.router.rows[id] = maps.Clone(row)
	}
	apply := func(l *life, arguments map[string]cty.Value, want string) {
		t.Helper()
		config := l.config(arguments)
		action, planned, private, err := l.plan(config)
		if err == nil && action != "nothing" {
			err = l.apply(planned, private, config)
		}
		if err == nil {
			err = l.read()
		}
		if err != nil || action != want {
			t.Fatalf("the plan is %q, want %q, error %v", action, want, err)
		}
	}
	apply(sdk, before, "create")
	apply(sdk, before, "nothing")
	apply(created, before, "create")
	apply(created, before, "nothing")
	if !reflect.DeepEqual(created.router.rows, sdk.router.rows) || !reflect.DeepEqual(created.router.sets, sdk.router.sets) {
		t.Errorf("a create by the Framework leaves %v, by the SDK %v", created.router.rows, sdk.router.rows)
	}

	framework.router.rows, framework.router.always = sdk.router.rows, sdk.router.always
	framework.state, framework.private = sdk.state, sdk.private
	if err := framework.read(); err != nil {
		t.Fatal(err)
	}
	apply(framework, before, "nothing")
	apply(framework, after, "update")
	apply(framework, after, "nothing")
}

func TestWifiRadioSettingsMoveOffline(t *testing.T) {
	testClearProviderEnv(t)
	for _, transport := range testNames {
		settings := func(antenna bool) map[string]cty.Value {
			return map[string]cty.Value{"external_antenna": cty.BoolVal(antenna), "wifi_band": cty.StringVal("")}
		}
		testMoveOffline(t, "routeros_interface_wifi_radio_settings", transport, map[string]MikrotikItem{"*1": {}},
			MikrotikItem{"external-antenna": "false", "wifi-band": ""}, settings(false), settings(true))
	}
}

// followers are read-only attributes that the router changes in an update from before to after.
var followers = []struct {
	typeName, attribute string
	before, after       map[string]cty.Value
	old, new            cty.Value
}{
	{"routeros_wifi", "inactive", map[string]cty.Value{"name": cty.StringVal("a"), "disabled": cty.True}, map[string]cty.Value{"name": cty.StringVal("a"), "disabled": cty.False}, cty.True, cty.False},
	{"routeros_wifi", "inactive", map[string]cty.Value{"name": cty.StringVal("a")}, map[string]cty.Value{"name": cty.StringVal("a"), "master_interface": cty.StringVal("b")}, cty.False, cty.True},
	{"routeros_wifi", "master", map[string]cty.Value{"name": cty.StringVal("a")}, map[string]cty.Value{"name": cty.StringVal("a"), "master_interface": cty.StringVal("b")}, cty.True, cty.False},
	{"routeros_wifi_cap", "requested_certificate", map[string]cty.Value{"certificate": cty.StringVal("none")}, map[string]cty.Value{"certificate": cty.StringVal("request")}, cty.StringVal("old"), cty.StringVal("new")},
	{"routeros_wifi_capsman", "generated_ca_certificate", map[string]cty.Value{"ca_certificate": cty.StringVal("none")}, map[string]cty.Value{"ca_certificate": cty.StringVal("auto")}, cty.StringVal("old"), cty.StringVal("new")},
	{"routeros_wifi_capsman", "generated_certificate", nil, map[string]cty.Value{"certificate": cty.StringVal("auto")}, cty.StringVal("old"), cty.StringVal("new")},
	{"routeros_wifi_capsman", "generated_ca_certificate", map[string]cty.Value{"certificate": cty.StringVal("none")}, map[string]cty.Value{"certificate": cty.StringVal("auto")}, cty.StringVal("old"), cty.StringVal("new")},
	{"routeros_wifi_capsman", "generated_ca_certificate", map[string]cty.Value{"enabled": cty.False}, map[string]cty.Value{"enabled": cty.True}, cty.StringVal("old"), cty.StringVal("new")},
	{"routeros_wifi_capsman", "generated_certificate", map[string]cty.Value{"ca_certificate": cty.StringVal("none")}, map[string]cty.Value{"ca_certificate": cty.StringVal("auto")}, cty.StringVal("old"), cty.StringVal("new")},
	{"routeros_wifi_capsman", "generated_certificate", map[string]cty.Value{"enabled": cty.False}, map[string]cty.Value{"enabled": cty.True}, cty.StringVal("old"), cty.StringVal("new")},
	{"routeros_wifi_cap", "requested_certificate", map[string]cty.Value{"enabled": cty.False}, map[string]cty.Value{"enabled": cty.True}, cty.StringVal("old"), cty.StringVal("new")},
}

func TestWifiReadOnlyAttributesFollowAnUpdate(t *testing.T) {
	testClearProviderEnv(t)
	for _, tc := range followers {
		for _, transport := range testNames {
			t.Run(tc.typeName+"/"+tc.attribute+"/"+transport, func(t *testing.T) {
				l := newLife(t, tc.typeName, transport, true)
				update := func(arguments map[string]cty.Value, printed cty.Value) {
					t.Helper()
					text, err := convert.Convert(printed, cty.String)
					if err != nil {
						t.Fatal(err)
					}
					l.router.always = MikrotikItem{SnakeToKebab(tc.attribute): text.AsString()}
					_, planned, private, err := l.plan(l.config(arguments))
					if err == nil {
						err = l.apply(planned, private, l.config(arguments))
					}
					if err != nil {
						t.Fatal(err)
					}
					if got := l.state.GetAttr(tc.attribute); !got.RawEquals(printed) {
						t.Errorf("the state has %#v, and the router %#v", got, printed)
					}
				}
				update(tc.before, tc.old)
				update(tc.after, tc.new)
			})
		}
	}
}

// The state has the flags of the router right after an update, so another refresh changes nothing. The last config makes the
// interface a virtual one, which changes master. Without a radio inactive is always true, so this proves nothing about it.
func TestAccWifiFlagsFollowAnUpdate(t *testing.T) {
	config := func(arguments string) string {
		return providerConfig + `
resource "routeros_wifi" "master" {
  name        = "wifi-flags-master"
  mld_name    = "wifi-flags-master"
  disabled    = true
  mac_address = "02:00:00:00:51:11"
}
resource "routeros_wifi" "test" {
  name        = "wifi-flags"
  mac_address = "02:00:00:00:51:12"
` + arguments + `
}
`
	}
	testFlagsFollowAnUpdate(t, "/interface/wifi", "routeros_wifi",
		config("mld_name = \"wifi-flags\"\n  disabled = true"), config("mld_name = \"wifi-flags\"\n  disabled = false"),
		config("disabled = false\n  master_interface = routeros_wifi.master.name"))
}

func testFlagsFollowAnUpdate(t *testing.T, menu, typeName string, configs ...string) {
	address := typeName + ".test"
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			var steps []resource.TestStep
			for i, config := range configs {
				applied := map[string]string{}
				steps = append(steps, resource.TestStep{Config: config, Check: func(s *terraform.State) error {
					maps.Copy(applied, s.RootModule().Resources[address].Primary.Attributes)
					t.Logf("step %d: inactive %q, master %q, running %q, bound %q", i, applied["inactive"], applied["master"], applied["running"], applied["bound"])
					return nil
				}}, resource.TestStep{RefreshState: true, Check: func(s *terraform.State) error {
					if want := strconv.FormatBool(i < len(configs)-1); applied["master"] != want {
						return fmt.Errorf("step %d: master is %q, want %s", i, applied["master"], want)
					}
					for _, flag := range []string{"inactive", "master"} {
						if got := s.RootModule().Resources[address].Primary.Attributes[flag]; got == "" || got != applied[flag] {
							return fmt.Errorf("step %d: %s is %q after the update and %q after a refresh", i, flag, applied[flag], got)
						}
					}
					return nil
				}})
			}
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t); testSetTransportEnv(t, transport) },
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy(menu, typeName),
				Steps:                    steps,
			})
		})
	}
}

func TestLaneWifiIsCovered(t *testing.T) {
	testLaneIsCovered(t, frameworkLaneWifi, wifiUpgrades, map[string]string{
		"routeros_interface_wifi_radio_settings":       "the test router answers every set with \"Not supported\", see TestWifiRadioSettingsMoveOffline",
		"routeros_interface_wifi_sniffer":              "RouterOS has no such settings, so every create, update and import fails",
		"routeros_interface_wifi_network_radio import": "TestAccUpgradeWifiImportByID has it, because only the router knows the id",
	})
}
