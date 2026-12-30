package routeros

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const wifiRadioProvisionAction = "routeros_interface_wifi_radio_provision"

func testWifiRadios() []MikrotikItem {
	return []MikrotikItem{
		{".id": "*1", "radio-mac": "02:00:00:00:01:0A", "local": "true"},
		{".id": "*2", "radio-mac": "02:00:00:00:01:0B", "cap": "cap1"},
		{".id": "*1A", "radio-mac": "02:00:00:00:01:0C", "cap": "cap2"},
	}
}

func testStringSet(values ...any) []tftypes.Value {
	set := []tftypes.Value{}
	for _, value := range values {
		set = append(set, tftypes.NewValue(tftypes.String, value))
	}
	return set
}

func (r *fakeRouter) provisionedIDs() []string {
	var ids []string
	for _, command := range r.sent() {
		ids = append(ids, command.args["numbers"])
	}
	return ids
}

func TestActionWifiRadioProvisionSelects(t *testing.T) {
	for _, tc := range []struct {
		name   string
		values map[string]any
		want   []string // the IDs of the commands
	}{
		{"one address", map[string]any{"radio_macs": testStringSet("02:00:00:00:01:0B")}, []string{"*2"}},
		{"address in lower case", map[string]any{"radio_macs": testStringSet("02:00:00:00:01:0b")}, []string{"*2"}},
		{"address in another notation", map[string]any{"radio_macs": testStringSet("0200.0000.010b")}, []string{"*2"}},
		{"several addresses", map[string]any{"radio_macs": testStringSet("02:00:00:00:01:0C", "02:00:00:00:01:0A")}, []string{"*1", "*1A"}},
		{"the same address twice", map[string]any{"radio_macs": testStringSet("02:00:00:00:01:0b", "02:00:00:00:01:0B")}, []string{"*2"}},
		{"one ID", map[string]any{"ids": testStringSet("*1")}, []string{"*1"}},
		{"several IDs", map[string]any{"ids": testStringSet("*2", "*1a")}, []string{"*2", "*1A"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testActionTransports(t, func(t *testing.T, transport string) {
				r := newFakeRouter(t)
				r.radios = testWifiRadios()
				r.handle(wifiRadioProvision, func(map[string]string) fakeReply { return fakeReply{} })
				s := newTestActionServer(t, transport, r)

				diags, progress := s.invoke(context.Background(), wifiRadioProvisionAction, tc.values)
				if diags != "" {
					t.Fatalf("diagnostics: %s", diags)
				}
				if got := r.provisionedIDs(); !slices.Equal(got, tc.want) {
					t.Errorf("provisioned %v, want %v", got, tc.want)
				}
				if len(progress) != len(tc.want) {
					t.Fatalf("progress = %q, want one message for each of %v", progress, tc.want)
				}
				for i, id := range tc.want {
					if !strings.HasPrefix(progress[i], "Provisioned radio 02:") || !strings.Contains(progress[i], "("+id+")") {
						t.Errorf("progress = %q, want it to name %s", progress[i], id)
					}
				}
			})
		})
	}
}

// One missing radio stops the action before the first command, so that the user can correct the list and run it again.
func TestActionWifiRadioProvisionNeedsEveryRadio(t *testing.T) {
	for _, tc := range []struct {
		name   string
		radios []MikrotikItem
		values map[string]any
		want   string
	}{
		{"no radios", nil, map[string]any{"radio_macs": testStringSet("02:00:00:00:01:0a")}, "no radio with radio-mac 02:00:00:00:01:0A."},
		{"unknown address", testWifiRadios(), map[string]any{"radio_macs": testStringSet("02:00:00:00:01:0F")}, "no radio with radio-mac 02:00:00:00:01:0F."},
		{"unknown ID", testWifiRadios(), map[string]any{"ids": testStringSet("*F")}, "no radio with .id *F."},
		{"some addresses", testWifiRadios(), map[string]any{"radio_macs": testStringSet("02:00:00:00:01:0A", "02:00:00:00:01:0F")}, "no radio with radio-mac 02:00:00:00:01:0F."},
		{"some IDs", testWifiRadios(), map[string]any{"ids": testStringSet("*1", "*E", "*F")}, "no radio with .id *E, *F."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testActionTransports(t, func(t *testing.T, transport string) {
				r := newFakeRouter(t)
				r.radios = tc.radios
				r.handle(wifiRadioProvision, func(map[string]string) fakeReply { return fakeReply{} })
				s := newTestActionServer(t, transport, r)

				diags, _ := s.invoke(context.Background(), wifiRadioProvisionAction, tc.values)
				wantDiagnostic(t, diags, "ERROR", "Radio not found", "did not run for any radio", tc.want)
				if len(r.sent()) != 0 {
					t.Errorf("commands = %v, want none", r.sent())
				}
			})
		})
	}
}

