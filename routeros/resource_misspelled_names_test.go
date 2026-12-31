package routeros

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// misspelledNames are attributes whose Terraform name is not the name of the property in RouterOS (issue #186).
var misspelledNames = []struct {
	typeName, attribute, wrong, wire string
	required                         unsetConfig
	row                              MikrotikItem // the settings of a menu without entries
	value, other                     cty.Value
	printed, printedOther            string
}{
	{
		typeName: "routeros_capsman_access_list", attribute: "mac_mask", wrong: "mac-mask", wire: "mac-address-mask",
		value: cty.StringVal("FF:FF:FF:00:00:00"), other: cty.StringVal("FF:FF:00:00:00:00"),
		printed: "FF:FF:FF:00:00:00", printedOther: "FF:FF:00:00:00:00",
	},
	{
		typeName: "routeros_ip_traffic_flow_ipfix", attribute: "ip_total_lenght", wrong: "ip-total-lenght", wire: "ip-total-length",
		required: unsetConfig{"nat_events": cty.StringVal("false")}, // has a plan of its own if it is not set
		row:      MikrotikItem{"nat-events": "false"},
		value:    cty.StringVal("false"), other: cty.StringVal("true"),
		printed: "false", printedOther: "true",
	},
	{
		typeName: "routeros_system_led", attribute: "modem_signal_treshold", wrong: "modem-signal-treshold", wire: "modem-signal-threshold",
		value: cty.NumberIntVal(-91), other: cty.NumberIntVal(-80),
		printed: "-91", printedOther: "-80",
	},
	{
		typeName: "routeros_wifi_interworking", attribute: "3gpp_raw", wrong: "3gpp-raw", wire: "3gpp-info-raw",
		required: unsetConfig{"name": cty.StringVal("test")},
		value:    cty.StringVal("0a0b"), other: cty.StringVal("0c0d"),
		printed: "0a0b", printedOther: "0c0d",
	},
}

func TestMisspelledNames(t *testing.T) {
	for _, tc := range misspelledNames {
		with := func(value cty.Value) unsetConfig {
			config := unsetConfig{tc.attribute: value}
			maps.Copy(config, tc.required)
			return config
		}
		without := with(cty.NullVal(tc.value.Type()))
		wantRow := func(t *testing.T, core *unsetCore, want string) {
			t.Helper()
			row := core.router.row()
			if _, ok := row[tc.wrong]; ok || row[tc.wire] != want {
				t.Errorf("the router has %v, want %s = %q", row, tc.wire, want)
			}
			if got := core.state.GetAttr(tc.attribute); got.IsNull() {
				t.Errorf("%s is not in the state", tc.attribute)
			}
		}

		t.Run(tc.typeName, func(t *testing.T) {
			t.Run("write and read", func(t *testing.T) {
				forEachResetTransport(t, tc.typeName, ExtraParams{}, tc.row, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
					core.apply(with(tc.value))
					core.read()
					wantRow(t, core, tc.printed)
					core.wantNoChange(with(tc.value))

					core.apply(with(tc.other))
					core.read()
					wantRow(t, core, tc.printedOther)

					core.router.hand(MikrotikItem{tc.wire: tc.printed})
					core.read()
					if got := core.state.GetAttr(tc.attribute); !got.RawEquals(tc.value) {
						t.Errorf("the state has %#v after a change on the router, want %#v", got, tc.value)
					}
				})
			})

			// The state of an older version does not have the value, although the router does.
			t.Run("upgrade", func(t *testing.T) {
				forEachResetTransport(t, tc.typeName, resetRemoved, tc.row, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
					core.apply(without)
					if !core.state.GetAttr(tc.attribute).IsNull() {
						t.Fatal("the old state already has the value")
					}
					core.router.hand(MikrotikItem{tc.wire: tc.printed})
					core.wantNoChange(without)
					wantRow(t, core, tc.printed)
					if got := core.planWarnings(without); got != "" {
						t.Errorf("warnings = %s", got)
					}
				})
			})

			t.Run("reset_removed_attributes", func(t *testing.T) {
				forEachResetTransport(t, tc.typeName, resetRemoved, tc.row, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
					core.apply(with(tc.value))
					core.read()

					if tc.attribute == "3gpp_raw" { // the only one that MikroTik documents an unset for and that is no protection
						core.apply(without)
						core.wantUnset(tc.wire)
						core.wantNoChange(without)
						return
					}
					core.wantNoChange(without)
					wantText(t, core.planWarnings(without), tc.typeName, tc.attribute)
					wantRow(t, core, tc.printed)
				})
			})
		})
	}
}

