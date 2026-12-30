package routeros

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/go-routeros/routeros/v3/proto"
	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testToolNetwatch = "routeros_tool_netwatch.test"

// The router reports a time in its own notation. The plan must compare the durations, not the text.
func TestToolNetwatchTimeNotationPlan(t *testing.T) {
	router := func(t *testing.T, transport string, row MikrotikItem) Client {
		if transport == "REST" {
			return newMockRESTClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode([]MikrotikItem{row})
			})
		}
		return newMockAPICommandClient(t, func(_ []string, w proto.Writer) {
			w.BeginSentence()
			w.WriteWord("!re")
			for name, value := range row {
				w.WriteWord("=" + name + "=" + value)
			}
			_ = w.EndSentence()
			w.BeginSentence()
			w.WriteWord("!done")
			_ = w.EndSentence()
		})
	}

	for _, transport := range testNames {
		for _, tc := range []struct {
			reported, configured string
			change               bool
		}{
			{"1ms", "1000us", false},
			{"400ms", "400000us", false},
			{"1ms", "1us", true},
			{"1d", "0 1d", false},
			{"0s", "0 1d", true},
		} {
			t.Run(fmt.Sprintf("%s/%s to %s", transport, tc.reported, tc.configured), func(t *testing.T) {
				ctx, r := context.Background(), ResourceToolNetwatch()
				client := router(t, transport, MikrotikItem{".id": "*1", "host": "192.0.2.1", "thr-max": tc.reported})
				state, diags := onSDK(r).RefreshWithoutUpgrade(ctx, &terraform.InstanceState{ID: "*1"}, client)
				if diags.HasError() {
					t.Fatalf("refresh failed: %v", diags)
				}
				if got := state.Attributes["thr_max"]; got != tc.reported {
					t.Fatalf("thr_max = %q in the state, want %q", got, tc.reported)
				}

				config := api725ActionConfig(r, map[string]cty.Value{
					"host": cty.StringVal("192.0.2.1"), "thr_max": cty.StringVal(tc.configured),
				})
				state.RawConfig = config.CtyValue
				diff, err := onSDK(r).Diff(ctx, state, config, client)
				if err != nil {
					t.Fatal(err)
				}
				if changed := diff != nil && !diff.Empty(); changed != tc.change {
					t.Errorf("the plan has changes: %t, want %t", changed, tc.change)
				}
			})
		}
	}
}

func TestAccToolNetwatchTest_microseconds(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			config := func(thrMax string) string {
				return providerConfig + fmt.Sprintf(`
resource "routeros_tool_netwatch" "test" {
  name    = "tf-acc-microseconds"
  type    = "icmp"
  host    = "192.0.2.1"
  thr_max = %q
}
`, thrMax)
			}
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/tool/netwatch", "routeros_tool_netwatch"),
				// The second step only plans, because it is not verified that RouterOS accepts "us" as input.
				Steps: []resource.TestStep{
					{Config: config("400ms"), Check: testResourcePrimaryInstanceId(testToolNetwatch)},
					{Config: config("400000us"), PlanOnly: true},
				},
			})
		})
	}
}

func TestAccToolNetwatchTest_dns(t *testing.T) {
	testAccToolNetwatchProbeType(t, "dns", []string{"example.com", "example.net"}, `
  dns_server  = "8.8.8.8"
  record_type = "A"
`)
}

func TestAccToolNetwatchTest_httpsGet(t *testing.T) {
	testAccToolNetwatchProbeType(t, "https-get", []string{"1.1.1.1", "1.0.0.1"}, `
  port = 443
`)
}

func testAccToolNetwatchProbeType(t *testing.T, probeType string, hosts []string, options string) {
	t.Helper()
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			steps := make([]resource.TestStep, 0, len(hosts))
			for _, host := range hosts {
				checks := []resource.TestCheckFunc{
					testResourcePrimaryInstanceId(testToolNetwatch),
					resource.TestCheckResourceAttr(testToolNetwatch, "type", probeType),
					resource.TestCheckResourceAttr(testToolNetwatch, "host", host),
				}
				if probeType == "dns" {
					checks = append(checks,
						resource.TestCheckResourceAttr(testToolNetwatch, "dns_server", "8.8.8.8"),
						resource.TestCheckResourceAttr(testToolNetwatch, "record_type", "A"))
				} else {
					checks = append(checks, resource.TestCheckResourceAttr(testToolNetwatch, "port", "443"))
				}
				steps = append(steps, resource.TestStep{
					Config: providerConfig + fmt.Sprintf(`
resource "routeros_tool_netwatch" "test" {
  name     = "probe-type-test"
  type     = %q
  host     = %q
  interval = "30s"
%s
}
`, probeType, host, options),
					Check: resource.ComposeTestCheckFunc(checks...),
				})
			}
			// Probe health may be down in isolated CI; only configuration and
			// clean subsequent plans are asserted, not external connectivity.
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/tool/netwatch", "routeros_tool_netwatch"),
				Steps:                    steps,
			})
		})
	}
}

func TestAccToolNetwatchTest_basic(t *testing.T) {
	// t.Parallel()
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
						Config: testAccToolNetwatchConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testToolNetwatch),
							resource.TestCheckResourceAttr(testToolNetwatch, "name", "watch-google-pdns"),
							resource.TestCheckResourceAttr(testToolNetwatch, "host", "8.8.8.8"),
							resource.TestCheckResourceAttr(testToolNetwatch, "interval", "30s"),
							resource.TestCheckResourceAttr(testToolNetwatch, "up_script", ":log info \"Ping to 8.8.8.8 successful\""),
						),
					},
					{
						Config: testAccToolNetwatchConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testToolNetwatch),
							resource.TestCheckResourceAttr(testToolNetwatch, "name", "watch-google-pdns"),
							resource.TestCheckResourceAttr(testToolNetwatch, "host", "8.8.8.8"),
							resource.TestCheckResourceAttr(testToolNetwatch, "interval", "30s"),
							resource.TestCheckResourceAttr(testToolNetwatch, "up_script", ":log info \"Ping to 8.8.8.8 successful\""),
						),
					},
				},
			})

		})
	}
}

func testAccToolNetwatchConfig() string {
	return fmt.Sprintf(`%v
resource "routeros_tool_netwatch" "test" {
  name      = "watch-google-pdns"
  type      = "icmp"
  host      = "8.8.8.8"
  interval  = "30s"
  up_script = ":log info \"Ping to 8.8.8.8 successful\""
  thr_max   = "400ms"
}
`, providerConfig)
}
