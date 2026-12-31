package routeros

import (
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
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

// wirelessUpgrades need the optional wireless package.
var wirelessUpgrades = []upgradeCase{
	{
		name: "routeros_capsman_aaa",
		config: `
resource "routeros_capsman_aaa" "test" {
  called_format  = "ssid"
  interim_update = "disabled"
  mac_caching    = "disabled"
  mac_mode       = "as-username-and-password"
}
`,
		importOf: "routeros_capsman_aaa.test", importID: ".",
		change: [2]string{`"ssid"`, `"mac"`},
	},
	{
		name: "routeros_capsman_access_list",
		config: `
resource "routeros_capsman_access_list" "test" {
  action                      = "accept"
  allow_signal_out_of_range   = "20s"
  ap_tx_limit                 = 0
  client_to_client_forwarding = false
  comment                     = "upgrade"
  disabled                    = false
  interface                   = "any"
  mac_address                 = "02:00:00:00:52:01"
  mac_mask                    = "FF:FF:FF:00:00:00"
  private_passphrase          = "tf-acc-upgrade"
  radius_accounting           = false
  signal_range                = "-120..-85"
  ssid_regexp                 = ""
  vlan_id                     = 7
  vlan_mode                   = "use-tag"
}
`,
		importOf: "routeros_capsman_access_list.test", importID: "comment=upgrade",
		change: [2]string{`"-120..-85"`, `"-120..-80"`},
	},
	{
		name: "routeros_capsman_access_list",
		config: `
resource "routeros_capsman_access_list" "minimal" {
  comment = "upgrade-min"
}
`,
		importOf: "routeros_capsman_access_list.minimal", importID: "comment=upgrade-min",
	},
	{
		name: "routeros_capsman_channel",
		config: `
resource "routeros_capsman_channel" "test" {
  name                  = "channel-upgrade"
  band                  = "2ghz-b/g/n"
  comment               = ""
  control_channel_width = "10mhz"
  extension_channel     = "eCee"
  frequency             = [2412]
  reselect_interval     = "1h"
  save_selected         = false
  secondary_frequency   = ["disabled"]
  skip_dfs_channels     = true
  tx_power              = 0
}
`,
		importOf: "routeros_capsman_channel.test", importID: "name=channel-upgrade",
		change: [2]string{"[2412]", "[2412, 2437]"},
	},
	{
		name: "routeros_capsman_configuration",
		config: `
resource "routeros_capsman_channel" "configuration" {
  name = "channel-upgrade-configuration"
}

resource "routeros_capsman_security" "configuration" {
  name = "security-upgrade-configuration"
}

resource "routeros_capsman_configuration" "test" {
  name                 = "configuration-upgrade"
  comment              = ""
  country              = "no_country_set"
  disconnect_timeout   = "1s150ms"
  distance             = "indoors"
  frame_lifetime       = "0.12"
  guard_interval       = "long"
  hide_ssid            = false
  hw_protection_mode   = "rts-cts"
  hw_retries           = 0
  keepalive_frames     = "enabled"
  load_balancing_group = ""
  max_sta_count        = 1
  mode                 = "ap"
  rx_chains            = [1, 3]
  ssid                 = "upgrade"
  tx_chains            = [0, 2]
  channel = {
    config    = routeros_capsman_channel.configuration.name
    frequency = "2412"
  }
  datapath = {
    vlan_id = "7"
  }
  rates = {
    basic = "1Mbps,6Mbps"
  }
  security = {
    config     = routeros_capsman_security.configuration.name
    passphrase = "tf-acc-upgrade"
  }
}
`,
		importOf: "routeros_capsman_configuration.test", importID: "name=configuration-upgrade",
		// Not a removal of the key: v2.24.0 plans nothing for it, and neither does the new code.
		change: [2]string{`"2412"`, `"2437"`},
	},
	{
		name: "routeros_capsman_datapath",
		config: `
resource "routeros_capsman_datapath" "test" {
  name                        = "datapath-upgrade"
  arp                         = "local-proxy-arp"
  bridge                      = "bridge"
  bridge_cost                 = 100
  bridge_horizon              = 200
  client_to_client_forwarding = false
  comment                     = ""
  interface_list              = "static"
  l2mtu                       = 1450
  local_forwarding            = false
  mtu                         = 1500
  vlan_id                     = 101
  vlan_mode                   = "no-tag"
}
`,
		importOf: "routeros_capsman_datapath.test", importID: "name=datapath-upgrade",
		change: [2]string{"= 101", "= 102"},
	},
	{
		name: "routeros_capsman_interface",
		config: `
resource "routeros_capsman_channel" "interface" {
  name = "channel-upgrade-interface"
}

resource "routeros_capsman_interface" "test" {
  name        = "cap-upgrade"
  comment     = ""
  disabled    = true
  mac_address = "02:00:00:00:52:02"
  radio_mac   = "02:00:00:00:52:03"
  channel = {
    config    = routeros_capsman_channel.interface.name
    frequency = "2412"
  }
  security = {
    passphrase = "tf-acc-upgrade"
  }
}
`,
		importOf: "routeros_capsman_interface.test", importID: "name=cap-upgrade",
		change: [2]string{`"2412"`, `"2437"`},
	},
	{
		name: "routeros_capsman_manager",
		config: `
resource "routeros_capsman_manager" "test" {
  enabled                  = true
  ca_certificate           = "auto"
  certificate              = "none"
  package_path             = ""
  require_peer_certificate = false
  upgrade_policy           = "require-same-version"
}
`,
		importOf: "routeros_capsman_manager.test", importID: ".",
		change: [2]string{`certificate              = "none"`, `certificate              = "auto"`},
	},
	{
		name:   "routeros_capsman_manager_interface",
		config: capsManManagerInterfaceUpgrade,
		change: [2]string{"forbid    = true", "forbid    = false"},
	},
	{
		name: "routeros_capsman_provisioning",
		config: `
resource "routeros_capsman_configuration" "provisioning" {
  name = "configuration-upgrade-provisioning"
}

resource "routeros_capsman_provisioning" "test" {
  action               = "create-disabled"
  comment              = "upgrade"
  common_name_regexp   = ""
  disabled             = false
  hw_supported_modes   = ["gn", "an"]
  ip_address_ranges    = []
  master_configuration = routeros_capsman_configuration.provisioning.name
  name_prefix          = "cap-"
  slave_configurations = [routeros_capsman_configuration.provisioning.name]
}
`,
		importOf: "routeros_capsman_provisioning.test", importID: "comment=upgrade",
		change: [2]string{`["gn", "an"]`, `["gn"]`},
	},
	{
		name: "routeros_capsman_rates",
		config: `
resource "routeros_capsman_rates" "test" {
  name              = "rates-upgrade"
  basic             = ["6Mbps", "1Mbps", "5.5Mbps"]
  comment           = ""
  ht_basic_mcs      = ["mcs-7", "mcs-0"]
  ht_supported_mcs  = ["mcs-3", "mcs-8"]
  supported         = ["9Mbps", "2Mbps"]
  vht_basic_mcs     = "none"
  vht_supported_mcs = "mcs0-9,mcs0-7"
}
`,
		importOf: "routeros_capsman_rates.test", importID: "name=rates-upgrade",
		change: [2]string{`["mcs-3", "mcs-8"]`, `["mcs-3"]`},
	},
	{
		name: "routeros_capsman_security",
		config: `
resource "routeros_capsman_security" "test" {
  name                  = "security-upgrade"
  authentication_types  = ["wpa2-psk", "wpa-eap"]
  comment               = ""
  disable_pmkid         = false
  eap_methods           = "eap-tls,passthrough"
  eap_radius_accounting = false
  encryption            = ["tkip", "aes-ccm"]
  group_encryption      = "aes-ccm"
  group_key_update      = "60m"
  passphrase            = "tf-acc-upgrade"
  tls_certificate       = "none"
  tls_mode              = "verify-certificate"
}
`,
		importOf: "routeros_capsman_security.test", importID: "name=security-upgrade",
		change: [2]string{`["tkip", "aes-ccm"]`, `["aes-ccm"]`},
	},
	{
		name: "routeros_interface_wireless_access_list",
		config: `
resource "routeros_interface_wireless_access_list" "test" {
  allow_signal_out_of_range = "10s"
  ap_tx_limit               = 0
  authentication            = true
  comment                   = "upgrade"
  disabled                  = false
  forwarding                = false
  mac_address               = "02:00:00:00:52:04"
  management_protection_key = ""
  private_pre_shared_key    = "tf-acc-upgrade"
  signal_range              = "-100..100"
  time                      = "3h3m-5h,mon,tue,wed,thu,fri"
  vlan_mode                 = "default"
}
`,
		importOf: "routeros_interface_wireless_access_list.test", importID: "comment=upgrade",
		change: [2]string{`"-100..100"`, `"-90..100"`},
	},
	{
		name: "routeros_interface_wireless_access_list",
		config: `
resource "routeros_interface_wireless_access_list" "minimal" {
  comment = "upgrade-min"
}
`,
		importOf: "routeros_interface_wireless_access_list.minimal", importID: "comment=upgrade-min",
	},
	{
		name: "routeros_interface_wireless_cap",
		config: `
resource "routeros_interface_wireless_cap" "test" {
  caps_man_addresses   = ["192.0.2.1"]
  caps_man_names       = []
  discovery_interfaces = ["ether1"]
  enabled              = false
  lock_to_caps_man     = false
  static_virtual       = false
}
`,
		importOf: "routeros_interface_wireless_cap.test", importID: ".",
		change: [2]string{`["192.0.2.1"]`, `["192.0.2.1", "192.0.2.2"]`},
	},
	{
		name: "routeros_interface_wireless_security_profiles",
		config: `
resource "routeros_interface_wireless_security_profiles" "test" {
  name                      = "profile-upgrade"
  authentication_types      = ["wpa2-psk", "wpa-psk"]
  comment                   = ""
  disable_pmkid             = false
  group_key_update          = "300s"
  interim_update            = "0s"
  management_protection_key = ""
  mode                      = "dynamic-keys"
  mschapv2_username         = ""
  radius_eap_accounting     = false
  static_key_0              = ""
  supplicant_identity       = "upgrade"
  wpa_pre_shared_key        = "tf-acc-upgrade"
  wpa2_pre_shared_key       = "tf-acc-upgrade2"
}
`,
		importOf: "routeros_interface_wireless_security_profiles.test", importID: "name=profile-upgrade",
		change: [2]string{`["wpa2-psk", "wpa-psk"]`, `["wpa2-psk"]`},
	},
	{
		name: "routeros_interface_wireless_security_profiles",
		config: `
resource "routeros_interface_wireless_security_profiles" "minimal" {
  name = "profile-upgrade-min"
}
`,
		importOf: "routeros_interface_wireless_security_profiles.minimal", importID: "name=profile-upgrade-min",
	},
}

const capsManManagerInterfaceUpgrade = `
resource "routeros_capsman_manager_interface" "test" {
  comment   = ""
  disabled  = false
  forbid    = true
  interface = "ether2"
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

func TestAccUpgradeWifiWireless(t *testing.T) {
	testAccPreCheck(t)
	skipWithoutWirelessPackage(t)
	testUpgrades(t, wirelessUpgrades)
}

func TestAccUpgradeWifiWirelessImportByID(t *testing.T) {
	testAccPreCheck(t)
	skipWithoutWirelessPackage(t)
	testUpgradeOfImportByID(t, "routeros_capsman_manager_interface", "/caps-man/manager/interface", capsManManagerInterfaceUpgrade, MikrotikItem{
		"forbid": "yes", "interface": "ether2",
	})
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
func testMoveOffline(t *testing.T, typeName, transport string, rows map[string]MikrotikItem, printed MikrotikItem, before, after map[string]cty.Value) map[string]MikrotikItem {
	t.Helper()
	type input struct {
		Rows    map[string]MikrotikItem `json:"rows"`
		Printed MikrotikItem            `json:"printed"`
		Config  recordedObject          `json:"config"`
	}
	type output struct {
		State   recordedObject          `json:"state"`
		Private []byte                  `json:"private"`
		Rows    map[string]MikrotikItem `json:"rows"`
		Sets    []MikrotikItem          `json:"sets"`
	}
	if !isCompared(typeName) {
		return nil
	}
	apply := func(l *life, config cty.Value, want string) {
		t.Helper()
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
	create := func(in input, framework bool) output {
		l := newComparedLife(t, typeName, transport, framework)
		l.router.rows, l.router.always = map[string]MikrotikItem{}, in.Printed
		for id, row := range in.Rows {
			l.router.rows[id] = maps.Clone(row)
		}
		config := argumentsOf(t, l.name, l.r, in.Config)
		apply(l, config, "create")
		apply(l, config, "nothing")
		return asRecorded(t, output{toRecord(l.state), l.private, l.router.rows, l.router.sets})
	}
	framework := newComparedLife(t, typeName, transport, true)
	in := asRecorded(t, input{rows, printed, toRecord(framework.asRecorded().config(before))})
	cases := sdkCases(t, fmt.Sprintf("move %s, %d rows", transport, len(rows)), typeName,
		func(in input) output { return create(in, false) }, func(run func(input) output) { run(in) })
	if len(cases) != 1 {
		t.Fatalf("%d cases", len(cases))
	}
	sdk := cases[0].Out
	created := create(in, true)
	oldRows, oldSets := framework.withoutNew(created.Rows, created.Sets)
	if !reflect.DeepEqual(oldRows, sdk.Rows) || !reflect.DeepEqual(oldSets, sdk.Sets) {
		t.Errorf("a create by the Framework leaves %v, by the SDK %v", oldRows, sdk.Rows)
	} else {
		a, b := stateOfRecord(t, framework.name, framework.r, created.State), stateOfRecord(t, framework.name, framework.r, sdk.State)
		for name := range framework.r.ImpliedType().AttributeTypes() {
			if !samePlan(a.GetAttr(name), b.GetAttr(name)) {
				t.Errorf("after a create %s is %#v in the state, SDK %#v", name, a.GetAttr(name), b.GetAttr(name))
			}
		}
	}

	if len(newAttributes(t, framework.name, framework.r)) != 0 { // the router has the new ones too
		sdk.Rows = created.Rows
	}
	framework.router.rows, framework.router.always = sdk.Rows, printed
	framework.state, framework.private = stateOfRecord(t, framework.name, framework.r, sdk.State), sdk.Private
	if err := framework.read(); err != nil {
		t.Fatal(err)
	}
	config := func(arguments map[string]cty.Value) cty.Value {
		return argumentsOf(t, framework.name, framework.r, asRecorded(t, toRecord(framework.asRecorded().config(arguments))))
	}
	apply(framework, config(before), "nothing")
	apply(framework, config(after), "update")
	apply(framework, config(after), "nothing")
	return framework.router.rows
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

// A wireless interface needs a radio, and an entry of the connect list needs a wireless interface. The SDK adopts the interface
// of a radio and adds a virtual one. The router prints what a real board does.
func TestWirelessInterfaceMovesOffline(t *testing.T) {
	testClearProviderEnv(t)
	printed := MikrotikItem{
		"ampdu-priorities": "0", "amsdu-limit": "8192", "antenna-gain": "3", "area": "", "arp": "enabled", "band": "2ghz-b/g/n",
		"basic-rates-a/g": "6Mbps", "country": "etsi", "default-name": "wlan1", "disabled": "true", "distance": "indoors",
		"frequency": "auto", "hide-ssid": "false", "hw-retries": "7", "interface-type": "virtual", "l2mtu": "1600",
		"mac-address": "D4:01:C3:30:E2:87", "mode": "ap-bridge", "mtu": "1500", "nv2-preshared-key": "", "radio-name": "D401C330E287",
		"running": "false", "rx-chains": "0,1,2", "secondary-frequency": "", "security-profile": "default", "ssid": "MikroTik-30E287",
		"vlan-id": "1", "vlan-mode": "no-tag", "wds-ignore-ssid": "false",
	}
	wireless := func(ssid string) map[string]cty.Value {
		return map[string]cty.Value{
			"name": cty.StringVal("wlan1"), "ssid": cty.StringVal(ssid), "comment": cty.StringVal(""), "area": cty.StringVal(""),
			"disabled": cty.False, "hide_ssid": cty.False, "vlan_id": cty.NumberIntVal(1),
			"basic_rates_ag": cty.SetVal([]cty.Value{cty.StringVal("9Mbps"), cty.StringVal("6Mbps")}),
		}
	}
	for _, transport := range testNames {
		for name, rows := range map[string]map[string]MikrotikItem{
			"physical": {"*1": {".id": "*1", "name": "wlan1", "interface-type": "Atheros AR9300"}},
			"virtual":  {},
		} {
			t.Run(name+"/"+transport, func(t *testing.T) {
				rows := testMoveOffline(t, "routeros_interface_wireless", transport, rows, printed, wireless("a"), wireless("b"))
				if rows == nil {
					return // SDK_ONLY has other resources
				}
				if len(rows) != 1 || rows["*1"]["ssid"] != "b" {
					t.Errorf("the router has %v", rows)
				}
			})
		}
	}
}

func TestWirelessConnectListMovesOffline(t *testing.T) {
	testClearProviderEnv(t)
	printed := MikrotikItem{ // the iw values are from the comment at the resource
		"3gpp": "", "allow-signal-out-of-range": "10s", "area-prefix": "", "connect": "true", "disabled": "false", "interworking": "any",
		"iw-asra": "any", "iw-esr": "any", "iw-hessid": "00:00:00:00:00:00", "iw-hotspot20": "any", "iw-hotspot20-dgaf": "any",
		"iw-internet": "any", "iw-ipv4-availability": "any", "iw-ipv6-availability": "any", "iw-network-type": "wildcard",
		"iw-roaming-ois": "", "iw-uesa": "any", "iw-venue": "any", "mac-address": "00:00:00:00:00:00", "security-profile": "none",
		"signal-range": "-120..120", "ssid": "", "wireless-protocol": "any",
	}
	entry := func(signal string) map[string]cty.Value {
		return map[string]cty.Value{
			"interface": cty.StringVal("wlan1"), "signal_range": cty.StringVal(signal), "comment": cty.StringVal(""),
			"area_prefix": cty.StringVal(""), "allow_signal_out_of_range": cty.StringVal("10000ms"), "connect": cty.True,
			"disabled": cty.False, "mac_address": cty.StringVal("00:00:00:00:00:00"), "three_gpp": cty.StringVal(""),
		}
	}
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			testMoveOffline(t, "routeros_interface_wireless_connect_list", transport, map[string]MikrotikItem{}, printed,
				entry("-100..100"), entry("-90..100"))
		})
	}
}

// A virtual interface is no master, and the state has that right after the update.
func TestCapsManInterfaceMasterFollowsAnUpdate(t *testing.T) {
	testClearProviderEnv(t)
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			l := newLife(t, "routeros_capsman_interface", transport, true)
			update := func(masterInterface string, master bool) {
				t.Helper()
				l.router.always = MikrotikItem{"master": strconv.FormatBool(master)}
				config := l.config(map[string]cty.Value{"name": cty.StringVal("a"), "master_interface": cty.StringVal(masterInterface)})
				_, planned, private, err := l.plan(config)
				if err == nil {
					err = l.apply(planned, private, config)
				}
				if err != nil {
					t.Fatal(err)
				}
				if got := l.state.GetAttr("master"); !got.RawEquals(cty.BoolVal(master)) {
					t.Errorf("the state has %#v, and the router %v", got, master)
				}
			}
			update("none", true)
			update("b", false)
		})
	}
}

// The state has the flag of the router right after an update, so another refresh changes nothing. The last config makes the
// interface a virtual one, which changes master.
func TestAccCapsManInterfaceMasterFollowsAnUpdate(t *testing.T) {
	testAccPreCheck(t)
	skipWithoutWirelessPackage(t)
	config := func(arguments string) string {
		return providerConfig + `
resource "routeros_capsman_interface" "master" {
  name        = "cap-flags-master"
  disabled    = true
  mac_address = "02:00:00:00:52:11"
  radio_mac   = "02:00:00:00:52:12"
}
resource "routeros_capsman_interface" "test" {
  name        = "cap-flags"
  mac_address = "02:00:00:00:52:13"
` + arguments + `
}
`
	}
	configs := []string{
		config("radio_mac = \"02:00:00:00:52:14\"\n  disabled = true"),
		config("radio_mac = \"02:00:00:00:52:14\"\n  disabled = false"),
		config("disabled = false\n  master_interface = routeros_capsman_interface.master.name"),
	}
	const address = "routeros_capsman_interface.test"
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
					if got := s.RootModule().Resources[address].Primary.Attributes["master"]; got != applied["master"] {
						return fmt.Errorf("step %d: master is %q after the update and %q after a refresh", i, applied["master"], got)
					}
					return nil
				}})
			}
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t); testSetTransportEnv(t, transport) },
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/caps-man/interface", "routeros_capsman_interface"),
				Steps:                    steps,
			})
		})
	}
}

// The router fills in these attributes when the configuration does not have them. A change of another argument has to leave the
// same in the state as the next refresh.
func TestAccCapsManDefaultsAfterAnUpdate(t *testing.T) {
	testAccPreCheck(t)
	skipWithoutWirelessPackage(t)
	const basic = `basic = ["9Mbps"]`
	for _, tc := range []struct {
		typeName string
		bodies   []string
	}{
		// interim_update, mac_caching; the last one has the defaults of the router
		{"routeros_capsman_aaa", []string{`called_format = "mac"`, `mac_mode = "as-username-and-password"`, ``}},
		// hide_ssid
		{"routeros_capsman_configuration", []string{`ssid = "a"`, "ssid = \"b\"\n  mode = \"ap\""}},
		// the four mcs attributes; a new object for each, because the router keeps one that is not configured any more
		{"routeros_capsman_rates", []string{`basic = ["6Mbps"]`, basic}},
		{"routeros_capsman_rates", []string{basic, basic + "\n  ht_supported_mcs = [\"mcs-3\"]"}},
		{"routeros_capsman_rates", []string{basic, basic + "\n  ht_basic_mcs = [\"mcs-7\"]"}},
		{"routeros_capsman_rates", []string{basic, basic + "\n  vht_supported_mcs = \"mcs0-7\""}},
		{"routeros_capsman_rates", []string{basic, basic + "\n  vht_basic_mcs = \"mcs0-9\""}},
	} {
		for _, transport := range testNames {
			t.Run(tc.typeName+"/"+transport, func(t *testing.T) {
				address, name := tc.typeName+".test", ""
				if tc.typeName != "routeros_capsman_aaa" {
					name = `name = "capsman-defaults"`
				}
				var steps []resource.TestStep
				for i, body := range tc.bodies {
					applied := map[string]string{}
					steps = append(steps, resource.TestStep{
						Config: providerConfig + fmt.Sprintf("\nresource %q \"test\" {\n  %s\n  %s\n}\n", tc.typeName, name, body),
						Check: func(s *terraform.State) error {
							maps.Copy(applied, s.RootModule().Resources[address].Primary.Attributes)
							return nil
						},
					}, resource.TestStep{RefreshState: true, Check: func(s *terraform.State) error {
						if got := s.RootModule().Resources[address].Primary.Attributes; !maps.Equal(got, applied) {
							return fmt.Errorf("step %d: %v after the update, %v after a refresh", i, applied, got)
						}
						return nil
					}})
				}
				resource.Test(t, resource.TestCase{
					PreCheck:                 func() { testAccPreCheck(t); testSetTransportEnv(t, transport) },
					ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
					Steps:                    steps,
				})
			})
		}
	}
}

// The removal of basic clears it on the router. The state can have null for it until the next refresh, which gives an empty set,
// and neither makes another plan.
func TestCapsManRatesRemovesBasic(t *testing.T) {
	testClearProviderEnv(t)
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			var sent [2][]MikrotikItem
			var rows [2]map[string]MikrotikItem
			for i, library := range []string{"SDK", "Framework"} {
				l := newLife(t, "routeros_capsman_rates", transport, library == "Framework")
				l.router.rows = map[string]MikrotikItem{}
				apply := func(arguments map[string]cty.Value, want string) {
					t.Helper()
					arguments["name"] = cty.StringVal("a")
					config := l.config(arguments)
					action, planned, private, err := l.plan(config)
					if err == nil && action != "nothing" {
						err = l.apply(planned, private, config)
					}
					if err != nil || action != want {
						t.Fatalf("%s: the plan is %q, want %q, error %v", library, action, want, err)
					}
				}
				supported := cty.SetVal([]cty.Value{cty.StringVal("mcs-3")})
				apply(map[string]cty.Value{"basic": cty.SetVal([]cty.Value{cty.StringVal("9Mbps")})}, "create")
				if err := l.read(); err != nil {
					t.Fatal(err)
				}
				apply(map[string]cty.Value{"ht_supported_mcs": supported}, "update")
				if basic := l.state.GetAttr("basic"); !schema.IsZero(basic) {
					t.Errorf("%s: basic is %#v after the update", library, basic)
				}
				apply(map[string]cty.Value{"ht_supported_mcs": supported}, "nothing")
				if err := l.read(); err != nil {
					t.Fatal(err)
				}
				if basic := l.state.GetAttr("basic"); !basic.RawEquals(cty.SetValEmpty(cty.String)) {
					t.Errorf("%s: basic is %#v after the refresh", library, basic)
				}
				apply(map[string]cty.Value{"ht_supported_mcs": supported}, "nothing")
				sent[i], rows[i] = l.router.sets, l.router.rows
			}
			if len(sent[0]) != 1 || !reflect.DeepEqual(sent[0], sent[1]) || !reflect.DeepEqual(rows[0], rows[1]) {
				t.Errorf("the SDK sends %v and leaves %v, the Framework %v and %v", sent[0], rows[0], sent[1], rows[1])
			}
			for _, row := range rows[1] {
				if row["basic"] != "" {
					t.Errorf("the router still has %v", row)
				}
			}
		})
	}
}

// Every step fails if the plan after it is not empty.
func TestAccCapsManRatesRemovesBasic(t *testing.T) {
	testAccPreCheck(t)
	skipWithoutWirelessPackage(t)
	config := func(argument string) string {
		return providerConfig + `
resource "routeros_capsman_rates" "test" {
  name = "rates-basic"
  ` + argument + `
}
`
	}
	const address = "routeros_capsman_rates.test"
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t); testSetTransportEnv(t, transport) },
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/caps-man/rates", "routeros_capsman_rates"),
				Steps: []resource.TestStep{
					{Config: config(`basic = ["9Mbps"]`), Check: resource.TestCheckResourceAttr(address, "basic.#", "1")},
					{Config: config(`ht_supported_mcs = ["mcs-3"]`)},
					{RefreshState: true, Check: resource.TestCheckResourceAttr(address, "basic.#", "0")},
					{Config: config(`ht_supported_mcs = ["mcs-3"]`), PlanOnly: true},
				},
			})
		})
	}
}

func TestLaneWifiIsCovered(t *testing.T) {
	testLaneIsCovered(t, frameworkLaneWifi, slices.Concat(wifiUpgrades, wirelessUpgrades), map[string]string{
		"routeros_interface_wireless":                  "it needs a radio, see TestWirelessInterfaceMovesOffline",
		"routeros_interface_wireless_connect_list":     "it needs a wireless interface, see TestWirelessConnectListMovesOffline",
		"routeros_capsman_manager_interface import":    "TestAccUpgradeWifiWirelessImportByID has it, because only the router knows the id",
		"routeros_interface_wifi_radio_settings":       "the test router answers every set that v2.24.0 can send with \"Not supported\", see TestWifiRadioSettingsMoveOffline",
		"routeros_interface_wifi_sniffer":              "RouterOS has no such settings, so every create, update and import fails",
		"routeros_interface_wifi_network_radio import": "TestAccUpgradeWifiImportByID has it, because only the router knows the id",
	})
}
