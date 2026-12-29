package routeros

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testDatasourceInterfaceBridgeFilter = "data.routeros_interface_bridge_filter.rules"

func TestAccDatasourceInterfaceBridgeFilterTest_basic(t *testing.T) {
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
						Config: testAccDatasourceInterfaceBridgeFilterConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testDatasourceInterfaceBridgeFilter),
							// A row created in the same configuration must come back.
							resource.TestCheckTypeSetElemNestedAttrs(testDatasourceInterfaceBridgeFilter, "filters.*", map[string]string{"comment": "tf-ds-bridge-filter", "chain": "forward", "action": "accept"}),
						),
					},
				},
			})

		})
	}
}

func testAccDatasourceInterfaceBridgeFilterConfig() string {
	return providerConfig + `

resource "routeros_interface_bridge_filter" "ds_fixture" {
  chain    = "forward"
  action   = "accept"
  comment  = "tf-ds-bridge-filter"
  disabled = true
}

data "routeros_interface_bridge_filter" "rules" {
  depends_on = [routeros_interface_bridge_filter.ds_fixture]
}
`
}
