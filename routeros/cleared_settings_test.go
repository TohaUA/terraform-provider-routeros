package routeros

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// clearedValues has a value for every attribute of clearedWhenMissing. A false or a 0 is no example: the planner takes it for none.
var clearedValues = map[string]cty.Value{
	"afc": cty.True, "antenna_gain": cty.NumberIntVal(3), "arp": cty.StringVal("disabled"), "authentication_types": testTextSet("wpa2-psk"), "band": cty.StringVal("2ghz-ax"),
	"batman_adv": cty.StringVal("none"), "beacon_interval": cty.StringVal("200ms"), "beacon_protection": cty.StringVal("enabled"), "bridge": cty.StringVal("bridge"),
	"bridge_cost": cty.StringVal("10"), "bridge_horizon": cty.StringVal("1"), "chains": cty.SetVal([]cty.Value{cty.NumberIntVal(1)}), "client_isolation": cty.True,
	"connect_group": cty.StringVal("a"), "connect_priority": cty.StringVal("1"), "country": cty.StringVal("Latvia"), "deprioritize_unii_3_4": cty.True,
	"dh_groups": cty.SetVal([]cty.Value{cty.NumberIntVal(19)}), "disable_pmkid": cty.True, "disable_running_check": cty.True, "distance": cty.StringVal("1"),
	"dtim_period": cty.NumberIntVal(3), "eap_accounting": cty.True, "eap_anonymous_identity": cty.StringVal("a"), "eap_certificate_mode": cty.StringVal("verify-certificate"),
	"eap_methods": testTextSet("peap"), "eap_username": cty.StringVal("a"), "encryption": testTextSet("ccmp"), "frequency": cty.ListVal([]cty.Value{cty.StringVal("2437")}),
	"ft": cty.True, "ft_mobility_domain": cty.StringVal("0xADC4"), "ft_nas_identifier": cty.StringVal("abcd"), "ft_over_ds": cty.True, "ft_preserve_vlanid": cty.True,
	"ft_r0_key_lifetime": cty.StringVal("1h"), "ft_reassociation_deadline": cty.StringVal("10s"), "group_encryption": cty.StringVal("gcmp"), "group_key_update": cty.StringVal("1d"),
	"hide_ssid": cty.True, "hw_protection_mode": cty.StringVal("rts-cts"), "installation": cty.StringVal("indoor"), "interface_list": cty.StringVal("all"),
	"l2mtu": cty.NumberIntVal(1500), "management_encryption": cty.StringVal("gmac"), "management_protection": cty.StringVal("required"), "manager": cty.StringVal("local"),
	"max_clients": cty.NumberIntVal(5), "mode": cty.StringVal("ap"), "mtu": cty.NumberIntVal(1400), "multicast_enhance": cty.StringVal("enabled"),
	"neighbor_group": cty.ListVal([]cty.Value{cty.StringVal("a")}), "preamble_puncturing": cty.StringVal("yes"), "probe_delay_2g": cty.True, "qos_classifier": cty.StringVal("priority"),
	"reselect_interval": cty.StringVal("1h"), "reselect_time": cty.StringVal("01:00:00..01:30:00"), "rrm": cty.True, "sae_anti_clogging_threshold": cty.StringVal("5"),
	"sae_max_failure_rate": cty.StringVal("40"), "sae_pwe": cty.StringVal("both"), "secondary_frequency": cty.ListVal([]cty.Value{cty.StringVal("5180")}),
	"skip_dfs_channels": cty.StringVal("all"), "ssid": cty.StringVal("a"), "station_roaming": cty.True, "traffic_processing": cty.StringVal("on-cap"),
	"transition_request_count": cty.StringVal("3"), "transition_request_period": cty.StringVal("30s"), "transition_threshold": cty.NumberIntVal(-80),
	"transition_threshold_time": cty.StringVal("10s"), "transition_time": cty.StringVal("30s"), "tx_chains": cty.SetVal([]cty.Value{cty.NumberIntVal(1)}),
	"tx_power": cty.NumberIntVal(10), "vlan_id": cty.StringVal("100"), "width": cty.StringVal("20mhz"), "wnm": cty.True, "wps": cty.StringVal("disable"),
}

func testTextSet(values ...string) cty.Value {
	var set []cty.Value
	for _, value := range values {
		set = append(set, cty.StringVal(value))
	}
	return cty.SetVal(set)
}

