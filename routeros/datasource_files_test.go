package routeros

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testDatasourceFiles = "data.routeros_files.files"

func TestAccDatasourceFilesTest_basic(t *testing.T) {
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
						Config: testAccDatasourceFilesConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testDatasourceFiles),
							// A row created in the same configuration must come back.
							resource.TestCheckTypeSetElemNestedAttrs(testDatasourceFiles, "files.*", map[string]string{"name": "tf-ds-fixture.txt"}),
						),
					},
				},
			})

		})
	}
}

func testAccDatasourceFilesConfig() string {
	return providerConfig + `

resource "routeros_file" "ds_fixture" {
  name     = "tf-ds-fixture.txt"
  contents = "tf-ds-fixture"
}

data "routeros_files" "files" {
  depends_on = [routeros_file.ds_fixture]
}
`
}
