package routeros

import (
	"context"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// What RouterOS 7.25.3 and 7.26rc4 print for a steering value.
var steeringForms = []struct{ attribute, configured, printed string }{
	{"transition_request_count", "0", "0"},
	{"transition_request_count", "unlimited", "unlimited"},
	{"transition_request_period", "90", "1m30s"},
	{"transition_request_period", "00:00:07", "7s"},
	{"transition_request_period", "0", "0s"},
	{"transition_threshold_time", "60s", "1m"},
	{"transition_time", "1d", "1d"},
	{"transition_time", "0s", "immediate"},
	{"transition_time", "immediate", "immediate"},
	{"transition_time", "unlimited", "unlimited"},
}

func TestWifiSteeringForms(t *testing.T) {
	for _, tc := range steeringForms {
		t.Run(tc.attribute+"="+tc.configured, func(t *testing.T) {
			forEachUnsetTransport(t, "routeros_wifi_steering", func(t *testing.T, core *unsetCore) {
				config := unsetConfig{"name": cty.StringVal("example"), tc.attribute: cty.StringVal(tc.configured)}
				core.apply(config)
				wire := SnakeToKebab(tc.attribute)
				if got := core.router.row()[wire]; got != tc.configured {
					t.Errorf("the router got %q, want %q", got, tc.configured)
				}
				core.router.hand(MikrotikItem{wire: tc.printed})
				core.wantNoChange(config)

				config[tc.attribute] = cty.StringVal("5")
				core.apply(config)
				if got := core.router.row()[wire]; got != "5" {
					t.Errorf("the router has %q after an update, want 5", got)
				}

				config[tc.attribute] = cty.StringVal("")
				core.apply(config)
				core.wantUnset(wire)
				core.wantNoChange(config)
			})
		})
	}
}

func TestWifiPropertiesRefuseWrongValues(t *testing.T) {
	for attribute, values := range map[string][]string{
		"transition_request_count":  {"-1", "4294967295", "infinity", "1.5"}, // RouterOS prints 4294967295 as unlimited
		"transition_request_period": {"-5s", "500ms", "immediate", "4294967295"},
		"transition_threshold_time": {"1.5s", "unlimited"},
		"transition_time":           {"500ms", "never"}, // RouterOS makes 0s out of 500ms
	} {
		for _, value := range values {
			if _, errs := ResourceWifiSteering().Schema[attribute].ValidateFunc(value, attribute); len(errs) == 0 {
				t.Errorf("%s = %q is accepted", attribute, value)
			}
		}
	}
}

func TestWifiSteeringZeroAndFalse(t *testing.T) {
	forEachUnsetTransport(t, "routeros_wifi_steering", func(t *testing.T, core *unsetCore) {
		config := unsetConfig{"name": cty.StringVal("example"), "transition_threshold": cty.NumberIntVal(0), "probe_delay_2g": cty.False}
		core.apply(config)
		if row := core.router.row(); row["transition-threshold"] != "0" || row["2g-probe-delay"] != "false" {
			t.Errorf("the router has %v", row)
		}
		core.wantNoChange(config)
	})
}

// The properties of RouterOS 7.26.
var wifi726 = []struct {
	typeName, attribute, wire, value string
	base                             unsetConfig
}{
	{"routeros_wifi_datapath", "batman_adv", "batman-adv", "none", unsetConfig{"name": cty.StringVal("example")}},
	{"routeros_interface_wifi_network", "datapath_batman_adv", "datapath.batman-adv", "none", unsetConfig{"ssid": cty.StringVal("example")}},
	{"routeros_interface_wifi_radio_settings", "default_country", "default-country", "Netherlands", unsetConfig{}},
}

func TestWifi726PropertiesNeed726(t *testing.T) {
	for _, tc := range wifi726 {
		t.Run(tc.typeName, func(t *testing.T) {
			core := newUnsetCore(t, "REST", tc.typeName, &unsetRouter{})
			for _, value := range []cty.Value{cty.NullVal(cty.String), cty.StringVal(tc.value), cty.StringVal(""), cty.UnknownVal(cty.String)} {
				for version, refused := range map[string]bool{"7.25.3": !value.IsNull(), "7.26": false, "": false} {
					core.server.provider.SetMeta(&RestClient{Version: version, Transport: TransportREST})
					config := maps.Clone(tc.base)
					config[tc.attribute] = value
					resp, err := core.server.PlanResourceChange(context.Background(), core.planRequest(config))
					if err != nil {
						t.Fatal(err)
					}
					err = unsetErrors(resp.Diagnostics)
					if (err != nil) != refused || err != nil && !strings.Contains(err.Error(), tc.attribute+" requires RouterOS 7.26 or later") {
						t.Errorf("%#v on RouterOS %q: %v", value, version, err)
					}
				}
			}
		})
	}
}

// A router that goes back to 7.25 loses the property, and refuses it even in an unset.
func TestWifi726PropertiesAfterADowngrade(t *testing.T) {
	for _, tc := range wifi726 {
		t.Run(tc.typeName, func(t *testing.T) {
			forEachUnsetTransport(t, tc.typeName, func(t *testing.T, core *unsetCore) {
				config := func(changed bool) unsetConfig {
					config := maps.Clone(tc.base)
					switch {
					case tc.attribute == "default_country":
						config["wifi_band"] = cty.StringVal(map[bool]string{false: "5GHz", true: "2.4GHz"}[changed])
					case changed:
						config["comment"] = cty.StringVal("changed")
					}
					return config
				}
				if tc.attribute == "default_country" {
					core.router.rows["*1"] = MikrotikItem{} // the settings always exist
				}
				with := config(false)
				with[tc.attribute] = cty.StringVal(tc.value)
				core.apply(with)

				core.router.hand(MikrotikItem{"!" + tc.wire: ""})
				core.router.hook = func(_ string, args map[string]string) (string, bool) {
					for name := range args {
						if strings.TrimPrefix(name, "!") == tc.wire {
							return "unknown parameter " + tc.wire, true
						}
					}
					return "", false
				}
				core.apply(config(true))
				core.wantNoChange(config(true))
			})
		})
	}
}

// The same with -refresh=false: the state still has the value.
func TestWifi726PropertiesAfterADowngradeWithoutRefresh(t *testing.T) {
	for _, tc := range wifi726 {
		t.Run(tc.typeName, func(t *testing.T) {
			forEachUnsetTransport(t, tc.typeName, func(t *testing.T, core *unsetCore) {
				if tc.attribute == "default_country" {
					core.router.rows["*1"] = MikrotikItem{}
				}
				with := maps.Clone(tc.base)
				with[tc.attribute] = cty.StringVal(tc.value)
				core.apply(with)
				core.server.provider.SetMeta(oldRouter{core.server.provider.Meta().(Client)})

				planned, private := core.plan(tc.base)
				resp, err := core.server.ApplyResourceChange(context.Background(), &tfprotov6.ApplyResourceChangeRequest{
					TypeName: tc.typeName, PriorState: core.pack(core.state), PlannedState: core.pack(planned), PlannedPrivate: private,
					Config: core.pack(core.object(tc.base)),
				})
				if err == nil {
					err = unsetErrors(resp.Diagnostics)
				}
				if err != nil {
					t.Fatal(err)
				}
				for _, args := range core.router.sets {
					if _, ok := args["!"+tc.wire]; ok {
						t.Errorf("the update sent %v", args)
					}
				}
			})
		})
	}
}

// oldRouter says that it runs RouterOS 7.25.3.
type oldRouter struct{ Client }

func (oldRouter) GetRouterOSVersion() string { return "7.25.3" }

// v2.24.0 did not read these, so its state has none of them, whatever the router has.
func TestWifiPropertiesUnknownToTheConfiguration(t *testing.T) {
	for typeName, tc := range map[string]struct {
		config unsetConfig
		row    MikrotikItem
	}{
		"routeros_wifi_steering": {unsetConfig{"name": cty.StringVal("example")}, MikrotikItem{
			"2g-probe-delay": "true", "transition-request-count": "unlimited", "transition-request-period": "5s",
			"transition-threshold": "-70", "transition-threshold-time": "9s", "transition-time": "immediate"}},
		"routeros_wifi_access_list":       {unsetConfig{"comment": cty.StringVal("example")}, MikrotikItem{"days": "sun,mon", "multi-passphrase-group": "group"}},
		"routeros_wifi_datapath":          {wifi726[0].base, MikrotikItem{"batman-adv": "none"}},
		"routeros_interface_wifi_network": {wifi726[1].base, MikrotikItem{"datapath.batman-adv": "none"}},
	} {
		t.Run(typeName, func(t *testing.T) {
			forEachUnsetTransport(t, typeName, func(t *testing.T, core *unsetCore) {
				core.apply(tc.config)
				core.router.hand(tc.row)
				core.wantNoChange(tc.config)

				changed := maps.Clone(tc.config)
				changed["comment"] = cty.StringVal("changed")
				core.apply(changed)
				args, _ := core.router.lastSet(t)
				for wire := range tc.row {
					_, sent := args[wire]
					if _, unset := args["!"+wire]; sent || unset {
						t.Errorf("an unrelated update sent %s: %v", wire, args)
					}
				}
			})
		})
	}
}

type wifiPropertyCase struct {
	typeName, menu, base string
	filter               []string
	importID             string
	steps                []wifiPropertyStep
}

type wifiPropertyStep struct {
	arguments string
	want      MikrotikItem // an empty value: the router does not print the property
}

func testAccWifiProperties(t *testing.T, tc wifiPropertyCase) {
	name := tc.typeName + ".test"
	has := func(want MikrotikItem) resource.TestCheckFunc {
		return func(*terraform.State) error {
			rows, err := ReadItemsFiltered(slices.Clone(tc.filter), tc.menu, testAccProvider.Meta().(Client))
			if err != nil {
				return err
			}
			if len(*rows) != 1 {
				return fmt.Errorf("%s has %d rows for %v", tc.menu, len(*rows), tc.filter)
			}
			for property, value := range want {
				if got, ok := (*rows)[0][property]; got != value || ok != (value != "") {
					return fmt.Errorf("%s has %s=%q (printed: %v), want %q", tc.menu, property, got, ok, value)
				}
			}
			return nil
		}
	}
	testAccResetCase(t, func(string) []resource.TestStep {
		var steps []resource.TestStep
		for i, step := range tc.steps {
			action := plancheck.ResourceActionUpdate
			if i == 0 {
				action = plancheck.ResourceActionCreate
			}
			steps = append(steps, resource.TestStep{
				Config: providerConfig + fmt.Sprintf("resource %q \"test\" {\n%s%s}\n", tc.typeName, tc.base, step.arguments),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, action)},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: has(step.want),
			})
			if i == 1 { // it has the values in the form of the router
				steps = append(steps, resource.TestStep{ResourceName: name, ImportState: true, ImportStateId: tc.importID, ImportStateVerify: true})
			}
		}
		return steps
	}, nil)
}

