package routeros

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testDatasourceInterfaces = "data.routeros_interfaces.interfaces"

func TestAccDatasourceInterfacesTest_basic(t *testing.T) {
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
						Config: testAccDatasourceInterfacesConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testDatasourceInterfaces),
						),
					},
				},
			})

		})
	}
}

func testAccDatasourceInterfacesConfig() string {
	return providerConfig + `

data "routeros_interfaces" "interfaces" {}
`
}
