package routeros

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

func envConfig(disabled bool, values unsetConfig) unsetConfig {
	config := unsetConfig{"name": cty.StringVal("list"), "key": cty.StringVal("TOKEN"), "disabled": cty.BoolVal(disabled)}
	maps.Copy(config, values)
	return config
}

func secretEnv(secret string, version int64) unsetConfig {
	return unsetConfig{"value_wo": cty.StringVal(secret), "value_wo_version": cty.NumberIntVal(version)}
}

func TestContainerEnvSecret(t *testing.T) {
	plain := unsetConfig{"value": cty.StringVal("plain")}
	forEachUnsetTransport(t, "routeros_container_envs", func(t *testing.T, core *unsetCore) {
		want := func(router, state string) {
			t.Helper()
			if got := core.router.row()["value"]; got != router {
				t.Errorf("the router has %q, want %q", got, router)
			}
			wanted := cty.NullVal(cty.String)
			if state != "" {
				wanted = cty.StringVal(state)
			}
			if got := core.state.GetAttr("value"); !got.RawEquals(wanted) {
				t.Errorf("the state has %#v, want %#v", got, wanted)
			}
			if text := fmt.Sprintf("%#v %s", core.state, core.private); strings.Contains(text, "hidden") {
				t.Errorf("the state has the secret: %s", text)
			}
		}

		core.apply(envConfig(false, secretEnv("hidden-1", 1)))
		want("hidden-1", "")
		core.read()
		want("hidden-1", "")
		core.wantNoChange(envConfig(false, secretEnv("hidden-2", 1)))

		core.apply(envConfig(true, secretEnv("hidden-2", 1)))
		if args, _ := core.router.lastSet(t); args["value"] != "" {
			t.Errorf("an update without a new version sent %v", args)
		}
		want("hidden-1", "")
		core.apply(envConfig(true, secretEnv("hidden-2", 2)))
		want("hidden-2", "")

		core.apply(envConfig(true, plain))
		want("plain", "plain")
		core.wantNoChange(envConfig(true, plain))
		core.apply(envConfig(true, secretEnv("hidden-3", 1)))
		want("hidden-3", "")
		core.wantNoChange(envConfig(true, secretEnv("hidden-3", 1)))
	})
}

// With the setting, a removed attribute is reset. The value that changes to a secret is none.
func TestContainerEnvSecretWithResets(t *testing.T) {
	forEachResetTransport(t, "routeros_container_envs", resetRemoved, nil, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
		core.apply(envConfig(false, unsetConfig{"value": cty.StringVal("plain")}))
		if got := core.planWarnings(envConfig(false, secretEnv("hidden", 1))); got != "" {
			t.Errorf("warnings = %s", got)
		}
		core.apply(envConfig(false, secretEnv("hidden", 1)))
		if got := core.router.row()["value"]; got != "hidden" {
			t.Errorf("the router has %q", got)
		}
	})
}

// A state of an older version has only the value, and an empty one is a value too.
func TestContainerEnvUpgrade(t *testing.T) {
	for _, value := range []string{"UTC", ""} {
		row := MikrotikItem{".id": "*1", "list": "list", "key": "TOKEN", "value": value, "disabled": "false"}
		forEachResetTransport(t, "routeros_container_envs", ExtraParams{}, row, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
			core.upgradeState(map[string]any{"id": "*1", "name": "list", "key": "TOKEN", "value": value, "disabled": false})
			core.wantEmptyPlan(envConfig(false, unsetConfig{"value": cty.StringVal(value)}))
			core.read()
			core.wantEmptyPlan(envConfig(false, unsetConfig{"value": cty.StringVal(value)}))
		})
	}
}

func TestContainerEnvEmptyValue(t *testing.T) {
	forEachUnsetTransport(t, "routeros_container_envs", func(t *testing.T, core *unsetCore) {
		core.apply(envConfig(false, unsetConfig{"value": cty.StringVal("")}))
		if got, ok := core.router.row()["value"]; !ok || got != "" {
			t.Errorf("the router got %q (sent: %v)", got, ok)
		}
		core.wantNoChange(envConfig(false, unsetConfig{"value": cty.StringVal("")}))
	})
}

