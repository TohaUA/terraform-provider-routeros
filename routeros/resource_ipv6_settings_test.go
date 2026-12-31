package routeros

import (
	"fmt"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const testIpv6Settings = "routeros_ipv6_settings.settings"

func TestAccIpv6SettingsTest_basic(t *testing.T) {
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
						Config: testAccIpv6SettingsConfig("no"),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testIpv6Settings),
							resource.TestCheckResourceAttr(testIpv6Settings, "accept_redirects", "no"),
						),
					},
					{
						Config: testAccIpv6SettingsConfig("yes-if-forwarding-disabled"),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testIpv6Settings),
							resource.TestCheckResourceAttr(testIpv6Settings, "accept_redirects", "yes-if-forwarding-disabled"),
						),
					},
				},
			})

		})
	}
}

func testAccIpv6SettingsConfig(param string) string {
	return fmt.Sprintf(`%v

resource "routeros_ipv6_settings" "settings" {
  accept_redirects = "%v"
}
`, providerConfig, param)
}

// RouterOS takes only a number of seconds.
func TestIpv6SettingsTimes(t *testing.T) {
	forEachUnsetTransport(t, "routeros_ipv6_settings", func(t *testing.T, core *unsetCore) {
		core.router.rows["*1"] = MikrotikItem{}
		for _, tc := range []struct{ value, want string }{
			{"2m", "120"}, {"300", "300"}, {"1h30m", "5400"}, {"00:00:10", "10"}, {"1d", "86400"}, {"never", "never"}, {"1500ms", "1500ms"},
		} {
			value := cty.StringVal(tc.value)
			config := unsetConfig{"stale_neighbor_timeout": value, "stale_neighbor_detect_interval": value}
			core.apply(config)
			for _, wire := range []string{"stale-neighbor-timeout", "stale-neighbor-detect-interval"} {
				if got := core.router.row()[wire]; got != tc.want {
					t.Errorf("%s: %s was sent as %q, want %q", wire, tc.value, got, tc.want)
				}
			}
			core.wantNoChange(config)
		}
	})
}

func TestAccIpv6SettingsTest_times(t *testing.T) {
	step := func(timeout, interval, wantTimeout, wantInterval string) resource.TestStep {
		return resource.TestStep{
			Config: fmt.Sprintf(`
resource "routeros_ipv6_settings" "settings" {
  stale_neighbor_timeout         = %q
  stale_neighbor_detect_interval = %q
}
`, timeout, interval),
			Check: func(*terraform.State) error {
				row := MikrotikItem{}
				if err := testAccProvider.Meta().(Client).SendRequest(crudRead, &URL{Path: "/ipv6/settings"}, nil, &row); err != nil {
					return err
				}
				if row["stale-neighbor-timeout"] != wantTimeout || row["stale-neighbor-detect-interval"] != wantInterval {
					return fmt.Errorf("the router has %v", row)
				}
				return nil
			},
		}
	}
	testLiveSteps(t, "", "", step("2m", "45s", "120", "45"), step("90", "40", "90", "40"), step("60", "30", "60", "30"))
}
