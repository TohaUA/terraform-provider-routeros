package routeros

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testDatasourceIpArp = "data.routeros_ip_arp.data"

func TestAccDatasourceIpArpTest_basic(t *testing.T) {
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
						Config: testAccDatasourceIpArpConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testDatasourceIpArp),
							// A row created in the same configuration must come back.
							resource.TestCheckTypeSetElemNestedAttrs(testDatasourceIpArp, "data.*", map[string]string{"address": "192.0.2.78", "mac_address": "00:11:22:33:44:77"}),
						),
					},
				},
			})

		})
	}
}

func testAccDatasourceIpArpConfig() string {
	return providerConfig + `

resource "routeros_ip_arp" "ds_fixture" {
  address     = "192.0.2.78"
  interface   = "bridge"
  mac_address = "00:11:22:33:44:77"
}

data "routeros_ip_arp" "data" {
  depends_on = [routeros_ip_arp.ds_fixture]
}
`
}
