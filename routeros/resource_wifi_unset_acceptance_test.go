package routeros

import (
	"errors"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const (
	testAccWifiUnsetInterface     = "tf-acc-unset-wifi"
	testAccWifiUnsetConfiguration = "tf-acc-unset-configuration"
	testAccWifiUnsetChannel       = "tf-acc-unset-channel"
	testAccWifiUnsetDatapath      = "tf-acc-unset-datapath"
	testAccWifiUnsetManager       = "tf-acc-unset-manager"
)

// No radio is needed: the interface is a disabled logical MLD, and the rest are profiles.
func TestAccWifiUnsetRemoved(t *testing.T) {
	testAccPreCheck(t)
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testSetTransportEnv(t, transport) },
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy: resource.ComposeTestCheckFunc(
					testCheckResourceDestroy("/interface/wifi", "routeros_wifi"),
					testCheckResourceDestroy("/interface/wifi/configuration", "routeros_wifi_configuration"),
					testCheckResourceDestroy("/interface/wifi/channel", "routeros_wifi_channel"),
					testCheckResourceDestroy("/interface/wifi/datapath", "routeros_wifi_datapath"),
				),
				Steps: testAccWifiUnsetSteps(t, providerConfig),
			})
		})
	}
}

// MikroTik's reference does not list configuration.manager, so nothing says that it can be unset. It has a test of its own:
// if RouterOS refuses, the other test still counts.
func TestAccWifiUnsetInlineManager(t *testing.T) {
	testAccPreCheck(t)
	config := func(configuration string) string {
		return providerConfig + fmt.Sprintf(`
resource "routeros_wifi" "test" {
  name        = %q
  mld_name    = "tf-acc-unset-manager"
  mac_address = "02:00:00:01:45:02"
  disabled    = true
%s
}
`, testAccWifiUnsetManager, configuration)
	}
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testSetTransportEnv(t, transport) },
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/interface/wifi", "routeros_wifi"),
				Steps: []resource.TestStep{
					{
						Config: config(`  configuration = { manager = "capsman", mode = "ap" }`),
						Check: testAccWifiHas("/interface/wifi", testAccWifiUnsetManager, MikrotikItem{
							"configuration.manager": "capsman", "configuration.mode": "ap",
						}),
					},
					{
						Config: config(`  configuration = { mode = "ap" }`),
						ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
							plancheck.ExpectResourceAction("routeros_wifi.test", plancheck.ResourceActionUpdate),
						}},
						Check: resource.ComposeTestCheckFunc(
							testAccWifiHas("/interface/wifi", testAccWifiUnsetManager, MikrotikItem{"configuration.mode": "ap"}),
							testAccWifiHasNot("/interface/wifi", testAccWifiUnsetManager, MikrotikItem{"configuration.manager": "capsman"}),
						),
					},
				},
			})
		})
	}
}

