package routeros

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"net"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-log/tflogtest"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// testActionServer is the mux server configured for a fake router over one transport.
type testActionServer struct {
	tfprotov6.ProviderServer
	t      *testing.T
	router *fakeRouter
	sdk    *schema.Provider
	logs   bytes.Buffer
}

func newTestActionServer(t *testing.T, transport string, router *fakeRouter) *testActionServer {
	t.Helper()
	testClearProviderEnv(t)

	previous := restartPollInterval
	restartPollInterval = 20 * time.Millisecond
	t.Cleanup(func() { restartPollInterval = previous })

	sdkProvider := NewProvider()
	s := &testActionServer{ProviderServer: testMuxServer(t, sdkProvider), t: t, router: router, sdk: sdkProvider}
	diags := testConfigureServer(t, s, map[string]any{
		"hosturl": router.hostURL(t, transport), "username": "admin", "password": "secret", "rest_timeout": 1,
	})
	if testHasErrorDiagnostic(diags) {
		t.Fatalf("ConfigureProvider() returned an error: %+v", diags[0])
	}

	return s
}

// config encodes the values. Without any, it is what Terraform sends for an action without a config block: a null object.
func (s *testActionServer) config(name string, values map[string]any) *tfprotov6.DynamicValue {
	s.t.Helper()

	actionSchema, ok := testProviderSchema(s.t, s).ActionSchemas[name]
	if !ok {
		s.t.Fatalf("the provider does not serve the action %s", name)
	}
	value := tftypes.NewValue(actionSchema.Schema.ValueType(), nil)
	if values != nil {
		value = testProviderConfigValue(s.t, actionSchema.Schema, values)
	}
	config, err := tfprotov6.NewDynamicValue(value.Type(), value)
	if err != nil {
		s.t.Fatal(err)
	}

	return &config
}

func (s *testActionServer) validate(name string, values map[string]any) string {
	s.t.Helper()

	resp, err := s.ProviderServer.(tfprotov6.ActionServer).ValidateActionConfig(context.Background(),
		&tfprotov6.ValidateActionConfigRequest{ActionType: name, Config: s.config(name, values)})
	if err != nil {
		s.t.Fatal(err)
	}

	return testDiagnosticText(resp.Diagnostics)
}

// invoke returns the text of all diagnostics, empty on a success without warnings, and the progress messages.
func (s *testActionServer) invoke(ctx context.Context, name string, values map[string]any) (diags string, progress []string) {
	s.t.Helper()

	stream, err := s.ProviderServer.(tfprotov6.ActionServer).InvokeAction(tflogtest.RootLogger(ctx, &s.logs),
		&tfprotov6.InvokeActionRequest{ActionType: name, Config: s.config(name, values)})
	if err != nil {
		s.t.Fatal(err)
	}

	completed := false
	for event := range stream.Events {
		switch event := event.Type.(type) {
		case tfprotov6.ProgressInvokeActionEventType:
			progress = append(progress, event.Message)
		case tfprotov6.CompletedInvokeActionEventType:
			completed, diags = true, testDiagnosticText(event.Diagnostics)
		}
	}
	if !completed {
		s.t.Fatal("the action did not complete")
	}

	return diags, progress
}

func testDiagnosticText(diags []*tfprotov6.Diagnostic) string {
	var lines []string
	for _, d := range diags {
		lines = append(lines, d.Severity.String()+": "+d.Summary+": "+d.Detail)
	}

	return strings.Join(lines, "\n")
}

func testActionTransports(t *testing.T, test func(t *testing.T, transport string)) {
	t.Helper()
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) { test(t, transport) })
	}
}

func wantDiagnostic(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, text := range want {
		if !strings.Contains(got, text) {
			t.Errorf("diagnostics = %q, want them to contain %q", got, text)
		}
	}
}

// addFile answers a command the way RouterOS does: with nothing, after it wrote the file.
func addFile(r *fakeRouter, argument, extension string) func(map[string]string) fakeReply {
	return func(args map[string]string) fakeReply {
		r.mu.Lock()
		defer r.mu.Unlock()
		name := args[argument] + extension
		r.files = slices.DeleteFunc(r.files, func(file MikrotikItem) bool { return file["name"] == name })
		r.files = append(r.files, MikrotikItem{
			".id": "*1", "name": name, "size": "100", "contents": "file-content", "last-modified": time.Now().Format(time.DateTime),
		})
		return fakeReply{}
	}
}

func signCertificate(r *fakeRouter, rows ...MikrotikItem) func(map[string]string) fakeReply {
	return func(args map[string]string) fakeReply {
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, cert := range r.certs {
			if cert[".id"] == args["number"] {
				cert["fingerprint"] = "ab12"
				if args["name"] != "" {
					cert["name"] = args["name"]
				}
			}
		}
		return fakeReply{rows: rows}
	}
}

