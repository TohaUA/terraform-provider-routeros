package routeros

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// testWifiClients has one client with two entries: APs of different connect groups accept the same MAC address. The last
// client uses Multi-Link Operation, in the form of https://manual.mikrotik.com/docs/wireless/wifi/multi-link-operation/
func testWifiClients() []MikrotikItem {
	return []MikrotikItem{
		{".id": "*1", "interface": "wifi1", "mac-address": "02:00:00:00:00:0A", "ssid": "home"},
		{".id": "*2", "interface": "wifi1", "mac-address": "02:00:00:00:00:0B", "ssid": "home"},
		{".id": "*3", "interface": "wifi2", "mac-address": "02:00:00:00:00:0B", "ssid": "guest"},
		{".id": "*1A", "interface": "wifi2", "mac-address": "02:00:00:00:00:0C", "ssid": "guest"},
		{
			".id": "*1B", "interface": "mld1", "mac-address": "02:00:00:00:00:0E", "ssid": "home",
			"mld-interfaces": "wifi3,wifi1,wifi2", "mld-link-addresses": "02:00:00:00:03:0E,02:00:00:00:01:0E,02:00:00:00:02:0E",
		},
	}
}

// removeClient removes the entry and then answers with the reply.
func removeClient(r *fakeRouter, reply fakeReply) func(map[string]string) fakeReply {
	return func(args map[string]string) fakeReply {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.clients = slices.DeleteFunc(r.clients, func(entry MikrotikItem) bool { return entry[".id"] == args[".id"] })
		return reply
	}
}

func (r *fakeRouter) removedIDs() []string {
	var ids []string
	for _, command := range r.sent() {
		ids = append(ids, command.args[".id"])
	}
	return ids
}

func TestActionWifiRegistrationTableRemoveSelects(t *testing.T) {
	for _, tc := range []struct {
		name     string
		values   map[string]any
		want     []string // the IDs of the commands
		progress string
	}{
		{"address", map[string]any{"mac_address": "02:00:00:00:00:0A"}, []string{"*1"}, "Removed 02:00:00:00:00:0A on wifi1"},
		{"address in lower case", map[string]any{"mac_address": "02:00:00:00:00:0a"}, []string{"*1"}, "Removed"},
		{"address in another notation", map[string]any{"mac_address": "0200.0000.000a"}, []string{"*1"}, "Removed"},
		{"address with two entries", map[string]any{"mac_address": "02:00:00:00:00:0B"}, []string{"*2", "*3"}, "Removed 02:00:00:00:00:0B on wifi2"},
		{"address and interface", map[string]any{"mac_address": "02:00:00:00:00:0b", "interface": "wifi2"}, []string{"*3"}, "Removed"},
		{"ID", map[string]any{"id": "*1A"}, []string{"*1A"}, "Removed 02:00:00:00:00:0C on wifi2"},
		{"ID in lower case", map[string]any{"id": "*1a"}, []string{"*1A"}, "Removed"},
		{"MLO client on its MLD interface", map[string]any{"mac_address": "02:00:00:00:00:0E", "interface": "mld1"}, []string{"*1B"}, "Removed 02:00:00:00:00:0E on mld1"},
		{"MLO client on a radio interface", map[string]any{"mac_address": "02:00:00:00:00:0E", "interface": "wifi1"}, []string{"*1B"}, "Removed 02:00:00:00:00:0E on mld1"},
		{"MLO client by a link address", map[string]any{"mac_address": "02:00:00:00:02:0e"}, []string{"*1B"}, "Removed 02:00:00:00:00:0E on mld1"},
		{"MLO client by a link address and a radio interface", map[string]any{"mac_address": "02:00:00:00:02:0E", "interface": "wifi2"}, []string{"*1B"}, "Removed"},
		{"MLO client on another interface", map[string]any{"mac_address": "02:00:00:00:00:0E", "interface": "wifi"}, nil, "MAC address 02:00:00:00:00:0E on wifi"},
		{"unknown address", map[string]any{"mac_address": "02:00:00:00:00:0D"}, nil, "Nothing to remove: the registration table has no entry with MAC address 02:00:00:00:00:0D"},
		{"address on another interface", map[string]any{"mac_address": "02:00:00:00:00:0A", "interface": "wifi2"}, nil, "MAC address 02:00:00:00:00:0A on wifi2"},
		{"unknown ID", map[string]any{"id": "*F"}, nil, "Nothing to remove: the registration table has no entry with .id *F"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testActionTransports(t, func(t *testing.T, transport string) {
				r := newFakeRouter(t)
				r.clients = testWifiClients()
				r.handle(wifiRegistrationTableRemove, removeClient(r, fakeReply{}))
				s := newTestActionServer(t, transport, r)

				diags, progress := s.invoke(context.Background(), "routeros_interface_wifi_registration_table_remove", tc.values)
				if diags != "" {
					t.Fatalf("diagnostics: %s", diags)
				}
				if got := r.removedIDs(); !slices.Equal(got, tc.want) {
					t.Errorf("removed %v, want %v", got, tc.want)
				}
				if got := strings.Join(progress, "\n"); !strings.Contains(got, tc.progress) {
					t.Errorf("progress = %q, want it to contain %q", got, tc.progress)
				}
			})
		})
	}
}

