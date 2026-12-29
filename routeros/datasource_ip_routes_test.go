package routeros

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testDatasourceIpRoutes = "data.routeros_ip_routes.routes"

func TestAccDatasourceIpRoutesTest_basic(t *testing.T) {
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
						Config: testAccDatasourceIpRoutesConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testDatasourceIpRoutes),
							// A row created in the same configuration must come back.
							resource.TestCheckTypeSetElemNestedAttrs(testDatasourceIpRoutes, "routes.*", map[string]string{"dst_address": "198.51.100.0/24", "blackhole": "true"}),
						),
					},
				},
			})

		})
	}
}

func testAccDatasourceIpRoutesConfig() string {
	return providerConfig + `

resource "routeros_ip_route" "ds_fixture" {
  dst_address = "198.51.100.0/24"
  gateway     = ""
  blackhole   = true
}

data "routeros_ip_routes" "routes" {
  depends_on = [routeros_ip_route.ds_fixture]
}
`
}