// A failure for one radio leaves the others alone. The command is not repeated, and the error tells whether it ran.
func TestActionWifiRadioProvisionReportsEachRadio(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reply fakeReply
		want  string
	}{
		{"rejected", fakeReply{trap: "no such item"}, "(*1) failed: "},
		{"reported in a row", fakeReply{rows: []MikrotikItem{{"status": "failed"}}}, "reported a failure"},
		{"connection closed", fakeReply{closed: true}, "(*1) was sent and may have run"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testActionTransports(t, func(t *testing.T, transport string) {
				r := newFakeRouter(t)
				r.radios = testWifiRadios()
				r.handle(wifiRadioProvision, func(args map[string]string) fakeReply {
					if args["numbers"] == "*1" {
						if tc.reply.closed {
							r.endSessions() // the idle ones too
						}
						return tc.reply
					}
					return fakeReply{}
				})
				s := newTestActionServer(t, transport, r)
				testIdleSessions(s)

				diags, progress := s.invoke(context.Background(), wifiRadioProvisionAction, map[string]any{"ids": testStringSet("*1", "*2")})
				wantDiagnostic(t, diags, "ERROR", "02:00:00:00:01:0A", tc.want)
				if strings.Contains(diags, "*2") || !slices.Equal(progress, []string{"Provisioned radio 02:00:00:00:01:0B (*2)"}) {
					t.Errorf("diagnostics = %q, progress = %q", diags, progress)
				}
				if got := r.provisionedIDs(); !slices.Equal(got, []string{"*1", "*2"}) {
					t.Errorf("commands for %v, want one for each radio", got)
				}
			})
		})
	}
}

func TestActionWifiRadioProvisionStopsAtTheTimeout(t *testing.T) {
	testActionTransports(t, func(t *testing.T, transport string) {
		r := newFakeRouter(t)
		r.radios = testWifiRadios()
		r.handle(wifiRadioProvision, func(map[string]string) fakeReply { return fakeReply{delay: 3 * time.Second} })
		s := newTestActionServer(t, transport, r)

		diags, _ := s.invoke(context.Background(), wifiRadioProvisionAction, map[string]any{"ids": testStringSet("*1", "*2"), "timeout": "1s"})
		wantDiagnostic(t, diags, "(*1) was sent and may have run", "(*2) did not run")
		if got := r.provisionedIDs(); !slices.Equal(got, []string{"*1"}) {
			t.Errorf("commands for %v, want one", got)
		}
	})
}

func TestActionWifiRadioProvisionFailsWithoutTheLookup(t *testing.T) {
	testActionTransports(t, func(t *testing.T, transport string) {
		r := newFakeRouter(t)
		r.radios = testWifiRadios()
		s := newTestActionServer(t, transport, r)
		r.restart(time.Minute)

		diags, _ := s.invoke(context.Background(), wifiRadioProvisionAction, map[string]any{"ids": testStringSet("*1"), "timeout": "2s"})
		wantDiagnostic(t, diags, "ERROR", "Failed to read the radios", "did not run")
		if len(r.sent()) != 0 {
			t.Errorf("commands = %v, want none", r.sent())
		}
	})
}