// What was unset on the router outside Terraform is a change, and the next apply puts it back.
func TestClearedSettingsAreRestored(t *testing.T) {
	for typeName, r := range Provider().ResourcesMap {
		if !strings.HasPrefix(resourceMenu(r), "/interface/wifi") {
			continue // see TestClearedRoutingSettingsAreRestored
		}
		for _, name := range clearedWhenMissing[resourceMenu(r)] {
			if r.Schema[name] == nil {
				t.Errorf("%s has no %s", typeName, name)
				continue
			}
			value, known := clearedValues[name]
			if r.Schema[name].Type == schema.TypeMap {
				value, known = stringMap(map[string]string{"config": "a"}), true
			}
			if !known {
				t.Errorf("no value for %s %s", typeName, name)
				continue
			}
			t.Run(typeName+"/"+name, func(t *testing.T) {
				testClearedIsRestored(t, typeName, name, func(*unsetCore) (base, more unsetConfig) {
					return unsetConfig{"name": cty.StringVal("a")}, unsetConfig{name: value}
				})
			})
		}
	}
}

func testClearedIsRestored(t *testing.T, typeName, name string, configs func(core *unsetCore) (base, more unsetConfig)) {
	forEachUnsetTransport(t, typeName, func(t *testing.T, core *unsetCore) {
		core.router.always = nil
		base, more := configs(core)
		config := maps.Clone(base)
		maps.Copy(config, more)
		core.apply(base)
		keep := slices.Collect(maps.Keys(core.router.row()))
		keep = slices.DeleteFunc(keep, func(wire string) bool { return slices.Contains(clearedWires(core, name), wire) })
		core.apply(config)
		core.wantNoChange(config)
		want := maps.Clone(core.router.row())

		clearRow(core, keep...)
		if maps.Equal(core.router.row(), want) {
			t.Fatalf("nothing to clear in %v", want)
		}
		core.read()
		if r := core.resource.Schema[name]; core.state.GetAttr(name).IsNull() && r.Default == nil && !r.Required { // protectWifi7Inputs has a 0 or a false for some, which the plan then removes
			core.wantNoChange(base)
		}
		if planned, _ := core.plan(config); planned.RawEquals(core.state) {
			t.Fatalf("the plan is empty, the state has %#v", core.state.GetAttr(name))
		}
		core.apply(config)
		if got := core.router.row(); !maps.Equal(got, want) {
			t.Errorf("the router has %v, want %v", got, want)
		}
		core.wantNoChange(config)
	})
}

// clearedWires are the router names of an attribute with a default, which are also in the row of the base configuration.
func clearedWires(core *unsetCore, name string) []string {
	r := core.resource
	if r.Schema[name].Default == nil && !r.Schema[name].Required {
		return nil
	}
	return []string{wireName(r.Schema, name)}
}

func clearRow(core *unsetCore, keep ...string) {
	core.router.mu.Lock()
	defer core.router.mu.Unlock()
	for _, row := range core.router.rows {
		maps.DeleteFunc(row, func(name, _ string) bool { return name != ".id" && !slices.Contains(keep, name) })
	}
}

func TestClearedInlineSettings(t *testing.T) {
	forEachUnsetTransport(t, "routeros_wifi_configuration", func(t *testing.T, core *unsetCore) {
		config := unsetConfig{"name": cty.StringVal("a"), "channel": stringMap(map[string]string{"frequency": "2437", "width": "20mhz"}),
			"steering": stringMap(map[string]string{"2g_probe_delay": "true"})}
		core.apply(config)
		for _, keep := range [][]string{{"name"}, {"name", "channel.width"}} {
			core.wantNoChange(config)
			clearRow(core, keep...)
			core.read()
			if planned, _ := core.plan(config); planned.RawEquals(core.state) {
				t.Errorf("with %v left, the plan is empty", keep)
				continue
			}
			core.apply(config)
			if row := core.router.row(); row["channel.frequency"] != "2437" || row["channel.width"] != "20mhz" || row["steering.2g-probe-delay"] != "true" {
				t.Errorf("the router has %v", row)
			}
		}
	})
}

