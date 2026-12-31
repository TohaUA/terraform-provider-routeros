package routeros

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

const testIpTrafficFlowIpfix = "routeros_ip_traffic_flow_ipfix.test"

func TestAccIpTrafficFlowIpfixTest_basic(t *testing.T) {
	t.Parallel()
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{
					{
						Config: testAccIpTrafficFlowIpfixConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testIpTrafficFlowIpfix),
							resource.TestCheckResourceAttr(testIpTrafficFlowIpfix, "nat_events", "true"),
							resource.TestCheckResourceAttr(testIpTrafficFlowIpfix, "dst_port", "false"),
						),
					},
					{
						Config: testAccIpTrafficFlowIpfixConfigRollback(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testIpTrafficFlowIpfix),
							resource.TestCheckResourceAttr(testIpTrafficFlowIpfix, "nat_events", "false"),
							resource.TestCheckResourceAttr(testIpTrafficFlowIpfix, "dst_port", "true"),
						),
					},
				},
			})

		})
	}
}

func testAccIpTrafficFlowIpfixConfig() string {
	return fmt.Sprintf(`%v

resource "routeros_ip_traffic_flow_ipfix" "test" {
  nat_events = true
  dst_port   = false
}
`, providerConfig)
}

func testAccIpTrafficFlowIpfixConfigRollback() string {
	return fmt.Sprintf(`%v

resource "routeros_ip_traffic_flow_ipfix" "test" {
  nat_events = false
  dst_port   = true
}
`, providerConfig)
}

// natEventsRouter prints nat-events always, ignores its unset and refuses an empty value, as RouterOS 7.25.3 and 7.26rc4 do.
func natEventsRouter() *unsetRouter {
	router := &unsetRouter{rows: map[string]MikrotikItem{"*1": {"nat-events": "false", "dst-port": "true"}}}
	router.hook = func(command string, args map[string]string) (string, bool) {
		delete(args, "!nat-events")
		if value, ok := args["nat-events"]; ok && command == "set" && value == "" {
			return "invalid value of nat-events, must be either yes or no", true
		}
		return "", false
	}
	return router
}

func TestIpfixNatEventsWithoutConfiguration(t *testing.T) {
	testTransports(t, func(t *testing.T, transport string) {
		core := newUnsetCore(t, transport, "routeros_ip_traffic_flow_ipfix", natEventsRouter())
		want := func(value string) {
			t.Helper()
			if got := core.router.row()["nat-events"]; got != value {
				t.Errorf("nat-events = %q on the router, want %q", got, value)
			}
		}

		without := unsetConfig{"dst_port": cty.StringVal("true")}
		core.apply(without)
		core.wantNoChange(without)

		with := unsetConfig{"dst_port": cty.StringVal("true"), "nat_events": cty.StringVal("true")}
		core.apply(with)
		want("true")
		core.wantNoChange(with)

		core.apply(without)
		want("false")
		core.wantNoChange(without)

		empty := unsetConfig{"dst_port": cty.StringVal("true"), "nat_events": cty.StringVal("")}
		core.wantNoChange(empty)
		core.apply(unsetConfig{"dst_port": cty.StringVal("false"), "nat_events": cty.StringVal("")})
		want("false")
	})
}

// The same, live. In v2.24.0 the first of these plans is never empty, and the removal has no effect.
func TestAccIpTrafficFlowIpfixNatEvents(t *testing.T) {
	const menu = "/ip/traffic-flow/ipfix"
	config := func(arguments string) string {
		return providerConfig + "resource \"routeros_ip_traffic_flow_ipfix\" \"test\" {\n  dst_port = true\n" + arguments + "}\n"
	}
	step := func(arguments string, action plancheck.ResourceActionType, want string) resource.TestStep {
		return resource.TestStep{
			Config: config(arguments),
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(testIpTrafficFlowIpfix, action)},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
			Check: testAccMenuHas(menu, nil, MikrotikItem{"nat-events": want}),
		}
	}
	testAccResetCase(t, func(string) []resource.TestStep {
		return []resource.TestStep{
			step("", plancheck.ResourceActionCreate, "false"),
			step("  nat_events = true\n", plancheck.ResourceActionUpdate, "true"),
			step("", plancheck.ResourceActionUpdate, "false"),
			step("", plancheck.ResourceActionNoop, "false"),
			{ResourceName: testIpTrafficFlowIpfix, ImportState: true, ImportStateId: ".", ImportStateVerify: true},
		}
	}, nil)
}

// An existing configuration without nat_events. v2.24.0 plans the same change again after each apply.
func TestAccUpgradeIpfixWithoutNatEvents(t *testing.T) {
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "tohaua")
			config := providerConfig + "resource \"routeros_ip_traffic_flow_ipfix\" \"test\" {\n  dst_port = true\n}\n"
			released := map[string]resource.ExternalProvider{"routeros": {Source: "TohaUA/routeros", VersionConstraint: releasedVersion}}
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, transport)
				},
				Steps: []resource.TestStep{
					// The router keeps this setting after a destroy, so an earlier test can have left it on.
					{ExternalProviders: released, Config: strings.Replace(config, "dst_port", "nat_events = false\n  dst_port", 1)},
					{ExternalProviders: released, Config: config, ExpectNonEmptyPlan: true},
					{
						ProtoV6ProviderFactories: testAccProtoV6ProviderFactories, Config: config,
						ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{noChange{}, plancheck.ExpectEmptyPlan()}},
					},
				},
			})
		})
	}
}
