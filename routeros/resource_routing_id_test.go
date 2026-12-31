package routeros

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testRoutingId = "routeros_routing_id.test"

func TestAccRoutingIdTest_basic(t *testing.T) {
	t.Parallel()
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/routing/id", "routeros_routing_id"),
				Steps: []resource.TestStep{
					{
						Config: testAccRoutingIdConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testRoutingId),
							resource.TestCheckResourceAttr(testRoutingId, "name", "router-id-test"),
							resource.TestCheckResourceAttr(testRoutingId, "router_id", "10.10.10.10"),
							resource.TestCheckResourceAttr(testRoutingId, "select_dynamic_id", "any"),
						),
					},
				},
			})

		})
	}
}

func testAccRoutingIdConfig() string {
	return fmt.Sprintf(`%v

resource "routeros_routing_id" "test" {
  name              = "router-id-test"
  router_id         = "10.10.10.10"
  select_dynamic_id = "any"
}
`, providerConfig)
}

func TestRoutingIdUnset(t *testing.T) {
	forEachUnsetTransport(t, "routeros_routing_id", func(t *testing.T, core *unsetCore) {
		name := cty.StringVal("a")
		core.apply(unsetConfig{"name": name, "router_id": cty.StringVal("192.0.2.1"), "select_dynamic_id": cty.StringVal("any"),
			"select_from_vrf": cty.StringVal("main")})
		core.apply(unsetConfig{"name": name})
		core.wantUnset("id", "select-dynamic-id", "select-from-vrf")
		core.wantNoChange(unsetConfig{"name": name})
	})
}

func TestAccRoutingIdTest_unset(t *testing.T) {
	const menu, name, address = "/routing/id", "routeros_routing_id", "routeros_routing_id.unset"
	config := func(rest string) string {
		return `
resource "` + name + `" "unset" {
  name = "tf-acc-unset"
` + rest + `
}
`
	}
	unset := func(wires ...string) resource.TestCheckFunc {
		return testRow(menu, "name=tf-acc-unset", func(row MikrotikItem) error {
			for _, wire := range wires {
				if value, ok := row[wire]; ok {
					return fmt.Errorf("the router still has %s=%q", wire, value)
				}
			}
			return nil
		})
	}
	testLiveSteps(t, menu, name,
		resource.TestStep{Config: config("  select_from_vrf = \"\""), Check: unset("select-from-vrf")},
		resource.TestStep{Config: config("  router_id = \"192.0.2.1\"\n  select_dynamic_id = \"any\"\n  select_from_vrf = \"main\"")},
		resource.TestStep{Config: config("  select_dynamic_id = \"any\"\n  select_from_vrf = \"main\""), Check: resource.ComposeTestCheckFunc(
			unset("id"), resource.TestMatchResourceAttr(address, "dynamic_id", regexp.MustCompile(`^\d+\.\d+\.\d+\.\d+$`)))},
		resource.TestStep{Config: config(""), Check: unset("id", "select-dynamic-id", "select-from-vrf")},
	)
}
