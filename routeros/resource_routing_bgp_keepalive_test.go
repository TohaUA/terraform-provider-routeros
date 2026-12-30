package routeros

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const testKeepalive = "keepalive-time"

// forEachBGPKeepalive runs the test for both resources and transports, with reset_removed_attributes off and on.
func forEachBGPKeepalive(t *testing.T, test func(t *testing.T, core *unsetCore, config func(more unsetConfig) unsetConfig, reset bool)) {
	for _, typeName := range []string{"routeros_routing_bgp_connection", "routeros_routing_bgp_template"} {
		for _, reset := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/reset %v", typeName, reset), func(t *testing.T) {
				forEachResetTransport(t, typeName, ExtraParams{ResetRemovedAttributes: reset}, nil, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
					test(t, core, func(more unsetConfig) unsetConfig {
						c := unsetConfig{"name": cty.StringVal("bgp1"), "as": cty.StringVal("65550")}
						for block := range onSDK(core.resource).CoreConfigSchema().BlockTypes {
							c[block] = cty.ListValEmpty(core.block.AttributeType(block).ElementType())
						}
						maps.Copy(c, more)
						return c
					}, reset)
				})
			})
		}
	}
}

// createBGP creates the object. RouterOS always reports a property of the output group, the fake router needs one by hand.
func createBGP(core *unsetCore, config unsetConfig) {
	core.t.Helper()
	core.apply(config)
	core.router.hand(MikrotikItem{"output.add-path": "none"})
	core.read()
}

func TestBGPKeepaliveIsNotSentUnlessConfigured(t *testing.T) {
	forEachBGPKeepalive(t, func(t *testing.T, core *unsetCore, config func(unsetConfig) unsetConfig, _ bool) {
		createBGP(core, config(nil))
		if value, ok := core.router.row()[testKeepalive]; ok {
			t.Errorf("the new object has %s=%q", testKeepalive, value)
		}
		core.wantNoChange(config(nil))

		core.apply(config(unsetConfig{"hold_time": cty.StringVal("1m")}))
		args, unset := core.router.lastSet(t)
		if value, ok := args[testKeepalive]; ok || slices.Contains(unset, testKeepalive) {
			t.Errorf("the update sent %s=%q, unset %v", testKeepalive, value, unset)
		}
	})
}

// Up to 2.23 the provider sent 3m on its own, so the state has a value that the configuration never had.
func TestBGPKeepaliveOfTheOldDefault(t *testing.T) {
	forEachBGPKeepalive(t, func(t *testing.T, core *unsetCore, config func(unsetConfig) unsetConfig, _ bool) {
		createBGP(core, config(nil))
		core.router.hand(MikrotikItem{testKeepalive: "3m"})
		core.read()
		if got := core.state.GetAttr("keepalive_time"); !got.RawEquals(cty.StringVal("3m")) {
			t.Fatalf("keepalive_time = %#v in the state", got)
		}
		core.wantNoChange(config(nil))

		// The provider sends the value from the state again, as it does for every attribute, so the router keeps it.
		core.apply(config(unsetConfig{"comment": cty.StringVal("changed")}))
		if got := core.router.row()[testKeepalive]; got != "3m" {
			t.Errorf("the router has %q", got)
		}
		core.wantNoChange(config(unsetConfig{"comment": cty.StringVal("changed")}))
	})
}

func TestBGPKeepaliveConfiguredAndRemoved(t *testing.T) {
	for _, value := range []string{"4m", "3m"} {
		t.Run(value, func(t *testing.T) {
			forEachBGPKeepalive(t, func(t *testing.T, core *unsetCore, config func(unsetConfig) unsetConfig, reset bool) {
				with := config(unsetConfig{"keepalive_time": cty.StringVal(value)})
				createBGP(core, with)
				if got := core.router.row()[testKeepalive]; got != value {
					t.Fatalf("the router has %q", got)
				}
				core.wantNoChange(with)

				if reset {
					core.apply(config(nil))
					core.wantUnset(testKeepalive)
					core.wantNoChange(config(nil))
					return
				}
				core.wantNoChange(config(nil))
				core.apply(config(unsetConfig{"comment": cty.StringVal("changed")}))
				if got := core.router.row()[testKeepalive]; got != value {
					t.Errorf("the router has %q", got)
				}
			})
		})
	}
}

// An empty string is the way back to the value of RouterOS without the provider setting.
func TestBGPKeepaliveEmptyValueUnsets(t *testing.T) {
	forEachBGPKeepalive(t, func(t *testing.T, core *unsetCore, config func(unsetConfig) unsetConfig, _ bool) {
		createBGP(core, config(nil))
		core.router.hand(MikrotikItem{testKeepalive: "3m"})
		empty := config(unsetConfig{"keepalive_time": cty.StringVal("")})
		core.apply(empty)
		core.wantUnset(testKeepalive)
		core.wantNoChange(empty)
		core.wantNoChange(config(nil))
	})
}

// testAccNoKeepalive checks that the row with the name has no keepalive-time, also none that RouterOS made up.
func testAccNoKeepalive(menu, name string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		row, err := testAccWifiRow(menu, name)
		if value, ok := row[testKeepalive]; err == nil && ok {
			err = fmt.Errorf("%s %s has %s=%q", menu, name, testKeepalive, value)
		}
		return err
	}
}

func TestAccBGPKeepalive(t *testing.T) {
	const name = "tf-acc-keepalive"
	for typeName, tc := range map[string]struct{ menu, required string }{
		"routeros_routing_bgp_connection": {"/routing/bgp/connection", `
  instance = routeros_routing_bgp_instance.test.name
  local {
    role = "ebgp"
  }
  remote {
    address = "192.0.2.1"
  }
`},
		"routeros_routing_bgp_template": {"/routing/bgp/template", ""},
	} {
		config := func(attributes string) string {
			return providerConfig + fmt.Sprintf(`
resource "routeros_routing_bgp_instance" "test" {
  as   = "65550"
  name = "%[1]s"
}
resource "%[2]s" "test" {
  name = "%[1]s"
  as   = "65550"
%[3]s%[4]s
}
`, name, typeName, tc.required, attributes)
		}
		t.Run(typeName, func(t *testing.T) {
			testAccResetCase(t, func(string) []resource.TestStep {
				return []resource.TestStep{
					{Config: config(`hold_time = "1m"`), Check: testAccNoKeepalive(tc.menu, name)},
					// The state and the router as an older version of the provider left them.
					{
						Config: config(`keepalive_time = "3m"`),
						Check:  testAccMenuHas(tc.menu, []string{"name=" + name}, MikrotikItem{testKeepalive: "3m"}),
					},
					{Config: config(""), PlanOnly: true},
					{
						Config: config(`comment = "changed"`),
						Check:  testAccMenuHas(tc.menu, []string{"name=" + name}, MikrotikItem{testKeepalive: "3m"}),
					},
					{
						Config: config(`keepalive_time = ""`),
						ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
							plancheck.ExpectResourceAction(typeName+".test", plancheck.ResourceActionUpdate),
						}},
						Check: testAccNoKeepalive(tc.menu, name),
					},
					{Config: config(""), PlanOnly: true},
				}
			}, testCheckResourceDestroy(tc.menu, typeName))
		})
	}
}
