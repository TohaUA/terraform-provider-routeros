package routeros

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testDatasourceSystemResource = "data.routeros_system_resource.data"

func TestAccDatasourceSystemResourceTest_basic(t *testing.T) {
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
						Config: testAccDatasourceSystemResourceConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testDatasourceSystemResource),
							resource.TestCheckResourceAttrWith(testDatasourceSystemResource, "version", func(value string) error {
								// "7.25.3" or "7.25.3 (stable)": compare the version alone.
								reported, _, _ := strings.Cut(value, " ")
								if reported == "" {
									return fmt.Errorf("the router reported no version")
								}
								if want := os.Getenv("ROS_VERSION"); want != "" && reported != want {
									return fmt.Errorf("version %q, want %q", value, want)
								}
								return nil
							}),
						),
					},
				},
			})

		})
	}
}

func testAccDatasourceSystemResourceConfig() string {
	return providerConfig + `

data "routeros_system_resource" "data" {}
`
}
