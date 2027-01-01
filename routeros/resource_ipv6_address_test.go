package routeros

import (
	"fmt"
	"regexp"
	"strings"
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

// The state has the new address directly after the update, not only after the next refresh. staleIsFine turns the general check
// for that off for this attribute.
func TestAccInterfaceIPv6AddressTest_eui64(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			config := func(iface string, eui64 bool) string {
				return providerConfig + fmt.Sprintf(`
resource "routeros_ipv6_pool" "eui64" {
  name          = "address-eui64"
  prefix        = "2001:db8:33::/48"
  prefix_length = 64
}

resource "routeros_ipv6_address" "eui64" {
  interface = %q
  from_pool = routeros_ipv6_pool.eui64.name
  advertise = true
  eui_64    = %v
}
`, iface, eui64)
			}
			former := ""
			fromMAC := resource.TestCheckResourceAttrWith("routeros_ipv6_address.eui64", "address", func(address string) error {
				if !strings.Contains(address, "ff:fe") || address == former {
					return fmt.Errorf("the address is %s after %s", address, former)
				}
				former = address
				return nil
			})
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{
					{Config: config("bridge", false)},
					{Config: config("bridge", true), Check: fromMAC},
					{Config: config("ether4", true), Check: fromMAC},
				},
			})
		})
	}
}

// Whether RouterOS completes the address is only known in the apply.
func TestAccInterfaceIPv6AddressTest_unknownEUI64(t *testing.T) {
	config := func(eui64 bool) string {
		return providerConfig + fmt.Sprintf(`
resource "terraform_data" "eui64" {
  input = %t
}

resource "routeros_ipv6_address" "unknown" {
  interface = "bridge"
  address   = "2001:db8:45::/64"
  advertise = false
  eui_64    = terraform_data.eui64.output
}
`, eui64)
	}
	address := func(want string) resource.TestCheckFunc {
		return resource.TestMatchResourceAttr("routeros_ipv6_address.unknown", "address", regexp.MustCompile("^"+want+"$"))
	}
	testAccResetCase(t, func(string) []resource.TestStep {
		return []resource.TestStep{
			{Config: config(true)},
			{RefreshState: true, Check: address("2001:db8:45:.+ff:fe.+/64")},
			{Config: config(false)},
			{RefreshState: true, Check: address("2001:db8:45::/64")},
		}
	}, testCheckResourceDestroy("/ipv6/address", "routeros_ipv6_address"))
}
