package routeros

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-go/tfprotov5"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const wifiSnifferType = "routeros_interface_wifi_sniffer"

func wifiSnifferConfig(address string) unsetConfig {
	return unsetConfig{"stream_address": cty.StringVal(address), "stream_port": cty.NumberIntVal(37008)}
}

// forEachWifiSniffer starts with the state of an existing resource, and with a router that rejects every command, as
// RouterOS does. No operation of the resource may send one.
func forEachWifiSniffer(t *testing.T, extra ExtraParams, test func(t *testing.T, core *unsetCore)) {
	t.Helper()
	forEachResetTransport(t, wifiSnifferType, extra, nil, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
		var commands []string
		core.router.hook = func(command string, _ map[string]string) (string, bool) {
			commands = append(commands, command)
			return "no such command", true
		}
		state := wifiSnifferConfig("192.0.2.10")
		state["id"] = cty.StringVal("interface.wifi.sniffer")
		private, err := recordKeys(nil, []string{"stream_address", "stream_port"})
		if err != nil {
			t.Fatal(err)
		}
		core.state, core.private = core.object(state), private

		test(t, core)

		core.router.mu.Lock()
		defer core.router.mu.Unlock()
		if len(commands) != 0 {
			t.Errorf("the router got %v", commands)
		}
	})
}

func TestWifiSnifferIsDeprecated(t *testing.T) {
	r := Provider().ResourcesMap[wifiSnifferType]
	if r.DeprecationMessage == "" || !strings.Contains(r.Description, r.DeprecationMessage) {
		t.Errorf("deprecation = %q, description = %q", r.DeprecationMessage, r.Description)
	}
}

func TestWifiSnifferKeepsExistingState(t *testing.T) {
	forEachWifiSniffer(t, ExtraParams{}, func(t *testing.T, core *unsetCore) {
		before := core.state
		core.wantNoChange(wifiSnifferConfig("192.0.2.10"))
		if !core.state.RawEquals(before) {
			t.Errorf("state = %#v, want %#v", core.state, before)
		}
	})
}

// No read can confirm a value that a failed update has "sent", so the provider must not keep a record of it.
func TestWifiSnifferRecoversFromAFailedUpdate(t *testing.T) {
	for name, extra := range map[string]ExtraParams{
		"default": {}, "reset_removed_attributes": resetRemoved, "reset_settings_on_destroy": resetDestroy,
	} {
		t.Run(name, func(t *testing.T) {
			forEachWifiSniffer(t, extra, func(t *testing.T, core *unsetCore) {
				before := core.state
				if _, err := core.tryApply(wifiSnifferConfig("192.0.2.11")); err == nil {
					t.Fatal("the update did not fail")
				}
				core.read()
				core.wantNoChange(wifiSnifferConfig("192.0.2.10"))
				if !core.state.RawEquals(before) {
					t.Errorf("state = %#v, want %#v", core.state, before)
				}
			})
		})
	}
}

func TestWifiSnifferIgnoresARemovedAttribute(t *testing.T) {
	forEachWifiSniffer(t, resetRemoved, func(t *testing.T, core *unsetCore) {
		core.wantNoChange(unsetConfig{"stream_address": cty.StringVal("192.0.2.10")})
	})
}

func TestWifiSnifferDestroysExistingState(t *testing.T) {
	for name, extra := range map[string]ExtraParams{"default": {}, "reset_settings_on_destroy": resetDestroy} {
		t.Run(name, func(t *testing.T) {
			t.Run("with refresh", func(t *testing.T) {
				forEachWifiSniffer(t, extra, func(t *testing.T, core *unsetCore) {
					core.read()
					wantWifiSnifferDestroyed(t, core)
				})
			})
			t.Run("without refresh", func(t *testing.T) {
				forEachWifiSniffer(t, extra, wantWifiSnifferDestroyed)
			})
		})
	}
}

func wantWifiSnifferDestroyed(t *testing.T, core *unsetCore) {
	planned, applied, err := core.destroy()
	if err != nil {
		t.Errorf("destroy: %v", err)
	}
	// The usual warning says that the router keeps the settings, but there are none.
	if planned+applied != "" {
		t.Errorf("warnings = %q, %q", planned, applied)
	}
}

func TestWifiSnifferCannotApplyOrImport(t *testing.T) {
	const reason = "is a RouterOS command"
	t.Run("create", func(t *testing.T) {
		forEachWifiSniffer(t, ExtraParams{}, func(t *testing.T, core *unsetCore) {
			core.state, core.private = cty.NullVal(core.block), nil
			if _, err := core.tryApply(wifiSnifferConfig("192.0.2.10")); err == nil || !strings.Contains(err.Error(), reason) {
				t.Errorf("error = %v", err)
			}
			if !core.state.IsNull() {
				t.Errorf("state = %#v", core.state)
			}
		})
	})
	t.Run("update", func(t *testing.T) {
		forEachWifiSniffer(t, ExtraParams{}, func(t *testing.T, core *unsetCore) {
			if _, err := core.tryApply(wifiSnifferConfig("192.0.2.11")); err == nil || !strings.Contains(err.Error(), reason) {
				t.Errorf("error = %v", err)
			}
			if got := core.state.GetAttr("stream_address").AsString(); got != "192.0.2.10" {
				t.Errorf("the state has the value %s of the failed update", got)
			}
		})
	})
	t.Run("import", func(t *testing.T) {
		forEachWifiSniffer(t, ExtraParams{}, func(t *testing.T, core *unsetCore) {
			resp, err := core.server.ImportResourceState(context.Background(), &tfprotov5.ImportResourceStateRequest{TypeName: wifiSnifferType, ID: "x"})
			if err == nil {
				err = unsetErrors(resp.Diagnostics)
			}
			if err == nil || !strings.Contains(err.Error(), reason) {
				t.Errorf("error = %v", err)
			}
		})
	})
}

// CHR has the command, although it has no radio. A menu here in a later RouterOS would be a reason to look at the
// deprecation again.
func TestAccInterfaceWifiSniffer(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			testAccPreCheck(t)
			testSetTransportEnv(t, name)
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{
					{
						Config:      providerConfig + `resource "routeros_interface_wifi_sniffer" "test" { stream_port = 37008 }`,
						ExpectError: regexp.MustCompile(`is\s+a\s+RouterOS\s+command`),
					},
					{
						Config: providerConfig + `data "routeros_system_resource" "test" {}`,
						Check:  func(*terraform.State) error { return checkLiveWifiSniffer(t) },
					},
				},
			})
		})
	}
}

func checkLiveWifiSniffer(t *testing.T) error {
	client, err := testAccActionClient()
	if err != nil {
		return err
	}
	const menu = "/interface/wifi/sniffer"
	set := menu
	if client.GetTransport() == TransportREST {
		set += "/set"
	}
	for name, err := range map[string]error{
		"print": client.SendRequest(crudRead, &URL{Path: menu}, nil, &MikrotikItem{}),
		"set":   client.SendRequest(crudPost, &URL{Path: set}, MikrotikItem{"stream-port": "37008"}, nil),
	} {
		if err == nil || !strings.Contains(err.Error(), "no such command") {
			return fmt.Errorf("%s of %s: %v", name, menu, err)
		}
		t.Logf("%s: %v", name, err)
	}

	return nil
}
