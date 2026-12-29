package routeros

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testDatasourceIpAddressesAddress = "data.routeros_ip_addresses.addresses"

func TestAccDatasourceIpAddressesTest_basic(t *testing.T) {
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
						Config: testAccDatasourceIpAddressesConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testDatasourceIpAddressesAddress),
							// A row created in the same configuration must come back.
							resource.TestCheckTypeSetElemNestedAttrs(testDatasourceIpAddressesAddress, "addresses.*", map[string]string{"address": "192.0.2.77/32", "interface": "bridge"}),
						),
					},
				},
			})

		})
	}
}

func testAccDatasourceIpAddressesConfig() string {
	return providerConfig + `

resource "routeros_ip_address" "ds_fixture" {
  address   = "192.0.2.77/32"
  interface = "bridge"
}

data "routeros_ip_addresses" "addresses" {
  depends_on = [routeros_ip_address.ds_fixture]
}
`
}