// The table is empty, for example because no client is connected or the router has no Wi-Fi interface.
func TestActionWifiRegistrationTableRemoveFromAnEmptyTable(t *testing.T) {
	testActionTransports(t, func(t *testing.T, transport string) {
		r := newFakeRouter(t)
		s := newTestActionServer(t, transport, r)

		diags, progress := s.invoke(context.Background(), "routeros_interface_wifi_registration_table_remove", map[string]any{"mac_address": "02:00:00:00:00:0A"})
		if diags != "" || len(progress) != 1 || !strings.Contains(progress[0], "Nothing to remove") {
			t.Errorf("diagnostics = %q, progress = %q", diags, progress)
		}
		if len(r.sent()) != 0 {
			t.Errorf("commands = %v, want none", r.sent())
		}
	})
}

// The entry goes away while the command is on its way, or the reply gets lost after the removal. The texts and the status
// of the replies are made up: the action must not depend on them.
func TestActionWifiRegistrationTableRemoveOfAnEntryThatIsGone(t *testing.T) {
	for name, reply := range map[string]fakeReply{
		"rejected":           {trap: "no such item"},
		"not found":          {trap: "gone", status: http.StatusNotFound},
		"server error":       {trap: "gone", status: http.StatusInternalServerError},
		"connection closed":  {closed: true},
		"reported in a row":  {rows: []MikrotikItem{{"status": "failed"}}},
		"interrupted by API": {trap: "interrupted", category: "2"},
	} {
		t.Run(name, func(t *testing.T) {
			testActionTransports(t, func(t *testing.T, transport string) {
				r := newFakeRouter(t)
				r.clients = testWifiClients()
				r.handle(wifiRegistrationTableRemove, removeClient(r, reply))
				s := newTestActionServer(t, transport, r)
				testIdleSessions(s)

				diags, progress := s.invoke(context.Background(), "routeros_interface_wifi_registration_table_remove", map[string]any{"mac_address": "02:00:00:00:00:0A"})
				if diags != "" {
					t.Errorf("diagnostics = %q", diags)
				}
				if got := strings.Join(progress, "\n"); !strings.Contains(got, "no longer in the registration table") {
					t.Errorf("progress = %q", got)
				}
				if got := r.removedIDs(); !slices.Equal(got, []string{"*1"}) {
					t.Errorf("commands for %v, want one", got)
				}
			})
		})
	}
}

// A failure for one entry leaves the others alone, and the error names the one that is still there.
func TestActionWifiRegistrationTableRemoveReportsEachEntry(t *testing.T) {
	testActionTransports(t, func(t *testing.T, transport string) {
		r := newFakeRouter(t)
		r.clients = testWifiClients()
		remove := removeClient(r, fakeReply{})
		r.handle(wifiRegistrationTableRemove, func(args map[string]string) fakeReply {
			if args[".id"] == "*2" {
				return fakeReply{trap: "not enough permissions (9)", status: http.StatusInternalServerError}
			}
			return remove(args)
		})
		s := newTestActionServer(t, transport, r)

		diags, progress := s.invoke(context.Background(), "routeros_interface_wifi_registration_table_remove", map[string]any{"mac_address": "02:00:00:00:00:0B"})
		wantDiagnostic(t, diags, "ERROR", "answered with an error", "02:00:00:00:00:0B on wifi1 failed", "not enough permissions")
		if strings.Contains(diags, "wifi2") || !slices.Equal(progress, []string{"Removed 02:00:00:00:00:0B on wifi2"}) {
			t.Errorf("diagnostics = %q, progress = %q", diags, progress)
		}
		if got := r.removedIDs(); !slices.Equal(got, []string{"*2", "*3"}) {
			t.Errorf("commands for %v, want one for each entry", got)
		}
	})
}

