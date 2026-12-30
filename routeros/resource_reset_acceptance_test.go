package routeros

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const testAccResetProvider = `
provider "routeros" {
  insecure                  = true
  reset_removed_attributes  = true
  reset_settings_on_destroy = true
}
`

// testAccMenuHas checks the only row that the filter finds, or the settings of a menu.
func testAccMenuHas(menu string, filter []string, want MikrotikItem) resource.TestCheckFunc {
	return func(*terraform.State) error {
		client, ok := testAccProvider.Meta().(Client)
		if !ok {
			return errors.New("the provider was not configured")
		}
		rows, err := ReadItemsFiltered(slices.Clone(filter), menu, client) // it writes the prefix of the API into its argument
		if err != nil {
			return err
		}
		if len(*rows) != 1 {
			return fmt.Errorf("%s has %d rows for %v", menu, len(*rows), filter)
		}
		for property, value := range want {
			if got := (*rows)[0][property]; got != value {
				return fmt.Errorf("%s has %s=%q, want %q", menu, property, got, value)
			}
		}
		return nil
	}
}

func testAccResetCase(t *testing.T, steps func(transport string) []resource.TestStep, checkDestroy resource.TestCheckFunc) {
	testAccPreCheck(t)
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testSetTransportEnv(t, transport) },
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             checkDestroy,
				Steps:                    steps(transport),
			})
		})
	}
}

// Does RouterOS take the documented default, and print it afterwards? The value was set before the setting was on.
func TestAccResetRemovedDefault(t *testing.T) {
	config := func(provider, attributes string) string {
		return provider + fmt.Sprintf(`
resource "routeros_interface_bridge" "test" {
  name = "tf-acc-reset"
}
resource "routeros_interface_vlan" "test" {
  name      = "tf-acc-reset-port"
  interface = "ether1"
  vlan_id   = 3147
}
resource "routeros_interface_bridge_port" "test" {
  bridge    = routeros_interface_bridge.test.name
  interface = routeros_interface_vlan.test.name
%s
}
`, attributes)
	}
	filter := []string{"interface=tf-acc-reset-port"}
	testAccResetCase(t, func(string) []resource.TestStep {
		return []resource.TestStep{
			{
				Config: config(providerConfig, "  pvid = 20\n  frame_types = \"admit-only-untagged-and-priority-tagged\""),
				Check:  testAccMenuHas("/interface/bridge/port", filter, MikrotikItem{"pvid": "20"}),
			},
			{
				Config:   config(providerConfig, ""),
				PlanOnly: true,
			},
			{
				Config: config(testAccResetProvider, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("routeros_interface_bridge_port.test", plancheck.ResourceActionUpdate),
				}},
				Check: testAccMenuHas("/interface/bridge/port", filter, MikrotikItem{"pvid": "1", "frame-types": "admit-all"}),
			},
			{
				Config:   config(testAccResetProvider, ""),
				PlanOnly: true,
			},
		}
	}, testCheckResourceDestroy("/interface/bridge/port", "routeros_interface_bridge_port"))
}

// Does `set !packet-count` work outside of the Wi-Fi menus?
func TestAccResetRemovedUnset(t *testing.T) {
	config := func(attributes string) string {
		return testAccResetProvider + fmt.Sprintf(`
resource "routeros_tool_netwatch" "test" {
  name     = "tf-acc-reset"
  host     = "192.0.2.1"
  type     = "icmp"
  disabled = true
%s
}
`, attributes)
	}
	testAccResetCase(t, func(string) []resource.TestStep {
		return []resource.TestStep{
			{
				Config: config("  packet_count = 7"),
				Check:  testAccMenuHas("/tool/netwatch", []string{"name=tf-acc-reset"}, MikrotikItem{"packet-count": "7"}),
			},
			{
				Config: config(""),
				Check:  testAccWifiHasNot("/tool/netwatch", "tf-acc-reset", MikrotikItem{"packet-count": "7"}),
			},
			{Config: config(""), PlanOnly: true},
		}
	}, testCheckResourceDestroy("/tool/netwatch", "routeros_tool_netwatch"))
}

// A menu without entries, and two entries that RouterOS ships with.
func TestAccResetSettingsOnDestroy(t *testing.T) {
	testAccResetCase(t, func(string) []resource.TestStep {
		return []resource.TestStep{{
			Config: testAccResetProvider + `
resource "routeros_system_ntp_client" "test" {
  enabled = true
  mode    = "multicast"
}
resource "routeros_system_logging_action" "test" {
  name         = "memory"
  target       = "memory"
  memory_lines = 321
}
resource "routeros_ip_service" "test" {
  numbers      = "telnet"
  port         = 23
  address      = "192.0.2.0/24"
  max_sessions = 7
}
`,
			Check: resource.ComposeTestCheckFunc(
				testAccMenuHas("/system/ntp/client", nil, MikrotikItem{"mode": "multicast"}),
				testAccMenuHas("/system/logging/action", []string{"name=memory"}, MikrotikItem{"memory-lines": "321"}),
				testAccMenuHas("/ip/service", []string{"name=telnet", "dynamic=false"}, MikrotikItem{"max-sessions": "7"}),
			),
		}}
	}, resource.ComposeTestCheckFunc(
		testAccMenuHas("/system/ntp/client", nil, MikrotikItem{"mode": "unicast", "enabled": "false"}),
		testAccMenuHas("/system/logging/action", []string{"name=memory"}, MikrotikItem{"memory-lines": "1000"}),
		testAccMenuHas("/ip/service", []string{"name=telnet", "dynamic=false"}, MikrotikItem{"max-sessions": "20", "available-from": ""}),
	))
}