func TestActionsSendTheDocumentedCommand(t *testing.T) {
	for _, tc := range []struct {
		name, action string
		config       map[string]any
		path         string
		handler      func(r *fakeRouter) func(map[string]string) fakeReply
		args         map[string]string
	}{
		{
			"encrypted backup", "routeros_system_backup_save", map[string]any{"name": "nightly", "password": "s3cret"},
			"/system/backup/save", func(r *fakeRouter) func(map[string]string) fakeReply { return addFile(r, "name", ".backup") },
			map[string]string{"name": "nightly", "password": "s3cret", "encryption": "aes-sha256"},
		},
		{
			"rc4 backup", "routeros_system_backup_save", map[string]any{"name": "old", "password": "s3cret", "encryption": "rc4"},
			"/system/backup/save", func(r *fakeRouter) func(map[string]string) fakeReply { return addFile(r, "name", ".backup") },
			map[string]string{"name": "old", "password": "s3cret", "encryption": "rc4"},
		},
		{
			"unencrypted backup", "routeros_system_backup_save", map[string]any{"name": "plain", "dont_encrypt": true},
			"/system/backup/save", func(r *fakeRouter) func(map[string]string) fakeReply { return addFile(r, "name", ".backup") },
			map[string]string{"name": "plain", "dont-encrypt": "yes"},
		},
		{
			"export", "routeros_export", map[string]any{"file": "config"},
			"/export", func(r *fakeRouter) func(map[string]string) fakeReply { return addFile(r, "file", ".rsc") },
			map[string]string{"file": "config", "hide-sensitive": ""},
		},
		{
			"export with secrets", "routeros_export", map[string]any{"file": "config", "show_sensitive": true},
			"/export", func(r *fakeRouter) func(map[string]string) fakeReply { return addFile(r, "file", ".rsc") },
			map[string]string{"file": "config", "show-sensitive": ""},
		},
		{
			"self-signed certificate", "routeros_system_certificate_sign", map[string]any{"certificate": "root"},
			"/certificate/sign", func(r *fakeRouter) func(map[string]string) fakeReply {
				return signCertificate(r, MikrotikItem{"progress": "signing"}, MikrotikItem{"progress": "done"})
			},
			map[string]string{"number": "*2"},
		},
		{
			"certificate with every argument", "routeros_system_certificate_sign",
			map[string]any{"certificate": "root", "ca": "ca", "ca_crl_host": "192.0.2.1", "name": "signed"},
			"/certificate/sign", func(r *fakeRouter) func(map[string]string) fakeReply { return signCertificate(r) },
			map[string]string{"number": "*2", "ca": "ca", "ca-crl-host": "192.0.2.1", "name": "signed"},
		},
		{
			"Wi-Fi client", "routeros_interface_wifi_registration_table_remove", map[string]any{"mac_address": "02:00:00:00:00:0a"},
			wifiRegistrationTableRemove, func(r *fakeRouter) func(map[string]string) fakeReply { return removeClient(r, fakeReply{}) },
			map[string]string{".id": "*1"},
		},
		{
			"Wi-Fi radio", wifiRadioProvisionAction, map[string]any{"radio_macs": testStringSet("02:00:00:00:01:0a")},
			wifiRadioProvision, func(*fakeRouter) func(map[string]string) fakeReply {
				return func(map[string]string) fakeReply { return fakeReply{} }
			},
			map[string]string{"numbers": "*1"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testActionTransports(t, func(t *testing.T, transport string) {
				r := newFakeRouter(t)
				r.certs = []MikrotikItem{{".id": "*1", "name": "ca", "fingerprint": "ff"}, {".id": "*2", "name": "root"}}
				r.clients, r.radios = testWifiClients(), testWifiRadios()
				r.handle(tc.path, tc.handler(r))
				s := newTestActionServer(t, transport, r)

				if diags, _ := s.invoke(context.Background(), tc.action, tc.config); diags != "" {
					t.Fatalf("diagnostics: %s", diags)
				}
				if got, want := r.sent(), []fakeCommand{{tc.path, tc.args}}; !reflect.DeepEqual(got, want) {
					t.Errorf("commands = %v, want %v", got, want)
				}
				for _, secret := range []string{"s3cret", "file-content"} {
					if strings.Contains(s.logs.String(), secret) {
						t.Errorf("the log contains %q", secret)
					}
				}
				if s.logs.Len() == 0 {
					t.Error("nothing was logged, so the search for secrets proves nothing")
				}
			})
		})
	}
}

// Terraform validates and plans an action without running it. Neither may reach the router.
func TestActionsPlanDoesNotContactRouter(t *testing.T) {
	r := newFakeRouter(t)
	s := newTestActionServer(t, "API", r)
	before, logins := r.requests(), r.logins

	for name, values := range testActionConfigs {
		if diags := s.validate(name, values); diags != "" {
			t.Errorf("%s: validation: %s", name, diags)
		}
		resp, err := s.ProviderServer.(tfprotov6.ActionServer).PlanAction(context.Background(),
			&tfprotov6.PlanActionRequest{ActionType: name, Config: s.config(name, values)})
		if err != nil || len(resp.Diagnostics) != 0 {
			t.Errorf("%s: PlanAction() = %+v, %v", name, resp, err)
		}
	}
	if got := r.requests(); got != before || r.logins != logins {
		t.Errorf("the router received %d requests and %d logins", got-before, r.logins-logins)
	}
}

// testActionConfigs holds a minimal valid configuration of every action.
var testActionConfigs = map[string]map[string]any{
	"routeros_export":                                   {"file": "config"},
	"routeros_interface_wifi_radio_provision":           {"radio_macs": testStringSet("02:00:00:00:01:0A")},
	"routeros_interface_wifi_registration_table_remove": {"mac_address": "02:00:00:00:00:0A"},
	"routeros_system_backup_save":                       {"name": "nightly", "password": "s3cret"},
	"routeros_system_certificate_sign":                  {"certificate": "root"},
	"routeros_system_package_update_install":            nil,
	"routeros_system_reboot":                            nil,
}

func TestActionsNeedAConfiguredProvider(t *testing.T) {
	testClearProviderEnv(t)
	url, requests := testRESTRouter(t)
	s := &testActionServer{ProviderServer: testMuxServer(t, NewProvider()), t: t}

	invokeAll := func(want string) {
		for name, values := range testActionConfigs {
			got, _ := s.invoke(context.Background(), name, values)
			wantDiagnostic(t, got, "ERROR", want)
		}
	}
	invokeAll("needs a configured provider")

	values := map[string]any{"hosturl": url, "username": "admin", "password": tftypes.UnknownValue}
	testConfigureServer(t, s, values)
	invokeAll("not known yet: password")

	// On its own, the Framework provider has to refuse as well. It needs only the resources that it lists: routerServer has to stand around some others.
	p := NewProvider()
	maps.DeleteFunc(p.ResourcesMap, func(name string, _ *schema.Resource) bool {
		return !slices.ContainsFunc(listedResources, func(listed listedResource) bool { return listed.typeName == name })
	})
	s.ProviderServer = providerserver.NewProtocol6(newFrameworkProvider(p))()
	testConfigureServer(t, s, values)
	invokeAll("not known yet: password")
	if got := requests.Load(); got != 0 {
		t.Errorf("the router received %d requests", got)
	}
}