func TestContainerEnvSecretAfterAFailedUpdate(t *testing.T) {
	for name, before := range map[string]unsetConfig{
		"from a value": {"value": cty.StringVal("plain")}, "from a secret": secretEnv("first", 1),
	} {
		for _, lost := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, lost %v", name, lost), func(t *testing.T) {
				forEachUnsetTransport(t, "routeros_container_envs", func(t *testing.T, core *unsetCore) {
					next := envConfig(false, secretEnv("hidden", 2))
					core.apply(envConfig(false, before))
					core.router.lost, core.router.reject = lost, !lost
					if _, err := core.tryApply(next); err == nil {
						t.Fatal("the update did not fail")
					} else if strings.Contains(err.Error(), "hidden") {
						t.Errorf("the error has the secret: %v", err)
					}
					core.router.lost, core.router.reject = false, false
					core.read()
					if text := fmt.Sprintf("%#v", core.state); strings.Contains(text, "hidden") || strings.Contains(text, "first") {
						t.Errorf("the state has the secret: %s", text)
					}
					core.apply(next)
					if got := core.router.row()["value"]; got != "hidden" {
						t.Errorf("the router has %q", got)
					}
					core.wantNoChange(next)
				})
			})
		}
	}
}

func TestContainerEnvSecretWithAnIgnoredVersion(t *testing.T) {
	forEachUnsetTransport(t, "routeros_container_envs", func(t *testing.T, core *unsetCore) {
		core.apply(envConfig(false, unsetConfig{"value": cty.StringVal("plain")}))
		core.ignoreChanges = []string{"value_wo_version"}
		if _, err := core.tryApply(envConfig(false, secretEnv("hidden", 1))); err == nil || !strings.Contains(err.Error(), "ignore_changes") {
			t.Errorf("error = %v", err)
		}
		if got := core.router.row()["value"]; got != "plain" {
			t.Errorf("the router has %q", got)
		}
		if got := core.state.GetAttr("value"); !got.RawEquals(cty.StringVal("plain")) {
			t.Errorf("the state has %#v", got)
		}
	})
}

func TestOnlyTheValueOfAVariableIsHiddenInErrors(t *testing.T) {
	const text = "invalid value 0x0g at code 43"
	if got := hideSensitiveValues(text, MikrotikItem{"code": "43", "value": "0x0g"}); got != text {
		t.Errorf("a DHCP option: %s", got)
	}
	if got := hideSensitiveValues(text, MikrotikItem{"key": "A", "value": "0x0g"}); strings.Contains(got, "0x0g") {
		t.Errorf("a variable: %s", got)
	}
}

func TestContainerEnvValueIsNotLogged(t *testing.T) {
	if words := redactAPIWords([]string{"/container/envs/add", "=key=A", "=value=hidden"}); slices.Contains(words, "=value=hidden") {
		t.Errorf("the API log has %v", words)
	}
	if logged := redactJSON([]byte(`{"key":"A","value":"hidden"}`)); strings.Contains(logged, "hidden") {
		t.Errorf("the REST log has %s", logged)
	}
}

func TestWarningOfARemovedMapKey(t *testing.T) {
	const summary = "Keys removed from an inline map"
	all := map[string]string{"bridge": "b1", "vlan_id": "10"}
	for typeName, names := range map[string][]string{
		"routeros_capsman_configuration": {"channel", "datapath", "rates", "security"},
		"routeros_capsman_interface":     {"channel", "configuration", "datapath", "rates", "security"},
	} {
		for _, name := range names {
			t.Run(typeName+"/"+name, func(t *testing.T) {
				forEachUnsetTransport(t, typeName, func(t *testing.T, core *unsetCore) {
					config := func(keys map[string]string) unsetConfig {
						c := unsetConfig{"name": cty.StringVal("a")}
						if keys != nil {
							c[name] = stringMap(keys)
						}
						return c
					}
					core.apply(config(all))
					if got := core.planWarnings(config(all)); got != "" {
						t.Errorf("warnings without a change: %s", got)
					}
					removed := config(map[string]string{"bridge": "b1"})
					if got := core.planWarnings(removed); !strings.Contains(got, summary) || !strings.Contains(got, ": "+name+".vlan_id. ") {
						t.Errorf("warnings = %q", got)
					}
					core.wantNoChange(removed)
					if got := core.planWarnings(config(map[string]string{"bridge": "b2"})); !strings.Contains(got, name+".vlan_id") {
						t.Errorf("warnings of a plan with another change = %q", got)
					}
					// The removal of a whole attribute is described in the documentation of the provider.
					if got := core.planWarnings(config(nil)); got != "" {
						t.Errorf("warnings without the map: %s", got)
					}
					unknown := config(nil)
					unknown[name] = cty.UnknownVal(cty.Map(cty.String))
					if got := core.planWarnings(unknown); got != "" {
						t.Errorf("warnings of an unknown map: %s", got)
					}
				})
			})
		}
	}
}

