package routeros

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testRoutingTableAddress = "routeros_routing_table.test_table"

func TestAccRoutingTableTest_basic(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/routing/table", "routeros_routing_table"),
				Steps: []resource.TestStep{
					{
						Config: testAccRoutingTableConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testRoutingTableAddress),
							resource.TestCheckResourceAttr(testRoutingTableAddress, "name", "to_ISP1"),
						),
					},
					{
						// fib is true by default, and a change of it replaces the table.
						Config: strings.Replace(testAccRoutingTableConfig(), "fib			= false", "", 1),
						Check:  resource.TestCheckResourceAttr(testRoutingTableAddress, "fib", "true"),
					},
				},
			})

		})
	}
}

func testAccRoutingTableConfig() string {
	return providerConfig + `

resource "routeros_routing_table" "test_table" {
	name        = "to_ISP1"
	fib			= false
}
`
}
