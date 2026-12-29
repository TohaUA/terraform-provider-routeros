package routeros

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testRoutingBgpVpn = "routeros_routing_bgp_vpn.test"

func TestAccRoutingBgpVpnTest_basic(t *testing.T) {
	t.Parallel()
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/routing/bgp/vpn", "routeros_routing_bgp_vpn"),
				Steps: []resource.TestStep{
					{
						Config: testAccRoutingBgpVpnConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testRoutingBgpVpn),
							resource.TestCheckResourceAttr(testRoutingBgpVpn, "disabled", "false"),
							resource.TestCheckResourceAttr(testRoutingBgpVpn, "label_allocation_policy", "per-vrf"),
							resource.TestCheckResourceAttr(testRoutingBgpVpn, "name", "bgp-mpls-vpn-test"),
							resource.TestCheckResourceAttr(testRoutingBgpVpn, "route_distinguisher", "1.2.3.4:1"),
							resource.TestCheckResourceAttr(testRoutingBgpVpn, "vrf", "main")),
					},
				},
			})

		})
	}
}

func testAccRoutingBgpVpnConfig() string {
	return fmt.Sprintf(`%v

# RouterOS 7.20 moved the BGP AS onto its own instance menu, and /routing/bgp/vpn
# now refuses to be created without one ("missing =instance="), so the test has
# to bring its own rather than relying on a default that no longer exists.
resource "routeros_routing_bgp_instance" "test" {
  as   = "65000"
  name = "bgp-instance-vpn"
}

resource "routeros_routing_bgp_vpn" "test" {
  disabled = false
  export {
    redistribute  = "connected"
    route_targets = ["1:1"]
  }
  import {
    route_targets = ["1:2"]
  }
  instance                = resource.routeros_routing_bgp_instance.test.name
  label_allocation_policy = "per-vrf"
  name                    = "bgp-mpls-vpn-test"
  route_distinguisher     = "1.2.3.4:1"
  vrf                     = "main"
}
`, providerConfig)
}
