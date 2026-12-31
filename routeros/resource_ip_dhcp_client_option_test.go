package routeros

import (
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testIpDhcpClientOptionAddress = "routeros_ip_dhcp_client_option.test_dhcp"

func TestAccIpDhcpClientOptionTest_basic(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/ip/dhcp-client/option", "routeros_ip_dhcp_client_option"),
				Steps: []resource.TestStep{
					{
						Config: testAccIpDhcpClientOptionConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testIpDhcpClientOptionAddress),
							resource.TestCheckResourceAttr(testIpDhcpClientOptionAddress, "name", "my-dhcp-option"),
							resource.TestCheckResourceAttr(testIpDhcpClientOptionAddress, "code", "60"),
						),
					},
				},
			})

		})
	}
}

func testAccIpDhcpClientOptionConfig() string {
	return providerConfig + `

resource "routeros_ip_dhcp_client_option" "test_dhcp" {
	name = "my-dhcp-option"
	code = 60
  }

`
}

// raw-value is read-only on the router.
func TestDhcpClientOptionValueIsChanged(t *testing.T) {
	forEachUnsetTransport(t, "routeros_ip_dhcp_client_option", func(t *testing.T, core *unsetCore) {
		config := func(value string) unsetConfig {
			return unsetConfig{"name": cty.StringVal("a"), "code": cty.NumberIntVal(60), "value": cty.StringVal(value)}
		}
		core.router.always = MikrotikItem{"raw-value": "61"}
		core.router.refuses("set", "raw-value")
		core.apply(config("'a'"))
		core.router.always = MikrotikItem{"raw-value": "62"}
		core.apply(config("'b'"))
		core.wantText("raw_value", "62")
		if value := generatedAttributes(ResourceDhcpClientOption().Schema, core.state.AsValueMap())["raw_value"]; !value.IsNull() {
			t.Errorf("the generated configuration has raw_value = %#v", value)
		}
		core.wantNoChange(config("'b'"))
		renamed := config("'b'")
		renamed["name"] = cty.StringVal("b")
		core.apply(renamed)
		core.wantText("raw_value", "62")
	})
}