// The router refuses the update that has the reset: the next apply has to try again.
func TestAccResetRemovedRetriesAfterFailure(t *testing.T) {
	config := func(bridge, attributes string) string {
		return testAccResetProvider + fmt.Sprintf(`
resource "routeros_interface_bridge" "test" {
  name = "tf-acc-reset-retry"
}
resource "routeros_interface_vlan" "test" {
  name      = "tf-acc-reset-retry-port"
  interface = "ether1"
  vlan_id   = 3148
}
resource "routeros_interface_bridge_port" "test" {
  bridge     = %q
  interface  = routeros_interface_vlan.test.name
  depends_on = [routeros_interface_bridge.test]
%s
}
`, bridge, attributes)
	}
	filter := []string{"interface=tf-acc-reset-retry-port"}
	testAccResetCase(t, func(string) []resource.TestStep {
		return []resource.TestStep{
			{
				Config: config("tf-acc-reset-retry", "  pvid = 20"),
				Check:  testAccMenuHas("/interface/bridge/port", filter, MikrotikItem{"pvid": "20"}),
			},
			{
				Config:      config("tf-acc-no-such-bridge", ""),
				ExpectError: regexp.MustCompile(`(?i)bridge`),
			},
			{
				Config: config("tf-acc-reset-retry", ""),
				Check:  testAccMenuHas("/interface/bridge/port", filter, MikrotikItem{"pvid": "1"}),
			},
		}
	}, testCheckResourceDestroy("/interface/bridge/port", "routeros_interface_bridge_port"))
}

// destroyWarnings collects what the provider answers to the destroy plans of Terraform. The test framework cannot check a
// warning.
type destroyWarnings struct {
	mu   sync.Mutex
	text string
}

type destroyWarningServer struct {
	fullProviderServer
	warnings *destroyWarnings
}

func (s destroyWarningServer) PlanResourceChange(ctx context.Context, req *tfprotov6.PlanResourceChangeRequest) (*tfprotov6.PlanResourceChangeResponse, error) {
	resp, err := s.fullProviderServer.PlanResourceChange(ctx, req)
	if isDestroy, nullErr := req.ProposedNewState.IsNull(); err == nil && nullErr == nil && isDestroy {
		s.warnings.mu.Lock()
		defer s.warnings.mu.Unlock()
		s.warnings.text += testWarnings6(resp.Diagnostics)
	}
	return resp, err
}

func (w *destroyWarnings) factories() map[string]func() (tfprotov6.ProviderServer, error) {
	return map[string]func() (tfprotov6.ProviderServer, error){
		"routeros": func() (tfprotov6.ProviderServer, error) {
			server, err := NewMuxServer(context.Background(), testAccProvider)
			if err != nil {
				return nil, err
			}
			return destroyWarningServer{fullProviderServer: server.(fullProviderServer), warnings: w}, nil
		},
	}
}

// Does Terraform ask for the plan of a destroy, so that the user sees what happens to the settings?
func TestAccDestroyPlanWarning(t *testing.T) {
	testAccPreCheck(t)
	for name, tc := range map[string]struct{ provider, want string }{
		"off": {providerConfig, "Destroy keeps the settings of /system/ntp/client"},
		"on":  {testAccResetProvider, "Destroy resets settings of /system/ntp/client"},
	} {
		for _, transport := range testNames {
			t.Run(name+" "+transport, func(t *testing.T) {
				warnings := &destroyWarnings{}
				resource.Test(t, resource.TestCase{
					PreCheck:                 func() { testSetTransportEnv(t, transport) },
					ProtoV6ProviderFactories: warnings.factories(),
					Steps: []resource.TestStep{{Config: tc.provider + `
resource "routeros_system_ntp_client" "test" {
  enabled = false
  mode    = "multicast"
}
`}},
				})
				if !strings.Contains(warnings.text, tc.want) {
					t.Errorf("the destroy plans warned %q, want %q", warnings.text, tc.want)
				}
			})
		}
	}
}

// Terraform destroys the old object after it has created the new one for the same settings.
func TestAccDestroyResetKeepsTheReplacement(t *testing.T) {
	config := func(mode string) string {
		return testAccResetProvider + fmt.Sprintf(`
resource "terraform_data" "trigger" {
  input = %[1]q
}
resource "routeros_system_ntp_client" "test" {
  enabled = false
  mode    = %[1]q
  lifecycle {
    create_before_destroy = true
    replace_triggered_by  = [terraform_data.trigger]
  }
}
`, mode)
	}
	testAccResetCase(t, func(string) []resource.TestStep {
		return []resource.TestStep{
			{Config: config("broadcast")},
			{
				Config: config("multicast"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("routeros_system_ntp_client.test", plancheck.ResourceActionCreateBeforeDestroy),
				}},
				Check: testAccMenuHas("/system/ntp/client", nil, MikrotikItem{"mode": "multicast"}),
			},
		}
	}, testAccMenuHas("/system/ntp/client", nil, MikrotikItem{"mode": "unicast"}))
}