func TestActionsValidate(t *testing.T) {
	const removeAction = "routeros_interface_wifi_registration_table_remove"
	testClearProviderEnv(t)
	s := &testActionServer{ProviderServer: testMuxServer(t, NewProvider()), t: t}

	for _, tc := range []struct {
		name, action string
		values       map[string]any
		want         string
	}{
		{"backup without a choice", "routeros_system_backup_save", map[string]any{"name": "a"}, "dont_encrypt"},
		{"backup with encryption refused by false", "routeros_system_backup_save", map[string]any{"name": "a", "dont_encrypt": false}, "dont_encrypt"},
		{"backup with an empty password", "routeros_system_backup_save", map[string]any{"name": "a", "password": ""}, "must not be empty"},
		{"backup with both", "routeros_system_backup_save", map[string]any{"name": "a", "password": "p", "dont_encrypt": true}, "dont_encrypt"},
		{"backup with an algorithm but no encryption", "routeros_system_backup_save", map[string]any{"name": "a", "encryption": "rc4", "dont_encrypt": true}, "encryption"},
		{"backup with an unknown algorithm", "routeros_system_backup_save", map[string]any{"name": "a", "password": "p", "encryption": "des"}, "aes-sha256"},
		{"backup with an unknown password", "routeros_system_backup_save", map[string]any{"name": "a", "password": tftypes.UnknownValue}, ""},
		{"backup name with the extension", "routeros_system_backup_save", map[string]any{"name": "a.backup", "password": "p"}, ".backup"},
		{"export name with the extension", "routeros_export", map[string]any{"file": "a.rsc"}, ".rsc"},
		{"export name with a leading slash", "routeros_export", map[string]any{"file": "/flash/a"}, "start with /"},
		{"backup name with a leading slash", "routeros_system_backup_save", map[string]any{"name": "/a", "password": "p"}, "start with /"},
		{"export without a name", "routeros_export", map[string]any{"file": ""}, "must not be empty"},
		{"certificate without a name", "routeros_system_certificate_sign", map[string]any{"certificate": ""}, "must not be empty"},
		{"timeout without a unit", "routeros_system_reboot", map[string]any{"timeout": "300"}, "timeout"},
		{"negative timeout", "routeros_system_reboot", map[string]any{"timeout": "-5m"}, "timeout"},
		{"unknown timeout", "routeros_system_reboot", map[string]any{"timeout": tftypes.UnknownValue}, ""},
		{"client without a config block", removeAction, nil, "Set mac_address"},
		{"client by interface alone", removeAction, map[string]any{"interface": "wifi1"}, "Set mac_address"},
		{"client by address and ID", removeAction, map[string]any{"mac_address": "02:00:00:00:00:0A", "id": "*1"}, "id cannot be used with mac_address"},
		{"client by interface and ID", removeAction, map[string]any{"interface": "wifi1", "id": "*1"}, "interface cannot be used with id"},
		{"client by interface and unknown address", removeAction, map[string]any{"interface": "wifi1", "mac_address": tftypes.UnknownValue}, ""},
		{"client by unknown address or ID", removeAction, map[string]any{"mac_address": tftypes.UnknownValue, "id": "*1"}, ""},
		{"client by address or unknown ID", removeAction, map[string]any{"mac_address": "02:00:00:00:00:0A", "id": tftypes.UnknownValue}, ""},
		{"client by ID", removeAction, map[string]any{"id": "*1A"}, ""},
		{"client with a wrong address", removeAction, map[string]any{"mac_address": "02:00:00:00:0A"}, "48-bit MAC address"},
		{"client with a list number as ID", removeAction, map[string]any{"id": "0"}, "RouterOS .id"},
		{"client on an unnamed interface", removeAction, map[string]any{"mac_address": "02:00:00:00:00:0A", "interface": ""}, "must not be empty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := s.validate(tc.action, tc.values)
			if (got == "") != (tc.want == "") {
				t.Fatalf("diagnostics = %q, want %q", got, tc.want)
			}
			wantDiagnostic(t, got, tc.want)
		})
	}
}

// A value that is unknown during the validation can turn out to be invalid. With an empty password, for example, the
// backup would probably not be encrypted.
func TestActionsValidateFinalValues(t *testing.T) {
	for _, tc := range []struct {
		name, action string
		values       map[string]any
		want         string
	}{
		{"null password", "routeros_system_backup_save", map[string]any{"name": "a"}, "Missing password"},
		{"empty password", "routeros_system_backup_save", map[string]any{"name": "a", "password": ""}, "must not be empty"},
		{"unknown algorithm", "routeros_system_backup_save", map[string]any{"name": "a", "password": "p", "encryption": "des"}, "aes-sha256"},
		{"backup extension", "routeros_system_backup_save", map[string]any{"name": "a.backup", "password": "p"}, ".backup"},
		{"empty export name", "routeros_export", map[string]any{"file": ""}, "must not be empty"},
		{"empty authority", "routeros_system_certificate_sign", map[string]any{"certificate": "root", "ca": ""}, "must not be empty"},
		{"negative timeout", "routeros_system_reboot", map[string]any{"timeout": "-5m"}, "timeout"},
		{"null client", "routeros_interface_wifi_registration_table_remove", map[string]any{"interface": "wifi1"}, "Set mac_address"},
		{"client selected twice", "routeros_interface_wifi_registration_table_remove", map[string]any{"mac_address": "02:00:00:00:00:0A", "id": "*1"}, "cannot be used"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newFakeRouter(t)
			r.certs = []MikrotikItem{{".id": "*2", "name": "root"}}
			r.clients = testWifiClients()
			s := newTestActionServer(t, "API", r)

			got, _ := s.invoke(context.Background(), tc.action, tc.values)
			wantDiagnostic(t, got, "ERROR", tc.want)
			if len(r.sent()) != 0 {
				t.Errorf("commands = %v, want none", r.sent())
			}
		})
	}
}

// With a flash directory, RouterOS loses every other file at a reboot, for example the one after an update.
func TestActionsWarnAboutTheRAMDisk(t *testing.T) {
	for _, tc := range []struct{ action, path, argument, extension, flash string }{
		{"routeros_system_backup_save", "/system/backup/save", "name", ".backup", "directory"},
		{"routeros_system_backup_save", "/system/backup/save", "name", ".backup", "disk"},
		{"routeros_export", "/export", "file", ".rsc", "disk"},
	} {
		t.Run(tc.action+"/"+tc.flash, func(t *testing.T) {
			testActionTransports(t, func(t *testing.T, transport string) {
				r := newFakeRouter(t)
				r.files = []MikrotikItem{{".id": "*1", "name": "flash", "type": tc.flash}}
				r.handle(tc.path, addFile(r, tc.argument, tc.extension))
				s := newTestActionServer(t, transport, r)

				values := maps.Clone(testActionConfigs[tc.action])
				values[tc.argument] = "a"
				got, _ := s.invoke(context.Background(), tc.action, values)
				wantDiagnostic(t, got, "WARNING", "flash/a")
				if strings.Contains(got, "ERROR") {
					t.Errorf("diagnostics = %q, want only a warning", got)
				}

				values[tc.argument] = "flash/a"
				if got, _ := s.invoke(context.Background(), tc.action, values); got != "" {
					t.Errorf("diagnostics = %q", got)
				}
			})
		})
	}
}