// An empty value can be an unset for RouterOS, and without a restore the plan must become empty.
func TestEmptyWifiSettingsStayInTheState(t *testing.T) {
	blank := cty.ListVal([]cty.Value{cty.StringVal("")})
	for _, tc := range []struct {
		typeName, name string
		value          cty.Value
	}{
		{"routeros_wifi_configuration", "channel", stringMap(map[string]string{"config": ""})},
		{"routeros_wifi_configuration", "datapath", stringMap(map[string]string{"bridge": ""})},
		{"routeros_wifi", "configuration", stringMap(map[string]string{"ssid": ""})},
		{"routeros_wifi_channel", "frequency", blank}, {"routeros_wifi_channel", "secondary_frequency", blank}, {"routeros_wifi_steering", "neighbor_group", blank},
		{"routeros_wifi_configuration", "ssid", cty.StringVal("")}, {"routeros_wifi_configuration", "hide_ssid", cty.False},
		{"routeros_wifi_configuration", "antenna_gain", cty.NumberIntVal(0)},
	} {
		t.Run(tc.typeName+"/"+tc.name, func(t *testing.T) {
			forEachUnsetTransport(t, tc.typeName, func(t *testing.T, core *unsetCore) {
				core.router.always = nil
				config := unsetConfig{"name": cty.StringVal("a"), tc.name: tc.value}
				core.apply(config)
				clearRow(core, "name")
				core.read()
				core.wantNoChange(config)
			})
		})
	}
}

type versionRouter struct {
	Client
	version string
}

func (r versionRouter) GetRouterOSVersion() string { return r.version }

func TestClearedSettingsNeedAProbedVersion(t *testing.T) {
	forEachUnsetTransport(t, "routeros_wifi_channel", func(t *testing.T, core *unsetCore) {
		client := core.server.provider.Meta().(Client)
		config := unsetConfig{"name": cty.StringVal("a"), "width": cty.StringVal("20mhz")}
		for version, cleared := range map[string]bool{"7.24.2": false, "7.25": true, "7.25.3": true, "7.26": true} {
			core.server.provider.SetMeta(versionRouter{client, version})
			core.apply(config)
			core.router.hand(MikrotikItem{"width": "20mhz"})
			core.read()
			clearRow(core, "name")
			core.read()
			if got := core.state.GetAttr("width").IsNull(); got != cleared {
				t.Errorf("RouterOS %s: cleared %v, want %v", version, got, cleared)
			}
		}
	})
}

// RouterOS can hide a secret, and nothing shows that it prints these others, so a reply without them proves nothing.
func TestUnprovenSettingsStayInTheState(t *testing.T) {
	for _, tc := range []struct {
		typeName, name string
		value          cty.Value
	}{
		{"routeros_wifi_configuration", "security", stringMap(map[string]string{"passphrase": "example-only"})},
		{"routeros_wifi_configuration", "security", stringMap(map[string]string{"eap_password": "example-only", "ft": "true"})},
		{"routeros_wifi_configuration", "security", stringMap(map[string]string{"eap_tls_certificate": "ca"})},
		{"routeros_wifi", "configuration", stringMap(map[string]string{"rx_chains": "0"})},
		{"routeros_wifi_configuration", "aaa", stringMap(map[string]string{"called_format": "S"})},
		{"routeros_wifi_configuration", "interworking", stringMap(map[string]string{"hessid": "02:00:00:00:00:01"})},
		{"routeros_wifi_security", "multi_passphrase_group", cty.StringVal("a")},
		{"routeros_wifi_security", "owe_transition_interface", cty.StringVal("a")},
	} {
		t.Run(tc.typeName+"/"+tc.name, func(t *testing.T) {
			forEachUnsetTransport(t, tc.typeName, func(t *testing.T, core *unsetCore) {
				core.router.always = nil
				config := unsetConfig{"name": cty.StringVal("a"), tc.name: tc.value}
				core.apply(config)
				clearRow(core, "name")
				core.read()
				core.wantNoChange(config)
			})
		})
	}
}

const clearedWifi = `
resource "routeros_wifi_channel" "test" {
  name                = "tf-acc-cleared"
  band                = "5ghz-ax"
  frequency           = ["5180"]
  secondary_frequency = ["disabled"]
  skip_dfs_channels   = "disabled"
  width               = "20mhz"
}
resource "routeros_wifi_security" "test" {
  name                  = "tf-acc-cleared"
  authentication_types  = ["wpa2-psk", "wpa3-psk"]
  connect_priority      = "0"
  disable_pmkid         = true
  ft                    = true
  ft_over_ds            = false
  group_key_update      = "1d"
  management_protection = "allowed"
  wps                   = "disable"
}
resource "routeros_wifi_datapath" "test" {
  name             = "tf-acc-cleared"
  bridge_cost      = "10"
  client_isolation = true
  interface_list   = "all"
  vlan_id          = "100"
}
resource "routeros_wifi_steering" "test" {
  name = "tf-acc-cleared"
  rrm  = true
  wnm  = false
}
resource "routeros_wifi_configuration" "test" {
  name         = "tf-acc-cleared"
  antenna_gain = 3
  channel      = { config = routeros_wifi_channel.test.name, width = "20mhz" }
  country      = "Latvia"
  hide_ssid    = false
  manager      = "local"
  max_clients  = 5
  mode         = "ap"
  security     = { config = routeros_wifi_security.test.name, ft = "true" }
  ssid         = "tf-acc-cleared"
}
resource "routeros_wifi" "test" {
  name                  = "tf-acc-cleared"
  mld_name              = "tf-acc-cleared"
  mac_address           = "02:00:00:00:77:01"
  disabled              = true
  arp                   = "enabled"
  configuration         = { config = routeros_wifi_configuration.test.name, ssid = "tf-acc-other" }
  disable_running_check = false
  l2mtu                 = 1560
  mtu                   = 1400
}
`

