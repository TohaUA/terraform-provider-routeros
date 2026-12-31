package routeros

import (
	"fmt"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testIpIpsecKey = "routeros_ip_ipsec_key.test"

func TestAccIpIpsecKeyTest_basic(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/ip/ipsec/key/rsa", "routeros_ip_ipsec_key"),
				Steps: []resource.TestStep{
					{
						Config: testAccIpIpsecKeyConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testIpIpsecKey),
							resource.TestCheckResourceAttr(testIpIpsecKey, "name", "test-key"),
							resource.TestCheckResourceAttr(testIpIpsecKey, "key_size", "2048"),
						),
					},
					{
						ResourceName:      testIpIpsecKey,
						ImportState:       true,
						ImportStateVerify: true,
					},
				},
			})
		})
	}
}

func testAccIpIpsecKeyConfig() string {
	return fmt.Sprintf(`%v

resource "routeros_ip_ipsec_key" "test" {
  name     = "test-key"
  key_size = 2048
}
`, providerConfig)
}

func TestIpIpsecKeyIsRenamed(t *testing.T) {
	forEachUnsetTransport(t, "routeros_ip_ipsec_key", func(t *testing.T, core *unsetCore) {
		config := func(name string) unsetConfig {
			return unsetConfig{"name": cty.StringVal(name), "key_size": cty.NumberIntVal(2048)}
		}
		core.router.rows["*1"] = MikrotikItem{".id": "*1", "name": "a", "key-size": "2048"}
		core.state = core.object(config("a"))
		core.setState("id", "*1")
		core.router.refuses("set", "key-size")
		core.apply(config("b"))
		if got := core.router.row()["name"]; got != "b" {
			t.Errorf("the key has the name %q", got)
		}
		core.wantNoChange(config("b"))
	})
}