// Whatever goes wrong with a command, the action fails, sends it once and tells whether it may have run.
func TestActionsReportFailures(t *testing.T) {
	updateCheck := func(map[string]string) fakeReply {
		return fakeReply{rows: []MikrotikItem{{"status": "New version is available", "installed-version": "7.25.3", "latest-version": "7.26"}}}
	}

	for _, tc := range []struct {
		action, path string
		prepare      func(r *fakeRouter)
		before       []string
	}{
		{"routeros_system_reboot", "/system/reboot", nil, nil},
		{
			"routeros_system_package_update_install", "/system/package/update/install",
			func(r *fakeRouter) { r.handle("/system/package/update/check-for-updates", updateCheck) },
			[]string{"/system/package/update/check-for-updates"},
		},
		{"routeros_system_package_update_install", "/system/package/update/check-for-updates", nil, nil},
		{"routeros_system_backup_save", "/system/backup/save", nil, nil},
		{"routeros_export", "/export", nil, nil},
		{
			"routeros_system_certificate_sign", "/certificate/sign",
			func(r *fakeRouter) { r.certs = []MikrotikItem{{".id": "*2", "name": "root"}} }, nil,
		},
		{
			"routeros_interface_wifi_registration_table_remove", wifiRegistrationTableRemove,
			func(r *fakeRouter) { r.clients = testWifiClients() }, nil,
		},
	} {
		for _, failure := range []struct {
			name    string
			reply   fakeReply
			timeout string
			want    []string
		}{
			{"rejected", fakeReply{trap: "not enough permissions (9) for s3cret"}, "5s", []string{"not enough permissions", "failed"}},
			{"failure row", fakeReply{rows: []MikrotikItem{{"status": "working"}, {"status": "ERROR: no space left"}}}, "5s", []string{"no space left"}},
			{"connection closed", fakeReply{closed: true}, "300ms", nil},
			{"no reply in time", fakeReply{delay: 400 * time.Millisecond}, "200ms", nil},
		} {
			t.Run(tc.path+"/"+failure.name, func(t *testing.T) {
				testActionTransports(t, func(t *testing.T, transport string) {
					r := newFakeRouter(t)
					if tc.prepare != nil {
						tc.prepare(r)
					}
					r.handle(tc.path, func(map[string]string) fakeReply { return failure.reply })
					s := newTestActionServer(t, transport, r)

					values := map[string]any{"timeout": failure.timeout}
					maps.Copy(values, testActionConfigs[tc.action])
					got, _ := s.invoke(context.Background(), tc.action, values)

					wantDiagnostic(t, got, append(failure.want, "ERROR")...)
					if failure.want == nil && strings.Contains(got, "did not run") {
						t.Errorf("diagnostics = %q, but the command may have run", got)
					}
					if strings.Contains(got+s.logs.String(), "s3cret") && tc.action == "routeros_system_backup_save" {
						t.Errorf("the password leaked: %s", got)
					}
					if want := append(slices.Clone(tc.before), tc.path); !slices.Equal(r.paths(), want) {
						t.Errorf("commands = %v, want %v", r.paths(), want)
					}
				})
			})
		}
	}
}

// RouterOS reports success, but the result is not there.
func TestActionsCheckTheResult(t *testing.T) {
	for action, path := range map[string]string{
		"routeros_system_backup_save": "/system/backup/save", "routeros_export": "/export",
		"routeros_system_certificate_sign": "/certificate/sign",
	} {
		t.Run(action, func(t *testing.T) {
			testActionTransports(t, func(t *testing.T, transport string) {
				r := newFakeRouter(t)
				r.certs = []MikrotikItem{{".id": "*2", "name": "root"}}
				r.handle(path, func(map[string]string) fakeReply { return fakeReply{rows: []MikrotikItem{{"progress": "odd"}}} })
				s := newTestActionServer(t, transport, r)

				values := maps.Clone(testActionConfigs[action])
				values["timeout"] = "200ms"
				got, _ := s.invoke(context.Background(), action, values)
				wantDiagnostic(t, got, "ERROR")
			})
		})
	}
}

// The file of an earlier run must not pass for the result of this one.
func TestActionsReplaceAnOldFile(t *testing.T) {
	for _, tc := range []struct{ action, path, argument, extension string }{
		{"routeros_system_backup_save", "/system/backup/save", "name", ".backup"},
		{"routeros_export", "/export", "file", ".rsc"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			testActionTransports(t, func(t *testing.T, transport string) {
				r := newFakeRouter(t)
				r.handle(tc.path, addFile(r, tc.argument, tc.extension))
				s := newTestActionServer(t, transport, r)

				// The second run follows within the second that RouterOS shows as the time of the file.
				for range 2 {
					if got, _ := s.invoke(context.Background(), tc.action, testActionConfigs[tc.action]); got != "" {
						t.Fatalf("diagnostics = %q", got)
					}
				}

				r.handle(tc.path, func(map[string]string) fakeReply { return fakeReply{} })
				values := maps.Clone(testActionConfigs[tc.action])
				values["timeout"] = "3s"
				got, _ := s.invoke(context.Background(), tc.action, values)
				wantDiagnostic(t, got, "ERROR", "from before the command")
			})
		})
	}
}

