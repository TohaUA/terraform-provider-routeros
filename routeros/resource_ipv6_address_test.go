package routeros

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testInterfaceIPv6AddressAddress = "routeros_ipv6_address.test_v6_address"

func TestAccInterfaceIPv6AddressTest_basic(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/ipv6/address", "routeros_ipv6_address"),
				Steps: []resource.TestStep{
					{
						Config: testAccInterfaceIPv6AddressConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testInterfaceIPv6AddressAddress),
							resource.TestCheckResourceAttrWith(testInterfaceIPv6AddressAddress, "address",
								func(value string) error {
									if value[:7] != "fc00:3:" {
										return fmt.Errorf(`Attribute 'address' expected "fc00:3:", got "%s"`, value)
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

func testAccInterfaceIPv6AddressConfig() string {
	return providerConfig + `

resource "routeros_ipv6_address" "test_v6_address" {
	interface	= "bridge"
	address		= "fc00:3::/64"
	advertise   = true
	eui_64		= true
	no_dad		= true
	// address		= "::1/64"
	// from_pool 	= "pool1"
}

resource "routeros_ip_route" "d2_rmark_isp22" {
	distance      = 2
	gateway       = "10.10.10.1"
	routing_table = "main"
	target_scope  = 12
}
`
}

// The router takes the prefix from the pool, so the address follows another pool.
func TestAccInterfaceIPv6AddressTest_otherPool(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			config := func(pool string) string {
				return providerConfig + `
resource "routeros_ipv6_pool" "first" {
  name          = "address-first"
  prefix        = "2001:db8:31::/48"
  prefix_length = 64
}

resource "routeros_ipv6_pool" "second" {
  name          = "address-second"
  prefix        = "2001:db8:32::/48"
  prefix_length = 64
}

resource "routeros_ipv6_address" "pool" {
  interface = "bridge"
  from_pool = routeros_ipv6_pool.` + pool + `.name
  advertise = true
}
`
			}
			prefix := func(want string) resource.TestCheckFunc {
				return resource.TestMatchResourceAttr("routeros_ipv6_address.pool", "address", regexp.MustCompile("^"+want))
			}
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{
					{Config: config("first")},
					{RefreshState: true, Check: prefix("2001:db8:31:")},
					{Config: config("second"), Check: prefix("2001:db8:32:")},
					{RefreshState: true, Check: prefix("2001:db8:32:")},
				},
			})
		})
	}
}