func TestActionWifiRadioProvisionValidates(t *testing.T) {
	macs, ids := testStringSet("02:00:00:00:01:0A"), testStringSet("*1")

	for _, tc := range []struct {
		name   string
		values map[string]any
		want   string
	}{
		{"no config block", nil, "Set radio_macs or ids"},
		{"no selector", map[string]any{"timeout": "10s"}, "Set radio_macs or ids"},
		{"no addresses", map[string]any{"radio_macs": testStringSet()}, "radio_macs must have at least one value"},
		{"no IDs", map[string]any{"ids": testStringSet()}, "ids must have at least one value"},
		{"null address", map[string]any{"radio_macs": testStringSet(nil)}, "48-bit MAC addresses"},
		{"empty address", map[string]any{"radio_macs": testStringSet("")}, "48-bit MAC addresses"},
		{"one wrong address", map[string]any{"radio_macs": testStringSet("02:00:00:00:01:0A", "wifi1")}, "48-bit MAC addresses"},
		{"null ID", map[string]any{"ids": testStringSet(nil)}, "RouterOS .id values"},
		{"empty ID", map[string]any{"ids": testStringSet("")}, "RouterOS .id values"},
		{"list number as ID", map[string]any{"ids": testStringSet("0")}, "RouterOS .id values"},
		{"addresses and IDs", map[string]any{"radio_macs": macs, "ids": ids}, "ids cannot be used with radio_macs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newFakeRouter(t)
			r.radios = testWifiRadios()
			r.handle(wifiRadioProvision, func(map[string]string) fakeReply { return fakeReply{} })
			s := newTestActionServer(t, "API", r)

			wantDiagnostic(t, s.validate(wifiRadioProvisionAction, tc.values), "ERROR", tc.want)

			// A value that is unknown during the validation can turn out to be this one when the action runs.
			got, _ := s.invoke(context.Background(), wifiRadioProvisionAction, tc.values)
			wantDiagnostic(t, got, "ERROR", tc.want)
			if len(r.sent()) != 0 {
				t.Errorf("commands = %v, want none", r.sent())
			}
		})
	}

	testClearProviderEnv(t)
	s := &testActionServer{ProviderServer: testMuxServer(t, NewProvider()), t: t}
	for name, values := range map[string]map[string]any{
		"unknown addresses":       {"radio_macs": tftypes.UnknownValue},
		"unknown address":         {"radio_macs": testStringSet(tftypes.UnknownValue)},
		"unknown IDs":             {"ids": tftypes.UnknownValue},
		"unknown ID":              {"ids": testStringSet(tftypes.UnknownValue)},
		"addresses, unknown IDs":  {"radio_macs": macs, "ids": tftypes.UnknownValue},
		"unknown addresses, IDs":  {"radio_macs": tftypes.UnknownValue, "ids": ids},
		"addresses in every form": {"radio_macs": testStringSet("02:00:00:00:01:0a", "02-00-00-00-01-0B", "02000000010C")},
	} {
		if got := s.validate(wifiRadioProvisionAction, values); got != "" {
			t.Errorf("%s: diagnostics = %q, want none", name, got)
		}
	}
}

// The routers in CI have no radio. This covers the refusals, the lookup and the name of the argument, but not the
// provisioning of a radio.
func TestAccActionInterfaceWifiRadioProvision(t *testing.T) {
	const missing = "*FFFFFE"
	config := func(values string) string {
		return providerConfig + fmt.Sprintf(`
action "routeros_interface_wifi_radio_provision" "test" {
  config {
    %s
  }
}
`, values) + testAccActionTrigger("action.routeros_interface_wifi_radio_provision.test")
	}

	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, testAccActionCase(t, name,
				resource.TestStep{Config: config(""), PlanOnly: true, ExpectError: regexp.MustCompile(`Missing radio`)},
				resource.TestStep{Config: config(`radio_macs = []`), PlanOnly: true, ExpectError: regexp.MustCompile(`Missing radio`)},
			))

			// A failed action leaves its trigger in the state, so a second step with the same trigger would not run it.
			for _, step := range []resource.TestStep{
				{
					Config: `
resource "terraform_data" "radios" {
  input = ""
}
` + config(`radio_macs = compact([terraform_data.radios.output])`),
					ExpectError: regexp.MustCompile(`Missing radio`),
				},
				{
					Config:      config(`radio_macs = ["02:00:00:00:01:0a"]`),
					ExpectError: regexp.MustCompile(`(?s)Radio not found.*02:00:00:00:01:0A`),
				},
				{
					Config:      config(fmt.Sprintf(`ids = [%q]`, missing)),
					ExpectError: regexp.MustCompile(`(?s)Radio not found.*\*FFFFFE`),
				},
			} {
				resource.Test(t, testAccActionCase(t, name, step))
			}

			resource.Test(t, testAccActionCase(t, name,
				resource.TestStep{
					Config: providerConfig + `data "routeros_interface_wifi_radios" "test" {}`,
					Check: func(*terraform.State) error {
						configured, err := testAccActionClient()
						if err != nil {
							return err
						}
						client, ok := configured.(contextClient)
						if !ok {
							return fmt.Errorf("got the client %T", configured)
						}

						_, err = runCommand(context.Background(), client, wifiRadioProvision, MikrotikItem{"numbers": missing})
						if err == nil {
							t.Log("provisioning a radio that does not exist is a success")
							return nil
						}
						cause := commandCause(err)
						t.Logf("provisioning a radio that does not exist: state %d, %s", commandStateOf(err), cause)
						if strings.Contains(cause, "no such command") || strings.Contains(cause, "unknown parameter") {
							return fmt.Errorf("the router does not know %s with numbers: %s", wifiRadioProvision, cause)
						}
						return nil
					},
				},
			))
		})
	}
}