func TestActionCertificateSign(t *testing.T) {
	testActionTransports(t, func(t *testing.T, transport string) {
		r := newFakeRouter(t)
		r.certs = []MikrotikItem{{".id": "*1", "name": "signed", "fingerprint": "ff"}, {".id": "*2", "name": "root"}}
		s := newTestActionServer(t, transport, r)

		got, _ := s.invoke(context.Background(), "routeros_system_certificate_sign", map[string]any{"certificate": "other"})
		wantDiagnostic(t, got, "ERROR", `"other"`)
		got, _ = s.invoke(context.Background(), "routeros_system_certificate_sign", map[string]any{"certificate": "signed"})
		wantDiagnostic(t, got, "ERROR", "already signed")
		if len(r.sent()) != 0 {
			t.Fatalf("commands = %v, want none", r.sent())
		}

		// The reply is lost while the router goes on: the certificate is the proof.
		sign := signCertificate(r)
		r.handle("/certificate/sign", func(args map[string]string) fakeReply {
			time.AfterFunc(100*time.Millisecond, func() { sign(args) })
			return fakeReply{closed: true}
		})
		if got, _ := s.invoke(context.Background(), "routeros_system_certificate_sign", map[string]any{"certificate": "root"}); got != "" {
			t.Errorf("diagnostics = %q", got)
		}
		if got := r.paths(); !slices.Equal(got, []string{"/certificate/sign"}) {
			t.Errorf("commands = %v, want one", got)
		}
	})
}

// The connection breaks without a word while the router signs. A lookup that gets no answer must not use up the timeout.
func TestActionCertificateSignSurvivesAStuckLookup(t *testing.T) {
	previous := lookupTimeout
	lookupTimeout = 200 * time.Millisecond
	t.Cleanup(func() { lookupTimeout = previous })

	testActionTransports(t, func(t *testing.T, transport string) {
		r := newFakeRouter(t)
		r.certs = []MikrotikItem{{".id": "*2", "name": "root"}}
		sign := signCertificate(r)
		r.handle("/certificate/sign", func(args map[string]string) fakeReply {
			sign(args)
			r.mu.Lock()
			defer r.mu.Unlock()
			r.stalled = 1
			return fakeReply{closed: true}
		})
		s := newTestActionServer(t, transport, r)

		got, _ := s.invoke(context.Background(), "routeros_system_certificate_sign", map[string]any{"certificate": "root", "timeout": "2500ms"})
		if got != "" {
			t.Errorf("diagnostics = %q", got)
		}
	})
}

func testReadIdentity(s *testActionServer) error {
	_, err := ReadItems(nil, "/system/identity", s.sdk.Meta().(Client))
	return err
}

// testIdleSessions leaves two idle sessions in the pool of the native API, which die with the router.
func testIdleSessions(s *testActionServer) {
	if api, ok := s.sdk.Meta().(*ApiClient); ok {
		a, _ := api.pool.acquire()
		b, _ := api.pool.acquire()
		api.pool.release(a, true)
		api.pool.release(b, true)
	}
}

func TestActionRebootWaitsForTheRestart(t *testing.T) {
	for name, reply := range map[string]fakeReply{
		"confirmed": {}, "dropped": {closed: true}, "ended by the router": {trap: restSessionClosed},
	} {
		t.Run(name, func(t *testing.T) {
			testActionTransports(t, func(t *testing.T, transport string) {
				if name == "ended by the router" && transport == "API" {
					t.Skip("REST answers this for a session the router closed")
				}
				r := newFakeRouter(t)
				restarted := make(chan time.Time, 1)
				r.handle("/system/reboot", func(map[string]string) fakeReply {
					// The router answers for a moment before it goes down.
					time.AfterFunc(150*time.Millisecond, func() {
						r.restart(200 * time.Millisecond)
						restarted <- time.Now()
					})
					return reply
				})
				s := newTestActionServer(t, transport, r)
				testIdleSessions(s)

				diags, progress := s.invoke(context.Background(), "routeros_system_reboot", nil)
				if diags != "" {
					t.Fatalf("diagnostics: %s", diags)
				}
				select {
				case <-restarted:
				default:
					t.Error("the action returned before the router restarted")
				}
				if r.isDown() || len(progress) == 0 {
					t.Errorf("router down = %v, progress = %v", r.isDown(), progress)
				}
				if got := r.paths(); !slices.Equal(got, []string{"/system/reboot"}) {
					t.Errorf("commands = %v, want one reboot", got)
				}
				for range apiPoolSize {
					if err := testReadIdentity(s); err != nil {
						t.Errorf("a later request in the same run failed: %v", err)
					}
				}
			})
		})
	}
}

func TestActionRebootWithoutWaiting(t *testing.T) {
	testActionTransports(t, func(t *testing.T, transport string) {
		r := newFakeRouter(t)
		answer := func(reply fakeReply) {
			r.handle("/system/reboot", func(map[string]string) fakeReply { return reply })
		}
		answer(fakeReply{})
		s := newTestActionServer(t, transport, r)

		values := map[string]any{"wait": false}
		if got, _ := s.invoke(context.Background(), "routeros_system_reboot", values); got != "" {
			t.Errorf("diagnostics = %q", got)
		}

		r.handle("/system/reboot", func(map[string]string) fakeReply {
			r.restart(0)
			return fakeReply{closed: true}
		})
		testIdleSessions(s)
		got, _ := s.invoke(context.Background(), "routeros_system_reboot", values)
		wantDiagnostic(t, got, "WARNING", "not confirmed")
		if strings.Contains(got, "ERROR") {
			t.Errorf("diagnostics = %q, want only a warning", got)
		}
		if err := testReadIdentity(s); err != nil {
			t.Errorf("a request after the reboot failed: %v", err)
		}

		// A reply means that the router is up. The command may have waited behind another one and never have run.
		if transport == "REST" {
			for _, reply := range []fakeReply{{trap: restSessionClosed}, {status: http.StatusBadGateway}} {
				answer(reply)
				got, _ = s.invoke(context.Background(), "routeros_system_reboot", values)
				wantDiagnostic(t, got, "ERROR", "may have run")
			}
		}

		answer(fakeReply{delay: 400 * time.Millisecond})
		got, _ = s.invoke(context.Background(), "routeros_system_reboot", map[string]any{"wait": false, "timeout": "200ms"})
		wantDiagnostic(t, got, "ERROR", "may have run")
	})
}

// The router goes down without closing the connection, so neither a reply nor an error arrives.
func TestActionRebootWithoutAReply(t *testing.T) {
	previous := rebootReplyTimeout
	rebootReplyTimeout = 200 * time.Millisecond
	t.Cleanup(func() { rebootReplyTimeout = previous })

	testActionTransports(t, func(t *testing.T, transport string) {
		r := newFakeRouter(t)
		r.handle("/system/reboot", func(map[string]string) fakeReply {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.uptime, r.booted = 0, time.Now()
			return fakeReply{closed: true, delay: 3 * time.Second}
		})
		s := newTestActionServer(t, transport, r)

		if got, _ := s.invoke(context.Background(), "routeros_system_reboot", map[string]any{"timeout": "2500ms"}); got != "" {
			t.Errorf("diagnostics = %q", got)
		}
	})
}