// Without the lookup, nobody knows whether the entry is gone. The error of the command must not get lost.
func TestActionWifiRegistrationTableRemoveKeepsTheErrorWithoutALookup(t *testing.T) {
	previous := lookupTimeout
	lookupTimeout = 200 * time.Millisecond
	t.Cleanup(func() { lookupTimeout = previous })

	testActionTransports(t, func(t *testing.T, transport string) {
		r := newFakeRouter(t)
		r.clients = testWifiClients()
		remove := removeClient(r, fakeReply{closed: true})
		r.handle(wifiRegistrationTableRemove, func(args map[string]string) fakeReply {
			reply := remove(args)
			r.mu.Lock()
			defer r.mu.Unlock()
			r.stalled = 1
			return reply
		})
		s := newTestActionServer(t, transport, r)

		diags, _ := s.invoke(context.Background(), "routeros_interface_wifi_registration_table_remove", map[string]any{"mac_address": "02:00:00:00:00:0A"})
		wantDiagnostic(t, diags, "ERROR", "may have run", "02:00:00:00:00:0A on wifi1")
		if got := r.removedIDs(); !slices.Equal(got, []string{"*1"}) {
			t.Errorf("commands for %v, want one", got)
		}
	})
}

func TestActionWifiRegistrationTableRemoveStopsWhenCancelled(t *testing.T) {
	testActionTransports(t, func(t *testing.T, transport string) {
		r := newFakeRouter(t)
		r.clients = testWifiClients()
		ctx, cancel := context.WithCancel(context.Background())
		r.handle(wifiRegistrationTableRemove, func(map[string]string) fakeReply {
			time.AfterFunc(100*time.Millisecond, cancel)
			return fakeReply{delay: 2 * time.Second}
		})
		s := newTestActionServer(t, transport, r)

		start := time.Now()
		diags, _ := s.invoke(ctx, "routeros_interface_wifi_registration_table_remove", map[string]any{"mac_address": "02:00:00:00:00:0B"})
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Errorf("the action went on for %s", elapsed)
		}
		wantDiagnostic(t, diags, "on wifi1 was sent and may have run", "on wifi2 did not run")
		if got := r.removedIDs(); !slices.Equal(got, []string{"*2"}) {
			t.Errorf("commands for %v, want one", got)
		}
	})
}

func TestActionWifiRegistrationTableRemoveFailsBeforeSending(t *testing.T) {
	testActionTransports(t, func(t *testing.T, transport string) {
		r := newFakeRouter(t)
		r.clients = testWifiClients()
		s := newTestActionServer(t, transport, r)
		r.restart(time.Minute)

		diags, _ := s.invoke(context.Background(), "routeros_interface_wifi_registration_table_remove", map[string]any{"mac_address": "02:00:00:00:00:0A", "timeout": "2s"})
		wantDiagnostic(t, diags, "ERROR", "did not run")
		if len(r.sent()) != 0 {
			t.Errorf("commands = %v, want none", r.sent())
		}
	})
}

// The routers in CI have no Wi-Fi client. This covers the lookup and what the router answers for an entry that does not
// exist, but not the removal of a client.
func TestAccActionInterfaceWifiRegistrationTableRemove(t *testing.T) {
	const missing = "*FFFFFE"

	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, testAccActionCase(t, name, resource.TestStep{
				Config: providerConfig + fmt.Sprintf(`
action "routeros_interface_wifi_registration_table_remove" "address" {
  config {
    mac_address = "02:00:00:00:00:0a"
  }
}

action "routeros_interface_wifi_registration_table_remove" "interface" {
  config {
    mac_address = "02:00:00:00:00:0A"
    interface   = "tfacc-wifi"
  }
}

action "routeros_interface_wifi_registration_table_remove" "id" {
  config {
    id = %q
  }
}
`, missing) + testAccActionTrigger("action.routeros_interface_wifi_registration_table_remove.address",
					"action.routeros_interface_wifi_registration_table_remove.interface",
					"action.routeros_interface_wifi_registration_table_remove.id"),
				Check: func(*terraform.State) error {
					configured, err := testAccActionClient()
					if err != nil {
						return err
					}
					client, ok := configured.(contextClient)
					if !ok {
						return fmt.Errorf("got the client %T", configured)
					}

					_, err = runCommand(context.Background(), client, wifiRegistrationTableRemove, MikrotikItem{".id": missing})
					if err != nil {
						t.Logf("removing an entry that does not exist: state %d, %s", commandStateOf(err), commandCause(err))
						if strings.Contains(commandCause(err), "no such command") {
							return fmt.Errorf("the router has no %s: %s", wifiRegistrationTableRemove, commandCause(err))
						}
					} else {
						t.Log("removing an entry that does not exist is a success")
					}

					// The action sees the entry, and the client leaves before the command arrives.
					resp := &action.InvokeResponse{SendProgress: func(event action.InvokeProgressEvent) { t.Log(event.Message) }}
					removeWifiClient(context.Background(), client,
						MikrotikItem{".id": missing, "mac-address": "02:00:00:00:00:0A", "interface": "tfacc-wifi"}, resp)
					if resp.Diagnostics.HasError() {
						return fmt.Errorf("an entry that is gone is an error: %v", resp.Diagnostics)
					}
					return nil
				},
			}))
		})
	}
}
