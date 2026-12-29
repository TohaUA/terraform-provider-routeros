package routeros

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testIPFirewallMangle = "routeros_ip_firewall_mangle.data"

func TestAccIPFirewallMangleTest_basic(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/ip/firewall/mangle", "routeros_ip_firewall_mangle"),
				Steps: []resource.TestStep{
					{
						Config: testAccIPFirewallMangleConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testIPFirewallMangle),
							resource.TestCheckResourceAttr(testIPFirewallMangle, "chain", "prerouting"),
							resource.TestCheckResourceAttr(testIPFirewallMangle, "action", "mark-connection"),
							resource.TestCheckResourceAttr(testIPFirewallMangle, "new_connection_mark", "test-mark"),
						),
					},
				},
			})

		})
	}
}

func testAccIPFirewallMangleConfig() string {
	return providerConfig + `

resource "routeros_ip_firewall_mangle" "data" {
	chain = "prerouting"	
	action = "mark-connection"
	new_connection_mark = "test-mark"
	comment = "new-mangle-rule"
}

`
}