// Another operation connects while the router goes down. Its session dies with the router and must not be lent again.
func TestActionRebootDropsSessionsOpenedMeanwhile(t *testing.T) {
	r := newFakeRouter(t)
	s := newTestActionServer(t, "API", r)
	pool := s.sdk.Meta().(*ApiClient).pool

	opened := make(chan *apiSession, 1)
	r.handle("/system/reboot", func(map[string]string) fakeReply {
		time.AfterFunc(100*time.Millisecond, func() {
			session, err := pool.acquire()
			if err != nil {
				t.Error(err)
			}
			opened <- session
			r.restart(50 * time.Millisecond)
		})
		return fakeReply{}
	})
	if got, _ := s.invoke(context.Background(), "routeros_system_reboot", nil); got != "" {
		t.Fatalf("diagnostics = %q", got)
	}

	pool.release(<-opened, true)
	if err := testReadIdentity(s); err != nil {
		t.Errorf("a later request got the dead session: %v", err)
	}
}

// What is known about a command decides whether the user may repeat it.
func TestCommandState(t *testing.T) {
	const path = "/system/reboot"
	command := func(s *testActionServer) error {
		_, err := runCommand(context.Background(), s.sdk.Meta().(contextClient), path, MikrotikItem{})
		return err
	}

	t.Run("no connection", func(t *testing.T) {
		testActionTransports(t, func(t *testing.T, transport string) {
			r := newFakeRouter(t)
			s := newTestActionServer(t, transport, r)
			s.sdk.Meta().(contextClient).dropConnections()
			r.restart(time.Minute)
			if transport == "REST" {
				r.rest.Close()
			}

			if err := command(s); err == nil || commandStateOf(err) != commandNotSent {
				t.Errorf("state = %v, want not sent: %v", commandStateOf(err), err)
			}
		})
	})

	for name, reply := range map[string]fakeReply{
		"server error": {status: http.StatusInternalServerError}, "reply cut off": {cut: true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newFakeRouter(t)
			r.handle(path, func(map[string]string) fakeReply { return reply })
			s := newTestActionServer(t, "REST", r)

			if err := command(s); err == nil || commandStateOf(err) != commandUnknown {
				t.Errorf("state = %v, want an unknown result: %v", commandStateOf(err), err)
			}
		})
	}
}

// A user without the policy for a command gets HTTP 500 over REST and a trap over the API. Either way it did not run.
func TestActionsReportMissingPermissions(t *testing.T) {
	for _, reason := range []string{"not enough permissions (9)", "std failure: not allowed (9)"} {
		t.Run(reason, func(t *testing.T) {
			testActionTransports(t, func(t *testing.T, transport string) {
				r := newFakeRouter(t)
				r.certs = []MikrotikItem{{".id": "*1", "name": "web"}}
				r.clients, r.radios = testWifiClients(), testWifiRadios()
				refuse := func(map[string]string) fakeReply {
					return fakeReply{trap: reason, status: http.StatusInternalServerError}
				}
				for _, path := range []string{"/system/reboot", "/certificate/sign", "/system/backup/save", wifiRegistrationTableRemove, wifiRadioProvision} {
					r.handle(path, refuse)
				}
				s := newTestActionServer(t, transport, r)

				for name, values := range map[string]map[string]any{
					"routeros_system_reboot":                            {"timeout": "10s"},
					"routeros_system_certificate_sign":                  {"certificate": "web", "timeout": "10s"},
					"routeros_system_backup_save":                       {"name": "b", "dont_encrypt": true},
					"routeros_interface_wifi_registration_table_remove": {"id": "*1"},
					"routeros_interface_wifi_radio_provision":           {"ids": testStringSet("*1")},
				} {
					got, _ := s.invoke(context.Background(), name, values)
					wantDiagnostic(t, got, "ERROR", "answered with an error", reason)
					if strings.Contains(got, "may have run") {
						t.Errorf("%s: diagnostics = %q, but the command was refused", name, got)
					}
				}
			})
		})
	}
}

// The command got an unclear reply and the router keeps running. The reply is the only hint at the reason.
func TestActionRebootNamesTheReplyWithoutARestart(t *testing.T) {
	r := newFakeRouter(t)
	r.handle("/system/reboot", func(map[string]string) fakeReply { return fakeReply{trap: restSessionClosed} })
	s := newTestActionServer(t, "REST", r)

	got, _ := s.invoke(context.Background(), "routeros_system_reboot", map[string]any{"timeout": "2s"})
	wantDiagnostic(t, got, "ERROR", "not confirmed", restSessionClosed)
}

func TestAPILoginStopsWhenCancelled(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0") // connects, but never answers
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	start := time.Now()
	if _, err := apiDial(listener.Addr().String(), "admin", "", false, nil)(ctx, 3*time.Second); err == nil {
		t.Error("the login succeeded")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("the login went on for %s", elapsed)
	}
}

func TestActionRebootFailsBeforeSending(t *testing.T) {
	testActionTransports(t, func(t *testing.T, transport string) {
		r := newFakeRouter(t)
		s := newTestActionServer(t, transport, r)
		r.restart(time.Minute)

		got, _ := s.invoke(context.Background(), "routeros_system_reboot", map[string]any{"timeout": "2s"})
		wantDiagnostic(t, got, "ERROR", "did not run")
		if len(r.sent()) != 0 {
			t.Errorf("commands = %v, want none", r.sent())
		}
	})
}

func TestActionsStopWhenCancelled(t *testing.T) {
	for name, reply := range map[string]fakeReply{"during the command": {delay: 2 * time.Second}, "during the wait": {}} {
		t.Run(name, func(t *testing.T) {
			testActionTransports(t, func(t *testing.T, transport string) {
				r := newFakeRouter(t)
				ctx, cancel := context.WithCancel(context.Background())
				r.handle("/system/reboot", func(map[string]string) fakeReply {
					time.AfterFunc(100*time.Millisecond, cancel)
					return reply
				})
				s := newTestActionServer(t, transport, r)

				start := time.Now()
				got, _ := s.invoke(ctx, "routeros_system_reboot", nil)
				if elapsed := time.Since(start); elapsed > time.Second {
					t.Errorf("the action went on for %s", elapsed)
				}
				wantDiagnostic(t, got, "ERROR", "cancel", "may have run")
				if len(r.sent()) != 1 {
					t.Errorf("commands = %v, want one", r.sent())
				}
			})
		})
	}
}