func TestAccClearedWifiSettings(t *testing.T) {
	filters := map[string]string{}
	for _, typeName := range []string{"routeros_wifi", "routeros_wifi_channel", "routeros_wifi_configuration", "routeros_wifi_datapath",
		"routeros_wifi_security", "routeros_wifi_steering"} {
		filters[typeName+".test"] = "name=tf-acc-cleared"
	}
	testAccCleared(t, clearedWifi, filters, resource.TestStep{ResourceName: "routeros_wifi_security.test", ImportState: true,
		ImportStateId: "name=tf-acc-cleared", ImportStateVerify: true})
}

// settingsOf leaves out what RouterOS reports about the entry, such as .about and inactive: it changes on its own.
func settingsOf(r *schema.Resource, row MikrotikItem) MikrotikItem {
	settings := maps.Clone(row)
	maps.DeleteFunc(settings, func(wire, _ string) bool {
		attribute := r.Schema[KebabToSnake(wire)]
		return strings.HasPrefix(wire, ".") && wire != ".id" || attribute != nil && attribute.Computed && !attribute.Optional
	})
	return settings
}

// testAccCleared creates config, unsets every listed setting of the resources on the router, and wants the plan to show each
// resource and the apply to restore it. filters has a query that finds the entry of each resource.
func testAccCleared(t *testing.T, config string, filters map[string]string, more ...resource.TestStep) {
	testAccResetCase(t, func(string) []resource.TestStep {
		config := providerConfig + config
		before := map[string]MikrotikItem{}
		resources := Provider().ResourcesMap
		of := func(address string) *schema.Resource {
			typeName, _, _ := strings.Cut(address, ".")
			return resources[typeName]
		}
		clearAll := func() {
			client, err := testAccActionClient()
			if err != nil {
				t.Fatal(err)
			}
			for address, row := range before {
				r, unset := of(address), MikrotikItem{}
				menu := resourceMenu(r)
				for _, name := range clearedWhenMissing[menu] {
					block, element, inBlock := strings.Cut(name, ".")
					for wire := range row {
						prop, _, _ := strings.Cut(wire, ".")
						isElement := r.Schema[block].Type == schema.TypeMap && prop == SnakeToKebab(block)
						if isElement || inBlock && wire == block+"."+SnakeToKebab(element) || !inBlock && wire == wireName(r.Schema, name) {
							unset["!"+wire] = ""
						}
					}
				}
				if len(unset) == 0 {
					t.Errorf("%s printed nothing to clear: %v", address, row)
					continue
				}
				if _, err := UpdateItem(&ItemId{Id, row.GetID(Id)}, menu, unset, client); err != nil {
					t.Errorf("%s: %v", address, err)
				}
			}
		}
		var saved, same []resource.TestCheckFunc
		var changes []plancheck.PlanCheck
		for address, filter := range filters {
			menu := resourceMenu(of(address))
			saved = append(saved, testRow(menu, filter, func(row MikrotikItem) error { before[address] = row; return nil }))
			same = append(same, testRow(menu, filter, func(row MikrotikItem) error {
				got, want := settingsOf(of(address), row), settingsOf(of(address), before[address])
				if !maps.Equal(got, want) {
					return fmt.Errorf("%s has %v, want %v", address, got, want)
				}
				return nil
			}))
			changes = append(changes, plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate))
		}
		return append([]resource.TestStep{
			{Config: config, Check: resource.ComposeAggregateTestCheckFunc(saved...)},
			{Config: config, PlanOnly: true},
			{PreConfig: clearAll, Config: config, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: changes}, Check: resource.ComposeAggregateTestCheckFunc(same...)},
			{Config: config, PlanOnly: true},
		}, more...)
	}, nil)
}