func TestMisspelledNamesAreInTheResetReference(t *testing.T) {
	resources := Provider().ResourcesMap
	for typeName, key := range map[string]string{
		"routeros_capsman_access_list": "mac_mask",
		"routeros_wifi_interworking":   "3gpp_raw",
	} {
		reset, ok := resetOf(resources[typeName], key, cty.StringVal("x"))
		if !ok || !reset.planned.IsNull() {
			t.Errorf("%s.%s: no unset in the reference, got %+v", typeName, key, reset)
		}
	}
}

// The router has to take the name and print it back. JSON, because 3gpp_raw is not a valid name in HCL.
func TestAccMisspelledNames(t *testing.T) {
	for _, tc := range []struct {
		typeName, menu, attribute, wire string
		wireless                        bool
		filter                          []string
		required                        map[string]any
		values                          []any
		printed                         []string
	}{
		{
			typeName: "routeros_capsman_access_list", menu: "/caps-man/access-list", attribute: "mac_mask", wire: "mac-address-mask",
			wireless: true,
			filter:   []string{"comment=tf-acc-name"}, required: map[string]any{"comment": "tf-acc-name", "mac_address": "02:00:00:00:00:00"},
			values: []any{"FF:FF:FF:00:00:00", "FF:FF:00:00:00:00"}, printed: []string{"FF:FF:FF:00:00:00", "FF:FF:00:00:00:00"},
		},
		{
			typeName: "routeros_ip_traffic_flow_ipfix", menu: "/ip/traffic-flow/ipfix", attribute: "ip_total_lenght", wire: "ip-total-length",
			required: map[string]any{"nat_events": "false"},
			values:   []any{"false", "true"}, printed: []string{"false", "true"},
		},
		{
			typeName: "routeros_wifi_interworking", menu: "/interface/wifi/interworking", attribute: "3gpp_raw", wire: "3gpp-info-raw",
			filter: []string{"name=tf-acc-name"}, required: map[string]any{"name": "tf-acc-name"},
			values: []any{"000700050102f810", "000700050102f820"}, printed: []string{"000700050102F810", "000700050102F820"},
		},
	} {
		config := func(value any) string {
			attributes := map[string]any{tc.attribute: value}
			maps.Copy(attributes, tc.required)
			text, err := json.Marshal(map[string]any{
				"provider": map[string]any{"routeros": map[string]any{"insecure": true}},
				"resource": map[string]any{tc.typeName: map[string]any{"test": attributes}},
			})
			if err != nil {
				t.Fatal(err)
			}
			return string(text)
		}
		t.Run(tc.typeName, func(t *testing.T) {
			if tc.wireless {
				testAccPreCheck(t)
				skipWithoutWirelessPackage(t)
			}
			testAccResetCase(t, func(string) []resource.TestStep {
				var steps []resource.TestStep
				for i, value := range tc.values {
					steps = append(steps,
						resource.TestStep{Config: config(value), Check: testAccMenuHas(tc.menu, tc.filter, MikrotikItem{tc.wire: tc.printed[i]})},
						resource.TestStep{Config: config(value), PlanOnly: true},
					)
				}
				return steps
			}, nil)
		})
	}
}