func TestAccWifiSteeringProperties(t *testing.T) {
	testAccWifiProperties(t, wifiPropertyCase{
		typeName: "routeros_wifi_steering", menu: "/interface/wifi/steering", filter: []string{"name=tf-acc-steering"},
		base: "  name = \"tf-acc-steering\"\n",
		steps: []wifiPropertyStep{
			{`
  probe_delay_2g            = false
  transition_request_count  = "0"
  transition_request_period = "90"
  transition_threshold      = 0
  transition_threshold_time = "00:00:07"
  transition_time           = "0s"
`, MikrotikItem{"2g-probe-delay": "false", "transition-request-count": "0", "transition-request-period": "1m30s",
				"transition-threshold": "0", "transition-threshold-time": "7s", "transition-time": "immediate"}},
			{`
  probe_delay_2g            = true
  transition_request_count  = "unlimited"
  transition_request_period = "30s"
  transition_threshold      = -80
  transition_threshold_time = "10s"
  transition_time           = "unlimited"
`, MikrotikItem{"2g-probe-delay": "true", "transition-request-count": "unlimited", "transition-request-period": "30s",
				"transition-threshold": "-80", "transition-threshold-time": "10s", "transition-time": "unlimited"}},
			{"", MikrotikItem{"2g-probe-delay": "", "transition-request-count": "", "transition-request-period": "",
				"transition-threshold": "", "transition-threshold-time": "", "transition-time": ""}},
		},
	})
}

