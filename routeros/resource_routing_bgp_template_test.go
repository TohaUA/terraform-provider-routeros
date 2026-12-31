package routeros

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testBGPTemplateAddress = "routeros_routing_bgp_template.test"

func TestAccBGPTemplateTest_basic(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/routing/bgp/template", "routeros_routing_bgp_template"),
				Steps: []resource.TestStep{
					{
						Config: testAccBGPTemplateConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testBGPTemplateAddress),
							resource.TestCheckResourceAttr(testBGPTemplateAddress, "name", "test-template"),
						),
					},
				},
			})
		})
	}
}

// The network is unknown in the plan of the second step and then the same as before. The final plan must not change the values
// of the router in this block: Terraform refuses that as "Provider produced inconsistent final plan".
func TestAccBGPTemplateTest_unknownOutput(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			config := func(trigger, comment string) string {
				return providerConfig + fmt.Sprintf(`
resource "terraform_data" "network" {
  input            = "bgp-networks"
  triggers_replace = %q
}

resource "routeros_routing_bgp_template" "unknown" {
  name    = "test-unknown-output"
  as      = 65522
  comment = %q
  output {
    affinity = "alone"
    network  = terraform_data.network.output
  }
}
`, trigger, comment)
			}
			network := resource.TestCheckResourceAttr("routeros_routing_bgp_template.unknown", "output.0.network", "bgp-networks")
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/routing/bgp/template", "routeros_routing_bgp_template"),
				Steps: []resource.TestStep{
					{Config: config("1", "a"), Check: network},
					{Config: config("2", "a"), Check: network},
					{Config: config("3", "b"), Check: network},
				},
			})
		})
	}
}

func testAccBGPTemplateConfig() string {
	return providerConfig + `

resource "routeros_routing_bgp_template" "test" {
  name = "test-template"
  as   = 65521
  input {
	limit_process_routes_ipv4 = 5
	limit_process_routes_ipv6 = 5
  }
  output {
    affinity             = "alone"
    keep_sent_attributes = true
    default_originate    = "never"
  }
  // save_to = "bgp.dump"
}
`
}