// The provider in the tests has a rest_timeout of one second.
func TestActionsOutlastRestTimeout(t *testing.T) {
	testActionTransports(t, func(t *testing.T, transport string) {
		r := newFakeRouter(t)
		save := addFile(r, "file", ".rsc")
		r.handle("/export", func(args map[string]string) fakeReply {
			save(args)
			return fakeReply{delay: 1300 * time.Millisecond}
		})
		s := newTestActionServer(t, transport, r)

		if got, _ := s.invoke(context.Background(), "routeros_export", testActionConfigs["routeros_export"]); got != "" {
			t.Errorf("diagnostics = %q", got)
		}
	})
}

func TestActionPackageUpdateInstall(t *testing.T) {
	const check, install = "/system/package/update/check-for-updates", "/system/package/update/install"
	available := []MikrotikItem{
		{"status": "finding out latest version..."},
		{"status": "New version is available", "installed-version": "7.25.3", "latest-version": "7.26"},
	}

	for _, tc := range []struct {
		name       string
		check      []MikrotikItem
		install    fakeReply
		newVersion string // the version after the restart, which does not happen when empty
		status     string // of the menu once the command ended
		want       string
		commands   []string
	}{
		{"up to date", []MikrotikItem{{"status": "System is already up to date", "latest-version": "7.25.3"}}, fakeReply{}, "", "", "", []string{check}},
		{"server not reached", []MikrotikItem{{"status": "ERROR: IPv4: server is not responding"}}, fakeReply{}, "", "", "server is not responding", []string{check}},
		{"check without a result", available[:1], fakeReply{}, "", "", "finding out latest version", []string{check}},
		{
			"check with an unclear status", []MikrotikItem{{"status": "Downloaded, please reboot router to upgrade it", "latest-version": "7.26"}},
			fakeReply{}, "", "", "please reboot router", []string{check},
		},
		{
			"check that recovers", append([]MikrotikItem{{"status": "ERROR: IPv6: server is not responding"}}, available...),
			fakeReply{closed: true}, "7.26 (stable)", "", "", []string{check, install},
		},
		{"installed", available, fakeReply{closed: true}, "7.26 (stable)", "", "", []string{check, install}},
		{"reply before the restart", available, fakeReply{rows: []MikrotikItem{{"status": "Downloaded, rebooting..."}}}, "7.26 (stable)", "", "", []string{check, install}},
		{"old version after the restart", available, fakeReply{closed: true}, "7.25.3 (stable)", "", "7.25.3", []string{check, install}},
		{"download failed after a lost reply", available, fakeReply{closed: true}, "", "ERROR: no space", "no space", []string{check, install}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testActionTransports(t, func(t *testing.T, transport string) {
				r := newFakeRouter(t)
				r.update = MikrotikItem{"status": "New version is available"}
				r.handle(check, func(map[string]string) fakeReply { return fakeReply{rows: tc.check} })
				r.handle(install, func(map[string]string) fakeReply {
					time.AfterFunc(50*time.Millisecond, func() {
						r.mu.Lock()
						r.update = MikrotikItem{"status": tc.status}
						if tc.newVersion != "" {
							r.version = tc.newVersion
						}
						r.mu.Unlock()
						if tc.newVersion != "" {
							r.restart(100 * time.Millisecond)
						}
					})
					return tc.install
				})
				s := newTestActionServer(t, transport, r)

				got, _ := s.invoke(context.Background(), "routeros_system_package_update_install", map[string]any{"timeout": "5s"})
				if (got == "") != (tc.want == "") {
					t.Fatalf("diagnostics = %q, want %q", got, tc.want)
				}
				wantDiagnostic(t, got, tc.want)
				if !slices.Equal(r.paths(), tc.commands) {
					t.Errorf("commands = %v, want %v", r.paths(), tc.commands)
				}
			})
		})
	}
}

// The router starts to reboot while the command still runs, and interrupts it.
func TestActionPackageUpdateInstallInterruptedByTheRestart(t *testing.T) {
	const menu = "/system/package/update"
	r := newFakeRouter(t)
	r.handle(menu+"/check-for-updates", func(map[string]string) fakeReply {
		return fakeReply{rows: []MikrotikItem{{"status": "New version is available", "latest-version": "7.26"}}}
	})
	r.handle(menu+"/install", func(map[string]string) fakeReply {
		time.AfterFunc(50*time.Millisecond, func() {
			r.mu.Lock()
			r.version = "7.26 (stable)"
			r.mu.Unlock()
			r.restart(100 * time.Millisecond)
		})
		return fakeReply{trap: "interrupted", category: "2"}
	})
	s := newTestActionServer(t, "API", r)

	if got, _ := s.invoke(context.Background(), "routeros_system_package_update_install", map[string]any{"timeout": "5s"}); got != "" {
		t.Errorf("diagnostics = %q", got)
	}
}

// Right after the restart, a request can still be lost.
func TestActionPackageUpdateInstallReadsTheVersionAgain(t *testing.T) {
	previous := lookupTimeout
	lookupTimeout = 200 * time.Millisecond
	t.Cleanup(func() { lookupTimeout = previous })

	const menu = "/system/package/update"
	testActionTransports(t, func(t *testing.T, transport string) {
		r := newFakeRouter(t)
		r.stalled, r.stallOnly = 1, "version"
		r.handle(menu+"/check-for-updates", func(map[string]string) fakeReply {
			return fakeReply{rows: []MikrotikItem{{"status": "New version is available", "latest-version": "7.26"}}}
		})
		r.handle(menu+"/install", func(map[string]string) fakeReply {
			r.mu.Lock()
			r.version = "7.26 (stable)"
			r.mu.Unlock()
			r.restart(0)
			return fakeReply{closed: true}
		})
		s := newTestActionServer(t, transport, r)

		if got, _ := s.invoke(context.Background(), "routeros_system_package_update_install", map[string]any{"timeout": "2500ms"}); got != "" {
			t.Errorf("diagnostics = %q", got)
		}
	})
}