// With reset_removed_attributes the plan resets the key, or has the warning of that setting.
func TestNoSecondWarningWithResets(t *testing.T) {
	forEachResetTransport(t, "routeros_capsman_configuration", resetRemoved, nil, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
		config := func(keys map[string]string) unsetConfig {
			return unsetConfig{"name": cty.StringVal("a"), "datapath": stringMap(keys)}
		}
		core.apply(config(map[string]string{"bridge": "b1", "vlan_id": "10"}))
		if got := core.planWarnings(config(map[string]string{"bridge": "b1"})); strings.Contains(got, "inline map") {
			t.Errorf("warnings = %s", got)
		}
	})
}

// Up to v2.25.2 it was a number.
func TestWifiNetworkTransitionCount(t *testing.T) {
	const name = "steering_transition_request_count"
	row := MikrotikItem{".id": "*1", "ssid": "a", "steering.transition-request-count": "3"}
	forEachResetTransport(t, "routeros_interface_wifi_network", ExtraParams{}, row, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
		config := func(count string) unsetConfig {
			return unsetConfig{"ssid": cty.StringVal("a"), name: cty.StringVal(count)}
		}
		core.upgradeState(map[string]any{"id": "*1", "ssid": "a", name: 3})
		core.wantEmptyPlan(config("3"))
		core.read()
		core.wantEmptyPlan(config("3"))
		core.wantEmptyPlan(unsetConfig{"ssid": cty.StringVal("a")})
		for _, count := range []string{"unlimited", "0"} {
			core.apply(config(count))
			if got := core.router.row()["steering.transition-request-count"]; got != count {
				t.Errorf("the router has %q, want %q", got, count)
			}
			core.wantNoChange(config(count))
		}
	})
}

func TestAccWifiNetworkTransitionCount(t *testing.T) {
	arguments := func(count string) string {
		return "  ssid = \"tf-acc-count\"\n  comment = \"tf-acc-count\"\n  disabled = true\n  steering_transition_request_count = " + count
	}
	testAccSteps(t, providerConfig, "routeros_interface_wifi_network", "/interface/wifi/network", "comment=tf-acc-count",
		accStep{arguments("3"), MikrotikItem{"steering.transition-request-count": "3"}, ""},
		accStep{arguments(`"unlimited"`), MikrotikItem{"steering.transition-request-count": "unlimited"}, ""},
		accStep{arguments(`"0"`), MikrotikItem{"steering.transition-request-count": "0"}, ""})
}

// Needs the container package.
func TestAccContainerEnvSecret(t *testing.T) {
	testAccContainerPreCheck(t)
	const name = "routeros_container_envs.test"
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			step := func(arguments, value string, state resource.TestCheckFunc) resource.TestStep {
				return resource.TestStep{
					Config: fmt.Sprintf("%s\nresource \"routeros_container_envs\" \"test\" {\n  name = \"tf-acc-secret\"\n  key = \"TOKEN\"\n  %s\n}\n", providerConfig, arguments),
					Check: resource.ComposeTestCheckFunc(state, func(s *terraform.State) error {
						return testAccMenuHas("/container/envs", []string{"list=tf-acc-secret"}, MikrotikItem{"value": value})(s)
					}),
				}
			}
			hidden := resource.TestCheckNoResourceAttr(name, "value")
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testSetTransportEnv(t, transport) },
				TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/container/envs", "routeros_container_envs"),
				Steps: []resource.TestStep{
					{
						Config: providerConfig + `
resource "routeros_container_envs" "test" {
  name = "tf-acc-secret"
  key  = "TOKEN"
}`,
						ExpectError: regexp.MustCompile("value,value_wo"),
					},
					step("value_wo = \"example-one\"\n  value_wo_version = 1", "example-one", hidden),
					step("value_wo = \"example-two\"\n  value_wo_version = 2", "example-two", hidden),
					step(`value = "UTC"`, "UTC", resource.TestCheckResourceAttr(name, "value", "UTC")),
					{ResourceName: name, ImportState: true, ImportStateVerify: true},
					step("value_wo = \"example-three\"\n  value_wo_version = 1", "example-three", hidden),
				},
			})
		})
	}
}