func testAccWifiUnsetSteps(t *testing.T, provider string) []resource.TestStep {
	config := func(channel, datapath, configuration, wifi string) string {
		return provider + fmt.Sprintf(`
resource "routeros_wifi_channel" "test" {
  name = %q
%s
}
resource "routeros_wifi_datapath" "test" {
  name = %q
%s
}
resource "routeros_wifi_configuration" "test" {
  name = %q
%s
}
resource "routeros_wifi" "test" {
  name        = %q
  mld_name    = "tf-acc-unset"
  mac_address = "02:00:00:01:45:01"
  disabled    = true
%s
}
`, testAccWifiUnsetChannel, channel, testAccWifiUnsetDatapath, datapath, testAccWifiUnsetConfiguration, configuration,
			testAccWifiUnsetInterface, wifi)
	}
	configured := config(`
  band                = "2ghz-n"
  frequency           = ["2412"]
  secondary_frequency = ["disabled"]
  skip_dfs_channels   = "disabled"
  width               = "20mhz"
  preamble_puncturing = "yes"
  afc                 = false
`, `
  bridge_cost      = "1"
  client_isolation = false
  vlan_id          = 7
`, `
  antenna_gain       = 10
  beacon_interval    = "1s"
  chains             = [0, 1]
  country            = "Netherlands"
  distance           = "0.1"
  dtim_period        = 2
  hide_ssid          = false
  hw_protection_mode = "rts-cts"
  installation       = "indoor"
  max_clients        = 12
  mode               = "ap"
  ssid               = "tf-acc-unset"
  station_roaming    = false
  tx_power           = 10
  channel = {
    config    = routeros_wifi_channel.test.name
    frequency = "2412"
  }
  datapath = {
    config  = routeros_wifi_datapath.test.name
    vlan_id = "7"
  }
`, `
  arp = "proxy-arp"
  configuration = {
    config = routeros_wifi_configuration.test.name
    mode   = "ap"
    ssid   = "tf-acc-unset-inline"
  }
  channel = {
    config = routeros_wifi_channel.test.name
    band   = "2ghz-n"
  }
`)
	keysRemoved := config("", "", `
  channel  = { config = routeros_wifi_channel.test.name }
  datapath = { config = routeros_wifi_datapath.test.name }
`, `
  configuration = {
    config = routeros_wifi_configuration.test.name
    mode   = "ap"
  }
`)
	mapsRemoved := config("", "", "", "")

	expectUpdate := func(names ...string) resource.ConfigPlanChecks {
		var checks []plancheck.PlanCheck
		for _, name := range names {
			checks = append(checks, plancheck.ExpectResourceAction(name+".test", plancheck.ResourceActionUpdate))
		}
		return resource.ConfigPlanChecks{PreApply: checks}
	}

	steps := []resource.TestStep{
		{Config: configured, Check: resource.ComposeTestCheckFunc(
			testAccWifiHas("/interface/wifi/configuration", testAccWifiUnsetConfiguration, MikrotikItem{
				"channel": testAccWifiUnsetChannel, "channel.frequency": "2412", "datapath": testAccWifiUnsetDatapath, "datapath.vlan-id": "7",
			}),
			testAccWifiHas("/interface/wifi", testAccWifiUnsetInterface, MikrotikItem{
				"configuration": testAccWifiUnsetConfiguration, "configuration.ssid": "tf-acc-unset-inline", "channel.band": "2ghz-n",
			}),
		)},
		{
			// A value that is set by hand and never in the configuration stays, now and after the removals.
			PreConfig: func() {
				row, err := testAccWifiRow("/interface/wifi/configuration", testAccWifiUnsetConfiguration)
				if err == nil {
					_, err = UpdateItem(&ItemId{Type: Id, Value: row[".id"]}, "/interface/wifi/configuration",
						MikrotikItem{"channel.width": "20mhz"}, testAccProvider.Meta().(Client))
				}
				if err != nil {
					t.Fatal(err)
				}
			},
			Config: configured, PlanOnly: true,
		},
		{
			Config:           keysRemoved,
			ConfigPlanChecks: expectUpdate("routeros_wifi", "routeros_wifi_configuration", "routeros_wifi_channel", "routeros_wifi_datapath"),
			Check: resource.ComposeTestCheckFunc(
				testAccWifiHas("/interface/wifi/configuration", testAccWifiUnsetConfiguration, MikrotikItem{
					"channel": testAccWifiUnsetChannel, "channel.width": "20mhz", "datapath": testAccWifiUnsetDatapath,
				}),
				testAccWifiHasNot("/interface/wifi/configuration", testAccWifiUnsetConfiguration, MikrotikItem{
					"channel.frequency": "2412", "datapath.vlan-id": "7", "antenna-gain": "10", "beacon-interval": "1s", "chains": "0,1",
					"country": "Netherlands", "distance": "0.1", "dtim-period": "2", "hw-protection-mode": "rts-cts", "installation": "indoor",
					"max-clients": "12", "mode": "ap", "ssid": "tf-acc-unset", "tx-power": "10",
				}),
				testAccWifiHasNot("/interface/wifi/channel", testAccWifiUnsetChannel, MikrotikItem{
					"band": "2ghz-n", "frequency": "2412", "width": "20mhz", "preamble-puncturing": "yes",
				}),
				testAccWifiHasNot("/interface/wifi/datapath", testAccWifiUnsetDatapath, MikrotikItem{"bridge-cost": "1", "vlan-id": "7"}),
				testAccWifiHas("/interface/wifi", testAccWifiUnsetInterface, MikrotikItem{
					"configuration": testAccWifiUnsetConfiguration, "configuration.mode": "ap", "mld-name": "tf-acc-unset",
				}),
				testAccWifiHasNot("/interface/wifi", testAccWifiUnsetInterface, MikrotikItem{
					"arp": "proxy-arp", "configuration.ssid": "tf-acc-unset-inline", "channel": testAccWifiUnsetChannel, "channel.band": "2ghz-n",
				}),
			),
		},
		{
			Config:           mapsRemoved,
			ConfigPlanChecks: expectUpdate("routeros_wifi", "routeros_wifi_configuration"),
			Check: resource.ComposeTestCheckFunc(
				testAccWifiHas("/interface/wifi/configuration", testAccWifiUnsetConfiguration, MikrotikItem{"channel.width": "20mhz"}),
				testAccWifiHasNot("/interface/wifi/configuration", testAccWifiUnsetConfiguration, MikrotikItem{
					"channel": testAccWifiUnsetChannel, "datapath": testAccWifiUnsetDatapath,
				}),
				testAccWifiHasNot("/interface/wifi", testAccWifiUnsetInterface, MikrotikItem{
					"configuration": testAccWifiUnsetConfiguration, "configuration.mode": "ap",
				}),
			),
		},
	}
	for _, name := range []string{"routeros_wifi", "routeros_wifi_configuration", "routeros_wifi_channel", "routeros_wifi_datapath"} {
		steps = append(steps, resource.TestStep{ResourceName: name + ".test", ImportState: true, ImportStateVerify: true})
	}

	return steps
}

func testAccWifiRow(menu, name string) (MikrotikItem, error) {
	client, ok := testAccProvider.Meta().(Client)
	if !ok {
		return nil, errors.New("the provider was not configured")
	}
	rows, err := ReadItemsFiltered([]string{"name=" + name}, menu, client)
	if err != nil {
		return nil, err
	}
	if len(*rows) != 1 {
		return nil, fmt.Errorf("%s has %d rows with the name %s", menu, len(*rows), name)
	}
	return (*rows)[0], nil
}

func testAccWifiHas(menu, name string, want MikrotikItem) resource.TestCheckFunc {
	return func(*terraform.State) error {
		row, err := testAccWifiRow(menu, name)
		for property, value := range want {
			if err == nil && row[property] != value {
				err = fmt.Errorf("%s %s has %s=%q, want %q", menu, name, property, row[property], value)
			}
		}
		return err
	}
}

// testAccWifiHasNot accepts another value: RouterOS prints some properties with their default when they are unset.
func testAccWifiHasNot(menu, name string, old MikrotikItem) resource.TestCheckFunc {
	return func(*terraform.State) error {
		row, err := testAccWifiRow(menu, name)
		for property, value := range old {
			if err == nil && row[property] == value {
				err = fmt.Errorf("%s %s still has %s=%q", menu, name, property, value)
			}
		}
		return err
	}
}