// Terraform runs the triggers of independent resources in parallel. One restart is enough for all of them.
func TestActionRebootOnceForParallelTriggers(t *testing.T) {
	for _, first := range []map[string]any{nil, {"wait": false}} {
		t.Run(fmt.Sprint(first), func(t *testing.T) {
			testActionTransports(t, func(t *testing.T, transport string) {
				r := newFakeRouter(t)
				received := make(chan struct{}, 2)
				r.handle("/system/reboot", func(map[string]string) fakeReply {
					received <- struct{}{}
					time.AfterFunc(300*time.Millisecond, func() { r.restart(200 * time.Millisecond) })
					return fakeReply{delay: 200 * time.Millisecond}
				})
				s := newTestActionServer(t, transport, r)

				result := make(chan string, 1)
				go func() {
					got, _ := s.invoke(context.Background(), "routeros_system_reboot", first)
					result <- got
				}()
				<-received
				if got, _ := s.invoke(context.Background(), "routeros_system_reboot", nil); got != "" {
					t.Errorf("diagnostics of the second = %q", got)
				}
				if r.isDown() {
					t.Error("the second action returned while the router was down")
				}
				if got := <-result; got != "" {
					t.Errorf("diagnostics of the first = %q", got)
				}
				if got := r.paths(); !slices.Equal(got, []string{"/system/reboot"}) {
					t.Errorf("commands = %v, want one reboot", got)
				}
			})
		})
	}
}

// The time runs out during a lookup. The error still has to tell what the lookups before it found.
func TestActionsKeepTheLastAnswerAboutTheFile(t *testing.T) {
	testActionTransports(t, func(t *testing.T, transport string) {
		r := newFakeRouter(t)
		r.files = []MikrotikItem{{".id": "*1", "name": "a.backup", "size": "100", "last-modified": "2026-12-29 10:00:00"}}
		r.handle("/system/backup/save", func(map[string]string) fakeReply {
			// The first lookup after the command gets an answer, the ones from half a second later do not.
			time.AfterFunc(500*time.Millisecond, func() {
				r.mu.Lock()
				defer r.mu.Unlock()
				r.stalled = 10
			})
			return fakeReply{}
		})
		s := newTestActionServer(t, transport, r)

		got, _ := s.invoke(context.Background(), "routeros_system_backup_save",
			map[string]any{"name": "a", "dont_encrypt": true, "timeout": "3s"})
		wantDiagnostic(t, got, "ERROR", "from before the command")
	})
}

// With a full disk, the router can leave an empty file behind.
func TestActionsRefuseAnEmptyFile(t *testing.T) {
	r := newFakeRouter(t)
	r.handle("/system/backup/save", func(args map[string]string) fakeReply {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.files = []MikrotikItem{{".id": "*1", "name": args["name"] + ".backup", "size": "0", "last-modified": "2026-12-29 10:00:00"}}
		return fakeReply{}
	})
	s := newTestActionServer(t, "API", r)

	values := maps.Clone(testActionConfigs["routeros_system_backup_save"])
	values["timeout"] = "500ms"
	got, _ := s.invoke(context.Background(), "routeros_system_backup_save", values)
	wantDiagnostic(t, got, "ERROR", "empty")
}

// The router ends a long download over REST after 60 seconds. The error has to name the way out.
func TestActionPackageUpdateInstallNamesTheRESTLimit(t *testing.T) {
	const menu = "/system/package/update"
	r := newFakeRouter(t)
	r.update = MikrotikItem{"status": "Downloading..."}
	r.handle(menu+"/check-for-updates", func(map[string]string) fakeReply {
		return fakeReply{rows: []MikrotikItem{{"status": packageUpdateAvailable, "latest-version": "7.26"}}}
	})
	r.handle(menu+"/install", func(map[string]string) fakeReply { return fakeReply{trap: restSessionClosed} })
	s := newTestActionServer(t, "REST", r)

	got, _ := s.invoke(context.Background(), "routeros_system_package_update_install", map[string]any{"timeout": "1s"})
	wantDiagnostic(t, got, "ERROR", "may have run", restSessionClosed, "native API")
}

func TestRestarted(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		before, after, elapsed time.Duration
		want                   bool
	}{
		{"the old session still answers", time.Hour, time.Hour + 5*time.Second, 5 * time.Second, false},
		{"the same second", time.Hour, time.Hour, 0, false},
		{"started again", time.Hour, 20 * time.Second, time.Minute, true},
		{"was up for a moment only and still is", 3 * time.Second, 13 * time.Second, 10 * time.Second, false},
		{"was up for a moment only and started again", 3 * time.Second, 25 * time.Second, 40 * time.Second, true},
		{"this computer slept meanwhile", time.Hour, 10 * time.Minute, 30 * time.Second, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := restarted(tc.before, tc.after, tc.elapsed); got != tc.want {
				t.Errorf("restarted() = %v, want %v", got, tc.want)
			}
		})
	}
}

// A session that was lent out when the router restarted must not come back into the pool.
func TestAPIPoolExpire(t *testing.T) {
	f := &fakeDialer{}
	p := newAPIPool(f.dial, time.Second, 2)
	idle, _ := p.acquire()
	lent, _ := p.acquire()
	p.release(idle, true)

	p.expire()
	p.release(lent, true)

	if len(p.idle) != 0 || p.open != 0 {
		t.Fatalf("%d idle and %d open sessions, want none", len(p.idle), p.open)
	}
	fresh, err := p.acquire()
	if err != nil {
		t.Fatal(err)
	}
	p.release(fresh, true)
	if len(p.idle) != 1 || f.count() != 3 {
		t.Errorf("%d idle sessions after %d dials, want a new one back in the pool", len(p.idle), f.count())
	}
}

func TestAPIPoolAcquireStopsWhenCancelled(t *testing.T) {
	p := newAPIPool((&fakeDialer{}).dial, time.Second, 1)
	lent, err := p.acquire()
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := p.acquireContext(ctx); err == nil {
		t.Fatal("got a session from an exhausted pool")
	}

	p.release(lent, true)
	if _, err := p.acquire(); err != nil {
		t.Errorf("the pool is unusable after a cancelled wait: %v", err)
	}
}