func TestWifiInterworking3gppRawIgnoresTheCase(t *testing.T) {
	forEachUnsetTransport(t, "routeros_wifi_interworking", func(t *testing.T, core *unsetCore) {
		config := unsetConfig{"name": cty.StringVal("test"), "3gpp_raw": cty.StringVal("000700050102f810")}
		core.apply(config)
		core.router.hand(MikrotikItem{"3gpp-info-raw": "000700050102F810"})
		core.wantNoChange(config)

		config["3gpp_raw"] = cty.StringVal("000700050102f820")
		core.apply(config)
		if got := core.router.row()["3gpp-info-raw"]; got != "000700050102f820" {
			t.Errorf("the router has %q", got)
		}
	})
}

func TestCapsManAccessListMacMaskIgnoresTheCase(t *testing.T) {
	forEachUnsetTransport(t, "routeros_capsman_access_list", func(t *testing.T, core *unsetCore) {
		config := unsetConfig{"mac_mask": cty.StringVal("ff:ff:ff:00:00:00")}
		core.apply(config)
		core.router.hand(MikrotikItem{"mac-address-mask": "FF:FF:FF:00:00:00"})
		core.wantNoChange(config)
	})
}

// No device has shown how RouterOS prints the threshold.
func TestLedThresholdInAnyForm(t *testing.T) {
	without := unsetConfig{"type": cty.StringVal("modem-signal")}
	with := unsetConfig{"type": cty.StringVal("modem-signal"), "modem_signal_treshold": cty.NumberIntVal(-91)}
	null := cty.NullVal(cty.Number)
	for _, tc := range []struct {
		printed string
		want    cty.Value // in the state if it is not configured
	}{
		{"-91", cty.NumberIntVal(-91)}, {"-91dBm", cty.NumberIntVal(-91)}, {"-91 dBm", cty.NumberIntVal(-91)},
		{"", null}, {"none", null}, {"-", null}, {"99999999999999999999", null},
	} {
		forEachUnsetTransport(t, "routeros_system_led", func(t *testing.T, core *unsetCore) {
			core.apply(without)
			core.wantNoChange(without) // the property is missing
			core.router.hand(MikrotikItem{"modem-signal-threshold": tc.printed})
			core.wantNoChange(without)
			core.read()
			if got := core.state.GetAttr("modem_signal_treshold"); !got.RawEquals(tc.want) {
				t.Errorf("%q is %#v in the state, want %#v", tc.printed, got, tc.want)
			}
		})
		forEachUnsetTransport(t, "routeros_system_led", func(t *testing.T, core *unsetCore) {
			core.apply(with)
			core.router.hand(MikrotikItem{"modem-signal-threshold": tc.printed})
			core.wantNoChange(with)
			core.router.hand(MikrotikItem{"modem-signal-threshold": "-80dBm"})
			core.read()
			if got := core.state.GetAttr("modem_signal_treshold"); !got.RawEquals(cty.NumberIntVal(-80)) {
				t.Errorf("the state has %#v after a change on the router", got)
			}
		})
	}
}

// The router in CI has no LED, and RouterOS requires one in a rule. So this only shows that the arguments have the name.
func TestAccLedThresholdName(t *testing.T) {
	testAccPreCheck(t)
	client := configureTestAccClient(t)
	for _, command := range []string{"add", "set"} {
		var arguments []MikrotikItem
		query := MikrotikItem{"request": "child", "path": "system,leds," + command}
		if err := client.SendRequest(crudPost, &URL{Path: "/console/inspect"}, query, &arguments); err != nil {
			t.Fatal(err)
		}
		has := func(name string) bool {
			return slices.ContainsFunc(arguments, func(row MikrotikItem) bool { return row["name"] == name })
		}
		if !has("modem-signal-threshold") || has("modem-signal-treshold") {
			t.Errorf("the arguments of %s are %v", command, arguments)
		}
	}
}