func TestAccWifiAccessListProperties(t *testing.T) {
	testAccWifiProperties(t, wifiPropertyCase{
		typeName: "routeros_wifi_access_list", menu: "/interface/wifi/access-list", filter: []string{"comment=tf-acc-access-list"},
		base: "  comment = \"tf-acc-access-list\"\n",
		steps: []wifiPropertyStep{
			{"  time = \"8h-17h\"\n  days = [\"wed\", \"sun\"]\n  multi_passphrase_group = \"tf-acc-one\"\n",
				MikrotikItem{"days": "sun,wed", "multi-passphrase-group": "tf-acc-one"}},
			{"  time = \"8h-17h\"\n  days = [\"mon\"]\n  multi_passphrase_group = \"tf-acc-two\"\n",
				MikrotikItem{"days": "mon", "multi-passphrase-group": "tf-acc-two"}},
			{"  time = \"8h-17h\"\n", MikrotikItem{"days": "", "multi-passphrase-group": "", "time": "8h-17h"}},
		},
	})
}

func TestAccRouterOS726WifiProperties(t *testing.T) {
	testAccRequire726(t)
	for name, tc := range map[string]wifiPropertyCase{
		"datapath": {
			typeName: "routeros_wifi_datapath", menu: "/interface/wifi/datapath", filter: []string{"name=tf-acc-datapath"},
			base: "  name = \"tf-acc-datapath\"\n",
			steps: []wifiPropertyStep{
				{"", MikrotikItem{"batman-adv": ""}},
				{"  batman_adv = \"none\"\n", MikrotikItem{"batman-adv": "none"}},
				{"", MikrotikItem{"batman-adv": ""}},
			},
		},
		"network": {
			typeName: "routeros_interface_wifi_network", menu: "/interface/wifi/network", filter: []string{"comment=tf-acc-network"},
			base: "  comment = \"tf-acc-network\"\n  ssid = \"tf-acc-network\"\n  disabled = true\n",
			steps: []wifiPropertyStep{
				{"", MikrotikItem{"datapath.batman-adv": ""}},
				{"  datapath_batman_adv = \"none\"\n", MikrotikItem{"datapath.batman-adv": "none"}},
				{"", MikrotikItem{"datapath.batman-adv": ""}},
			},
		},
		"radio settings": {
			typeName: "routeros_interface_wifi_radio_settings", menu: "/interface/wifi/radio/settings", importID: ".",
			steps: []wifiPropertyStep{
				{"  default_country = \"Latvia\"\n", MikrotikItem{"default-country": "Latvia"}},
				{"  default_country = \"Netherlands\"\n", MikrotikItem{"default-country": "Netherlands"}},
				{"", MikrotikItem{"default-country": ""}},
			},
		},
	} {
		t.Run(name, func(t *testing.T) { testAccWifiProperties(t, tc) })
	}
}

// On 7.25 the plan refuses them.
func TestAccWifi726PropertiesOn725(t *testing.T) {
	if !strings.HasPrefix(os.Getenv("ROS_VERSION"), "7.25") {
		t.Skip("needs a RouterOS 7.25 router")
	}
	testAccResetCase(t, func(string) []resource.TestStep {
		var steps []resource.TestStep
		for _, tc := range wifi726 {
			base := map[string]string{"routeros_wifi_datapath": "name = \"tf-acc\"", "routeros_interface_wifi_network": "ssid = \"tf-acc\""}[tc.typeName]
			steps = append(steps, resource.TestStep{
				Config:      providerConfig + fmt.Sprintf("resource %q \"test\" {\n  %s\n  %s = %q\n}\n", tc.typeName, base, tc.attribute, tc.value),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(tc.attribute + `\s+requires\s+RouterOS\s+7\.26`),
			})
		}
		return steps
	}, nil)
}
