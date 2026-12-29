package routeros

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testCapsManProvisioningAddress = "routeros_capsman_provisioning.test_provisioning"

func TestAccCapsManProvisioningTest_basic(t *testing.T) {
	t.Skip("legacy wireless/CAPsMAN v1 requires the optional wireless package not installed on RouterOS 7.25 CHR")

	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/caps-man/provisioning", "routeros_capsman_provisioning"),
				Steps: []resource.TestStep{
					{
						Config: testAccCapsManProvisioningConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testCapsManProvisioningAddress),
							resource.TestCheckResourceAttr(testCapsManProvisioningAddress, "name_prefix", "cap-"),
						),
					},
				},
			})

		})
	}
}

func testAccCapsManProvisioningConfig() string {
	return providerConfig + `

resource "routeros_capsman_configuration" "test_configuration" {
	name = "cfg1"
}

resource "routeros_capsman_provisioning" "test_provisioning" {
	master_configuration = "cfg1"
	action               = "create-disabled"
	name_prefix          = "cap-"

	depends_on = [
		routeros_capsman_configuration.test_configuration,
	]
}

`
}
