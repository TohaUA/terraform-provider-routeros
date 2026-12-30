package routeros

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-go/tfprotov5"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

type resetTestClient struct {
	Client
	extra *ExtraParams
}

func (c resetTestClient) GetExtraParams() *ExtraParams { return c.extra }

// forEachResetTransport starts with a router that has row, if any, as its only entry or as the settings of the menu.
func forEachResetTransport(t *testing.T, typeName string, extra ExtraParams, row MikrotikItem, test func(t *testing.T, core *unsetCore, extra *ExtraParams)) {
	t.Helper()
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			router := &unsetRouter{}
			if row != nil {
				router.rows = map[string]MikrotikItem{"*1": maps.Clone(row)}
			}
			core := newUnsetCore(t, transport, typeName, router)
			extra := extra
			core.server.provider.SetMeta(resetTestClient{Client: core.server.provider.Meta().(Client), extra: &extra})
			test(t, core, &extra)
		})
	}
}

func testWarnings(diags []*tfprotov5.Diagnostic) string {
	var text []string
	for _, d := range diags {
		if d.Severity == tfprotov5.DiagnosticSeverityWarning {
			text = append(text, d.Summary+": "+d.Detail)
		}
	}
	return strings.Join(text, "\n")
}

func (c *unsetCore) planWarnings(config unsetConfig) string {
	c.t.Helper()
	resp, err := c.server.PlanResourceChange(context.Background(), c.planRequest(config))
	if err != nil {
		c.t.Fatal(err)
	}
	return testWarnings(resp.Diagnostics)
}

// destroy is a `terraform destroy` in a new provider process. It returns the warnings of the plan and of the apply. Like
// Terraform, it goes through the mux server, and keeps the state if the apply fails.
func (c *unsetCore) destroy() (planned, applied string, err error) {
	c.t.Helper()
	c.server.writes.Clear()
	return c.destroyInThisRun()
}

func (c *unsetCore) destroyInThisRun() (planned, applied string, err error) {
	c.t.Helper()
	plan := c.planDestroy()
	applied, err = c.applyDestroy(plan.PlannedPrivate)
	return testWarnings6(plan.Diagnostics), applied, err
}

func (c *unsetCore) mux() tfprotov6.ProviderServer {
	c.t.Helper()
	server, err := newMuxServer(context.Background(), c.server)
	if err != nil {
		c.t.Fatal(err)
	}
	return server
}

func (c *unsetCore) pack6(value cty.Value) *tfprotov6.DynamicValue {
	c.t.Helper()
	return &tfprotov6.DynamicValue{MsgPack: c.pack(value).MsgPack}
}

func (c *unsetCore) planDestroy() *tfprotov6.PlanResourceChangeResponse {
	c.t.Helper()
	null := c.pack6(cty.NullVal(c.block))
	plan, err := c.mux().PlanResourceChange(context.Background(), &tfprotov6.PlanResourceChangeRequest{
		TypeName: c.typeName, PriorState: c.pack6(c.state), PriorPrivate: c.private, Config: null, ProposedNewState: null,
	})
	if err != nil {
		c.t.Fatal(err)
	}
	if testHasErrorDiagnostic(plan.Diagnostics) {
		c.t.Fatalf("the plan of the destroy failed: %+v", plan.Diagnostics)
	}
	return plan
}

func (c *unsetCore) applyDestroy(private []byte) (warnings string, err error) {
	c.t.Helper()
	null := c.pack6(cty.NullVal(c.block))
	resp, err := c.mux().ApplyResourceChange(context.Background(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName: c.typeName, PriorState: c.pack6(c.state), PlannedState: null, PlannedPrivate: private, Config: null,
	})
	if err != nil {
		return "", err
	}
	for _, d := range resp.Diagnostics {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			return testWarnings6(resp.Diagnostics), fmt.Errorf("%s: %s", d.Summary, d.Detail)
		}
	}
	c.state = cty.NullVal(c.block)
	return testWarnings6(resp.Diagnostics), nil
}

func testWarnings6(diags []*tfprotov6.Diagnostic) string {
	var text []string
	for _, d := range diags {
		if d.Severity == tfprotov6.DiagnosticSeverityWarning {
			text = append(text, d.Summary+": "+d.Detail)
		}
	}
	return strings.Join(text, "\n")
}

// another is a second resource of the same type on the same router.
func (c *unsetCore) another() *unsetCore {
	other := *c
	other.state, other.private = cty.NullVal(c.block), nil
	return &other
}

func wantText(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("%q is not in %q", part, text)
		}
	}
}

var (
	resetRemoved = ExtraParams{ResetRemovedAttributes: true}
	resetDestroy = ExtraParams{ResetSettingsOnDestroy: true}
)

func bridgePort(more unsetConfig) unsetConfig {
	config := unsetConfig{"bridge": cty.StringVal("bridge"), "interface": cty.StringVal("ether2")}
	maps.Copy(config, more)
	return config
}

// The example of issue #147. What nobody configured stays as it is.
func TestResetRemovedDefault(t *testing.T) {
	forEachResetTransport(t, "routeros_interface_bridge_port", resetRemoved, nil, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
		core.apply(bridgePort(unsetConfig{"pvid": cty.NumberIntVal(20)}))
		core.router.hand(MikrotikItem{"frame-types": "admit-only-vlan-tagged", "horizon": "7", "trusted": "true"})
		core.read()

		planned, _ := core.plan(bridgePort(nil))
		if got := planned.GetAttr("pvid"); !got.RawEquals(cty.NumberIntVal(1)) {
			t.Errorf("the plan has pvid = %#v, want 1", got)
		}
		core.apply(bridgePort(nil))

		if args, _ := core.router.lastSet(t); args["pvid"] != "1" {
			t.Errorf("the update sent pvid = %q", args["pvid"])
		}
		row := core.router.row()
		if row["pvid"] != "1" || row["frame-types"] != "admit-only-vlan-tagged" || row["horizon"] != "7" || row["trusted"] != "true" {
			t.Errorf("row = %v", row)
		}
		core.read() // a set over the API returns no row, so only a read confirms the reset
		if got := recordedKeys(core.private); len(got) != 0 {
			t.Errorf("recorded %v", got)
		}
		core.wantNoChange(bridgePort(nil))
		core.router.hand(MikrotikItem{"pvid": "30"})
		core.wantNoChange(bridgePort(nil))
	})
}

// RouterOS prints upload/download, but the reference has one value for both.
func TestResetRemovedPair(t *testing.T) {
	for _, value := range []string{"20M/20M", "0/0"} {
		t.Run(value, func(t *testing.T) {
			forEachResetTransport(t, "routeros_queue_simple", resetRemoved, nil, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
				config := func(more unsetConfig) unsetConfig {
					c := unsetConfig{"name": cty.StringVal("q"), "target": cty.SetVal([]cty.Value{cty.StringVal("192.0.2.1/32")})}
					maps.Copy(c, more)
					return c
				}
				core.apply(config(unsetConfig{"max_limit": cty.StringVal(value)}))
				if _, err := core.tryApply(config(nil)); err != nil { // the plan is empty if the value is the default
					t.Fatal(err)
				}
				if core.router.row()["max-limit"] == "0" { // RouterOS takes one value for both, and prints a pair
					core.router.hand(MikrotikItem{"max-limit": "0/0"})
				}
				core.read()
				if got := core.router.row()["max-limit"]; got != "0/0" {
					t.Errorf("max-limit = %q", got)
				}
				if got := recordedKeys(core.private); len(got) != 0 {
					t.Errorf("recorded %v", got)
				}
				core.wantNoChange(config(nil))
			})
		})
	}
}

func TestProviderOnlyAttributesAreNotRecorded(t *testing.T) {
	server := &sdkServer{provider: Provider()}
	for typeName := range server.provider.ResourcesMap {
		_, names := server.recordedNames(typeName)
		for _, name := range names {
			if slices.Contains(providerOnly, name) {
				t.Errorf("%s records %s", typeName, name)
			}
		}
	}
}

func TestResetRemovedUnset(t *testing.T) {
	forEachResetTransport(t, "routeros_tool_netwatch", resetRemoved, nil, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
		config := func(more unsetConfig) unsetConfig {
			c := unsetConfig{"name": cty.StringVal("n"), "host": cty.StringVal("192.0.2.1"), "type": cty.StringVal("icmp")}
			maps.Copy(c, more)
			return c
		}
		core.apply(config(unsetConfig{"packet_count": cty.NumberIntVal(5)}))
		core.router.hand(MikrotikItem{"packet-size": "100"})
		core.apply(config(nil))
		core.wantUnset("packet-count")
		if got := core.router.row()["packet-size"]; got != "100" {
			t.Errorf("packet-size = %q", got)
		}
		core.wantNoChange(config(nil))
	})
}

// Off, the provider only records, so the setting works for what was applied before it was turned on.
func TestResetRemovedIsOptIn(t *testing.T) {
	forEachResetTransport(t, "routeros_interface_bridge_port", ExtraParams{}, nil, func(t *testing.T, core *unsetCore, extra *ExtraParams) {
		core.apply(bridgePort(unsetConfig{"pvid": cty.NumberIntVal(20), "horizon": cty.StringVal("7")}))
		core.wantNoChange(bridgePort(nil))
		if got := core.planWarnings(bridgePort(nil)); got != "" {
			t.Errorf("warnings = %s", got)
		}
		core.apply(bridgePort(unsetConfig{"comment": cty.StringVal("changed")}))
		if got := core.router.row()["pvid"]; got != "20" {
			t.Errorf("pvid = %q", got)
		}

		extra.ResetRemovedAttributes = true
		core.apply(bridgePort(unsetConfig{"comment": cty.StringVal("changed")}))
		if got := core.router.row()["pvid"]; got != "1" {
			t.Errorf("pvid = %q after the setting was turned on", got)
		}
	})
}

// MikroTik names no default for rp-filter, so the provider must not guess one.
func TestResetRemovedNamesWhatItCannotReset(t *testing.T) {
	row := MikrotikItem{"rp-filter": "no", "secure-redirects": "true"}
	forEachResetTransport(t, "routeros_ip_settings", resetRemoved, row, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
		core.apply(unsetConfig{"rp_filter": cty.StringVal("strict")})
		if got := core.planWarnings(unsetConfig{"rp_filter": cty.StringVal("strict")}); got != "" {
			t.Errorf("warnings = %s", got)
		}
		core.wantNoChange(unsetConfig{})
		warnings := core.planWarnings(unsetConfig{})
		wantText(t, warnings, "routeros_ip_settings", "rp_filter")
		if strings.Contains(warnings, "secure_redirects") {
			t.Errorf("the warning names an attribute that was never configured: %s", warnings)
		}
		if got := core.router.row()["rp-filter"]; got != "strict" {
			t.Errorf("rp-filter = %q", got)
		}
	})
}

func TestResetRemovedAfterFailures(t *testing.T) {
	forEachResetTransport(t, "routeros_interface_bridge_port", resetRemoved, nil, func(t *testing.T, core *unsetCore, extra *ExtraParams) {
		fails := func(config unsetConfig) {
			t.Helper()
			if changed, err := core.tryApply(config); !changed || err == nil {
				t.Fatalf("changed = %v, error = %v, want an error of the router", changed, err)
			}
		}
		core.apply(bridgePort(nil))

		// The router refused the value, so the one it has is not from the configuration.
		core.router.hand(MikrotikItem{"pvid": "30"})
		core.router.reject = true
		fails(bridgePort(unsetConfig{"pvid": cty.NumberIntVal(20)}))
		core.router.reject = false
		if planned, _ := core.plan(bridgePort(nil)); planned.GetAttr("pvid").RawEquals(cty.NumberIntVal(1)) {
			t.Error("the plan without a read resets the value")
		}
		core.wantNoChange(bridgePort(nil))

		// Only the reply got lost.
		core.router.lost = true
		fails(bridgePort(unsetConfig{"pvid": cty.NumberIntVal(20)}))
		core.router.lost = false
		core.read()

		// A failed reset is tried again, and one that only lost its reply is done.
		core.router.reject = true
		fails(bridgePort(nil))
		core.router.reject, core.router.lost = false, true
		fails(bridgePort(nil))
		core.router.lost = false
		if got := core.router.row()["pvid"]; got != "1" {
			t.Errorf("pvid = %q", got)
		}
		core.wantNoChange(bridgePort(nil))
		if got := recordedKeys(core.private); len(got) != 0 {
			t.Errorf("recorded %v", got)
		}

		// While the setting is off, a read proves nothing, and the key keeps its mark.
		extra.ResetRemovedAttributes = false
		core.router.lost = true
		fails(bridgePort(unsetConfig{"pvid": cty.NumberIntVal(20)}))
		core.router.lost = false
		core.read()
		if got, want := recordedKeys(core.private), []string{sentMark + "pvid"}; !slices.Equal(got, want) {
			t.Errorf("recorded %v, want %v", got, want)
		}
	})
}

// The defaults of certificate, tls_version and vrf open the service or take its certificate away.
func TestResetRemovedIPService(t *testing.T) {
	row := MikrotikItem{".id": "*1", "name": "www-ssl", "port": "443", "dynamic": "false"}
	config := func(more unsetConfig) unsetConfig {
		c := unsetConfig{"numbers": cty.StringVal("www-ssl"), "port": cty.NumberIntVal(443)}
		maps.Copy(c, more)
		return c
	}
	set := unsetConfig{"certificate": cty.StringVal("cert"), "max_sessions": cty.NumberIntVal(5), "vrf": cty.StringVal("mgmt")}
	forEachResetTransport(t, "routeros_ip_service", resetRemoved, row, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
		core.apply(config(set))

		planned, private := core.plan(unsetConfig{"numbers": cty.StringVal("www"), "port": cty.NumberIntVal(443)})
		if got := privateKeys(private, resetKeysField); len(got) != 0 || !planned.GetAttr("max_sessions").RawEquals(cty.NumberIntVal(5)) {
			t.Errorf("the plan resets %v on a service that never had it", got)
		}

		wantText(t, core.planWarnings(config(nil)), "certificate, vrf")
		core.apply(config(nil))
		if row := core.router.row(); row["certificate"] != "cert" || row["vrf"] != "mgmt" || row["max-sessions"] != "20" {
			t.Errorf("row = %v", row)
		}
	})
}

func TestDestroySettings(t *testing.T) {
	row := MikrotikItem{"enabled": "false", "mode": "unicast", "vrf": "main"}
	config := unsetConfig{"enabled": cty.True, "mode": cty.StringVal("broadcast"), "servers": cty.SetVal([]cty.Value{cty.StringVal("192.0.2.1")})}

	t.Run("off", func(t *testing.T) {
		forEachResetTransport(t, "routeros_system_ntp_client", ExtraParams{}, row, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
			core.apply(config)
			sets := core.router.setCount()
			planned, applied, err := core.destroy()
			if err != nil || core.router.setCount() != sets {
				t.Errorf("error %v, %d set commands, want %d", err, core.router.setCount(), sets)
			}
			wantText(t, planned, "keeps the settings of /system/ntp/client", "reset_settings_on_destroy")
			if applied != "" {
				t.Errorf("the apply repeats the warning of the plan: %s", applied)
			}
		})
	})
	t.Run("on", func(t *testing.T) {
		forEachResetTransport(t, "routeros_system_ntp_client", resetDestroy, row, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
			core.apply(config)
			core.router.hand(MikrotikItem{"vrf": "by-hand"})
			core.read()

			core.router.reject = true
			if _, _, err := core.destroy(); err == nil || core.state.IsNull() {
				t.Fatalf("error = %v, want the one of the router", err)
			}
			core.router.reject = false

			planned, applied, err := core.destroy()
			if err != nil {
				t.Fatal(err)
			}
			wantText(t, planned, "resets settings of /system/ntp/client", "had set: enabled, mode.", "keeps the values of these attributes: servers.")
			if applied != "" {
				t.Errorf("the apply repeats the warning of the plan: %s", applied)
			}
			if row := core.router.row(); row["enabled"] != "false" || row["mode"] != "unicast" || row["servers"] != "192.0.2.1" || row["vrf"] != "by-hand" {
				t.Errorf("row = %v", row)
			}
		})
	})
	t.Run("no record", func(t *testing.T) {
		forEachResetTransport(t, "routeros_system_ntp_client", resetDestroy, row, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
			core.apply(config)
			core.private = nil
			sets := core.router.setCount()
			planned, _, err := core.destroy()
			if err != nil || core.router.setCount() != sets {
				t.Errorf("error %v, %d set commands, want %d", err, core.router.setCount(), sets)
			}
			wantText(t, planned, "keeps the settings", "nothing to reset")
		})
	})
	t.Run("suppressed", func(t *testing.T) {
		extra := resetDestroy
		extra.SuppressSysODelWarn = true
		forEachResetTransport(t, "routeros_system_ntp_client", extra, row, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
			core.apply(config)
			planned, applied, err := core.destroy()
			if err != nil || planned+applied != "" || core.router.row()["mode"] != "unicast" {
				t.Errorf("error %v, warnings %q, row %v", err, planned+applied, core.router.row())
			}
		})
	})
}

func TestDestroyBuiltInEntries(t *testing.T) {
	t.Run("ip service", func(t *testing.T) {
		row := MikrotikItem{".id": "*1", "name": "telnet", "port": "23", "dynamic": "false", "disabled": "true"}
		forEachResetTransport(t, "routeros_ip_service", resetDestroy, row, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
			core.apply(unsetConfig{"numbers": cty.StringVal("telnet"), "port": cty.NumberIntVal(2323), "disabled": cty.False,
				"address": cty.StringVal("192.0.2.0/24")})
			planned, _, err := core.destroy()
			if err != nil {
				t.Fatal(err)
			}
			wantText(t, planned, "had set: address.", "attributes: disabled, port.")
			if row := core.router.row(); row["available-from"] != "" || row["port"] != "2323" {
				t.Errorf("row = %v", row)
			}
		})
	})
	for _, name := range []string{"memory", "custom"} {
		t.Run("logging action "+name, func(t *testing.T) {
			row := MikrotikItem{".id": "*1", "name": name, "target": "memory", "memory-lines": "1000"}
			if name == "custom" {
				row = nil
			}
			forEachResetTransport(t, "routeros_system_logging_action", resetDestroy, row, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
				core.apply(unsetConfig{"name": cty.StringVal(name), "target": cty.StringVal("memory"), "memory_lines": cty.NumberIntVal(50)})
				planned, _, err := core.destroy()
				if err != nil {
					t.Fatal(err)
				}
				if name == "custom" {
					if planned != "" || core.router.row() != nil {
						t.Errorf("warnings %q, row %v, want a plain removal", planned, core.router.row())
					}
					return
				}
				wantText(t, planned, "memory_lines")
				if got := core.router.row()["memory-lines"]; got != "1000" {
					t.Errorf("memory-lines = %q", got)
				}
			})
		})
	}
}

// The state has only the version of a write-only secret. The destroy says that the secret stays.
func TestDestroyNamesWriteOnlySecret(t *testing.T) {
	forEachResetTransport(t, "routeros_tool_email", resetDestroy, MikrotikItem{"port": "25"}, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
		core.apply(unsetConfig{"port": cty.StringVal("587"), "password": cty.StringVal("value-of-password"), "password_wo_version": cty.NumberIntVal(1)})
		if strings.Contains(string(core.private), "password") {
			t.Errorf("private data = %s", core.private)
		}
		planned, _, err := core.destroy()
		if err != nil {
			t.Fatal(err)
		}
		wantText(t, planned, "had set: port.", "attributes: password.")
		if strings.Contains(planned, "value-of-password") {
			t.Error("the warning has the secret")
		}
	})
}

// A new menu has to be looked up in the reference: python3 tools/schema_changes/fetch_reset_reference.py --menu <path>.
// Every documented reset also has to fit the type of its attribute.
func TestResetReferenceFitsTheSchema(t *testing.T) {
	// An integer cannot hold "unlimited", so a removal only gets the warning.
	noFit := []string{"routeros_ip_dhcp_server.client_mac_limit"}

	server := &sdkServer{provider: Provider()}
	resets := 0
	for typeName := range server.provider.ResourcesMap {
		r, names := server.recordedNames(typeName)
		if r == nil {
			continue
		}
		menu := resourceMenu(r)
		if _, ok := resetReference()[menu]; !ok {
			t.Errorf("%s: %s is not in reset_reference.json", typeName, menu)
		}
		types := r.CoreConfigSchema().ImpliedType()
		wires := map[string]string{}
		for _, name := range names {
			// The removal of an old name must not reset what the new name has set.
			if other, ok := wires[wireName(r.Schema, name)]; ok {
				t.Errorf("%s: %s and %s are the same RouterOS property", typeName, name, other)
			}
			wires[wireName(r.Schema, name)] = name

			reset, ok := resetOf(r, name, cty.UnknownVal(types.AttributeType(name)))
			if !ok {
				if word, documented := resetReference()[menu].Defaults[wireName(r.Schema, name)]; documented && r.Schema[name].Type != schema.TypeMap && !slices.Contains(noFit, typeName+"."+name) {
					t.Errorf("%s.%s: the default %q does not fit the type", typeName, name, word)
				}
				continue
			}
			resets++
			if !reset.planned.Type().Equals(types.AttributeType(name)) {
				t.Errorf("%s.%s: the reset has the type %#v", typeName, name, reset.planned.Type())
			}
		}
	}
	if resets == 0 {
		t.Error("no attribute has a reset")
	}
	t.Logf("%d attributes have a documented reset", resets)
}

func TestResetIgnoresCommands(t *testing.T) {
	server := &sdkServer{provider: Provider()}
	for _, typeName := range []string{"routeros_app_restart", "routeros_tool_fetch", "routeros_move_items", "routeros_wireguard_keys"} {
		if r, _ := server.recordedNames(typeName); r != nil {
			t.Errorf("%s is recorded", typeName)
		}
	}
}

func TestResetSettingsReachTheClient(t *testing.T) {
	url, _ := testRESTRouter(t)
	for _, on := range []bool{false, true} {
		values := map[string]interface{}{"hosturl": url}
		if on {
			values["reset_removed_attributes"], values["reset_settings_on_destroy"] = true, true
		}
		client, diags := NewClient(context.Background(), newClientTestResourceData(t, values))
		if diags.HasError() {
			t.Fatal(diags)
		}
		extra := client.(Client).GetExtraParams()
		if extra.ResetRemovedAttributes != on || extra.ResetSettingsOnDestroy != on {
			t.Errorf("set %v, the client has %+v", on, extra)
		}
	}
}

// The SDK plans the default of the schema for a missing attribute. A reset to another value would flip or never settle.
func TestResetPrefersTheSchemaDefault(t *testing.T) {
	server := &sdkServer{provider: Provider()}
	both := 0
	for typeName := range server.provider.ResourcesMap {
		r, names := server.recordedNames(typeName)
		for _, name := range names {
			var want cty.Value
			switch value := r.Schema[name].Default.(type) {
			case nil:
				continue
			case string:
				want = cty.StringVal(value)
			case bool:
				want = cty.BoolVal(value)
			case int:
				want = cty.NumberIntVal(int64(value))
			case float64:
				want = cty.NumberFloatVal(value)
			default:
				t.Errorf("%s.%s: unexpected default %#v", typeName, name, value)
				continue
			}
			reference, wire := resetReference()[resourceMenu(r)], wireName(r.Schema, name)
			if _, ok := reference.Defaults[wire]; ok || slices.Contains(reference.Unset, wire) {
				both++
			}
			current := cty.UnknownVal(r.CoreConfigSchema().ImpliedType().AttributeType(name))
			if reset, ok := resetOf(r, name, current); !ok || !reset.planned.RawEquals(want) {
				t.Errorf("%s.%s: the reset is %#v, want the default of the schema %#v", typeName, name, reset.planned, want)
			}
		}
	}
	if both == 0 {
		t.Error("no attribute has a default in the schema and in the reference")
	}
}

// MikroTik marks the distance of a route as unset, the schema has 1.
func TestResetRemovedSettlesWithASchemaDefault(t *testing.T) {
	forEachResetTransport(t, "routeros_ip_route", resetRemoved, nil, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
		route := unsetConfig{"dst_address": cty.StringVal("192.0.2.0/24"), "gateway": cty.StringVal("198.51.100.1")}
		for _, distance := range []int64{1, 5} {
			with := maps.Clone(route)
			with["distance"] = cty.NumberIntVal(distance)
			if _, err := core.tryApply(with); err != nil {
				t.Fatal(err)
			}
			if _, err := core.tryApply(route); err != nil {
				t.Fatal(err)
			}
			if got := core.router.row()["distance"]; got != "1" {
				t.Errorf("distance = %q after the removal of %d", got, distance)
			}
			core.wantNoChange(route)
		}
	})
}

func TestNeverResetFitsTheReference(t *testing.T) {
	schemaDefaults := map[string][]string{}
	for _, r := range Provider().ResourcesMap {
		for name, attribute := range r.Schema {
			if attribute.Default != nil && !reMetadataFields.MatchString(name) && r.Schema[MetaResourcePath] != nil {
				schemaDefaults[resourceMenu(r)] = append(schemaDefaults[resourceMenu(r)], wireName(r.Schema, name))
			}
		}
	}
	for menu, patterns := range neverReset {
		wires := slices.Concat(resetReference()[menu].Unset, slices.Collect(maps.Keys(resetReference()[menu].Defaults)), schemaDefaults[menu])
		for _, pattern := range patterns {
			if !slices.ContainsFunc(wires, func(wire string) bool { return matchesReset(pattern, wire) }) {
				t.Errorf("%s: %s names no documented reset", menu, pattern)
			}
		}
	}
}

func TestNeverResetKeepsTheValue(t *testing.T) {
	both := ExtraParams{ResetRemovedAttributes: true, ResetSettingsOnDestroy: true}
	t.Run("back to home", func(t *testing.T) {
		row := MikrotikItem{"back-to-home-vpn": "revoked-and-disabled", "ddns-enabled": "auto"}
		forEachResetTransport(t, "routeros_ip_cloud", both, row, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
			ddns := unsetConfig{"ddns_enabled": cty.StringVal("auto")}
			core.apply(unsetConfig{"ddns_enabled": cty.StringVal("auto"), "back_to_home_vpn": cty.StringVal("enabled")})
			wantText(t, core.planWarnings(ddns), "back_to_home_vpn")
			core.wantNoChange(ddns)
			planned, _, err := core.destroy()
			if err != nil {
				t.Fatal(err)
			}
			wantText(t, planned, "nothing to reset", "attributes: back_to_home_vpn.")
			if got := core.router.row()["back-to-home-vpn"]; got != "enabled" {
				t.Errorf("back-to-home-vpn = %q", got)
			}
		})
	})
	t.Run("RADIUS login", func(t *testing.T) {
		row := MikrotikItem{"use-radius": "false", "accounting": "true", "default-group": "read", "interim-update": "0s"}
		forEachResetTransport(t, "routeros_system_user_aaa", both, row, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
			core.apply(unsetConfig{"use_radius": cty.True, "accounting": cty.False, "default_group": cty.StringVal("read"), "interim_update": cty.StringVal("0s")})
			planned, _, err := core.destroy()
			if err != nil {
				t.Fatal(err)
			}
			wantText(t, planned, "had set: accounting.", "attributes: use_radius.")
			if row := core.router.row(); row["use-radius"] != "true" || row["accounting"] != "true" {
				t.Errorf("row = %v", row)
			}
		})
	})
}

// While a map is not known, any key can still be in it.
func TestResetRemovedWaitsForUnknownValues(t *testing.T) {
	forEachResetTransport(t, "routeros_capsman_configuration", resetRemoved, nil, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
		config := func(channel, security cty.Value) unsetConfig {
			return unsetConfig{"name": cty.StringVal("c"), "channel": channel, "security": security}
		}
		channel, security := stringMap(map[string]string{"frequency": "2412"}), stringMap(map[string]string{"passphrase": "example-only"})
		core.apply(config(channel, security))

		unknown := cty.UnknownVal(cty.Map(cty.String))
		_, private := core.plan(config(unknown, unknown))
		if got := privateKeys(private, resetKeysField); len(got) != 0 {
			t.Errorf("the plan resets %v, which can still be configured", got)
		}
		if got := core.planWarnings(config(unknown, unknown)); got != "" {
			t.Errorf("warnings = %s", got)
		}
	})
}

func TestApplyDropsAResetOfAConfiguredKey(t *testing.T) {
	forEachResetTransport(t, "routeros_interface_bridge_port", resetRemoved, nil, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
		core.apply(bridgePort(unsetConfig{"pvid": cty.NumberIntVal(20)}))
		config := bridgePort(unsetConfig{"pvid": cty.NumberIntVal(20), "comment": cty.StringVal("changed")})
		planned, private := core.plan(config)
		private, err := setPrivateKeys(private, resetKeysField, []string{"pvid"})
		if err != nil {
			t.Fatal(err)
		}
		resp, err := core.server.ApplyResourceChange(context.Background(), &tfprotov5.ApplyResourceChangeRequest{
			TypeName: core.typeName, PriorState: core.pack(core.state), PlannedState: core.pack(planned), PlannedPrivate: private,
			Config: core.pack(core.object(config)),
		})
		if err != nil || unsetErrors(resp.Diagnostics) != nil {
			t.Fatal(err, resp)
		}
		if row := core.router.row(); row["pvid"] != "20" || row["comment"] != "changed" {
			t.Errorf("row = %v", row)
		}
		if got := recordedKeys(resp.Private); !slices.Contains(got, "pvid") {
			t.Errorf("recorded %v, want pvid too", got)
		}
	})
}

func TestResetRemovedBlock(t *testing.T) {
	server := &sdkServer{provider: Provider()}
	r, names := server.recordedNames("routeros_routing_bgp_connection")
	blockType := r.CoreConfigSchema().ImpliedType()
	object := func(outputs cty.Value) cty.Value {
		attrs := map[string]cty.Value{}
		for name, attrType := range blockType.AttributeTypes() {
			attrs[name] = cty.NullVal(attrType)
		}
		attrs["output"] = outputs
		return cty.ObjectVal(attrs)
	}
	outputType := blockType.AttributeType("output")
	element := map[string]cty.Value{}
	for name, attrType := range outputType.ElementType().AttributeTypes() {
		element[name] = cty.NullVal(attrType)
	}
	prior := object(cty.ListVal([]cty.Value{cty.ObjectVal(element)}))

	for _, tc := range []struct {
		name   string
		config cty.Value
		kept   []string
	}{
		{"unknown", cty.UnknownVal(outputType), nil},
		{"removed", cty.ListValEmpty(outputType.ElementType()), []string{"output"}},
	} {
		_, resets, kept := planResets(r, names, []string{"output"}, prior, prior, object(tc.config))
		if len(resets) != 0 || !slices.Equal(kept, tc.kept) {
			t.Errorf("%s: resets = %v, kept = %v, want %v", tc.name, resets, kept, tc.kept)
		}
	}
}

func TestPlanDestroyIsAnnounced(t *testing.T) {
	testClearProviderEnv(t)
	server := &sdkServer{ProviderServer: NewProvider().GRPCProvider()}
	metadata, err := server.GetMetadata(context.Background(), &tfprotov5.GetMetadataRequest{})
	if err != nil {
		t.Fatal(err)
	}
	schemas, err := server.GetProviderSchema(context.Background(), &tfprotov5.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []*tfprotov5.ServerCapabilities{metadata.ServerCapabilities, schemas.ServerCapabilities} {
		if !c.PlanDestroy || !c.GetProviderSchemaOptional || !c.GenerateResourceConfig {
			t.Errorf("capabilities = %+v", c)
		}
	}
}

// A destroy that only changes the state works without a router, so its plan must too. An object of another menu has no
// warning.
func TestPlanDestroyWithoutHostURL(t *testing.T) {
	for typeName, want := range map[string]string{"routeros_system_ntp_client": "keeps the settings", "routeros_interface_bridge": ""} {
		core := newUnsetCore(t, "REST", typeName, &unsetRouter{})
		core.server.provider.SetMeta(&unconfiguredClient{extra: &ExtraParams{}})
		core.state = core.object(unsetConfig{"id": cty.StringVal("*1")})
		got := testWarnings6(core.planDestroy().Diagnostics)
		if want == "" && got != "" || !strings.Contains(got, want) {
			t.Errorf("%s: warnings = %q, want %q", typeName, got, want)
		}
	}
}

// While reset_settings_on_destroy is unknown, the plan must not promise that the router keeps the settings.
func TestPlanDestroyWithUnknownReset(t *testing.T) {
	core := newUnsetCore(t, "REST", "routeros_system_ntp_client", &unsetRouter{})
	core.server.provider.SetMeta(&unconfiguredClient{extra: &ExtraParams{}, unknown: []string{"reset_settings_on_destroy"}})
	core.state = core.object(unsetConfig{"id": cty.StringVal("system.ntp.client")})

	plan := core.planDestroy()
	got := testWarnings6(plan.Diagnostics)
	wantText(t, got, "not known yet if the destroy resets the settings of /system/ntp/client", "`reset_settings_on_destroy` is not known yet")
	if strings.Contains(got, "keeps the settings") {
		t.Errorf("warnings = %q, want no promise to keep the settings", got)
	}
	if keys := privateKeys(plan.PlannedPrivate, destroyWarnedField); len(keys) != 0 {
		t.Errorf("the plan is marked as warned: %v", keys)
	}
}

// Terraform does not always plan a destroy that belongs to a replacement.
func TestDestroyWarnsWithoutAPlan(t *testing.T) {
	for _, extra := range []ExtraParams{{}, resetDestroy} {
		forEachResetTransport(t, "routeros_system_ntp_client", extra, MikrotikItem{}, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
			core.apply(unsetConfig{"servers": cty.SetVal([]cty.Value{cty.StringVal("192.0.2.1")})})
			warnings, err := core.applyDestroy(core.private)
			if err != nil || warnings == "" {
				t.Errorf("error %v, warnings %q", err, warnings)
			}
		})
	}
}

// Terraform plans a replacement twice, the second time without the prior state, and the destroy gets that private data.
func TestDestroyInAReplacementKnowsTheRecord(t *testing.T) {
	row := MikrotikItem{"mode": "unicast", "enabled": "false"}
	forEachResetTransport(t, "routeros_system_ntp_client", resetDestroy, row, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
		config := unsetConfig{"enabled": cty.True}
		core.apply(unsetConfig{"enabled": cty.True, "mode": cty.StringVal("broadcast")})
		core.server.writes.Clear()

		second := core.another().planRequest(config)
		second.PriorPrivate = core.private
		plan, err := core.server.PlanResourceChange(context.Background(), second)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := core.applyDestroy(plan.PlannedPrivate); err != nil {
			t.Fatal(err)
		}
		if got := core.router.row()["mode"]; got != "unicast" {
			t.Errorf("mode = %q after the destroy", got)
		}
	})
}

// The ID of these resources is made up from the menu, but some have the ID type Name. A lookup by that name finds nothing.
func TestDestroyResetsEverySettingsMenu(t *testing.T) {
	router := &unsetRouter{rows: map[string]MikrotikItem{"*1": {}}}
	client := newUnsetCore(t, "API", "routeros_system_ntp_client", router).server.provider.Meta().(Client)
	tested := 0
	for typeName, r := range Provider().ResourcesMap {
		if r.Schema[MetaResourcePath] == nil {
			continue
		}
		menu := resourceMenu(r)
		if _, ok := settingsMenus.Load(menu); !ok || settingsEntries[menu] != nil {
			continue
		}
		d := r.Data(nil)
		d.SetId(settingsID(menu))
		router.sets = nil
		if err := resetSettings(r.Schema, d, MikrotikItem{"probe": "default"}, client); err != nil {
			t.Errorf("%s: %v", typeName, err)
		}
		if len(router.sets) != 1 || router.sets[0]["probe"] != "default" {
			t.Errorf("%s sent %v", typeName, router.sets)
		}
		tested++
	}
	if tested < 20 {
		t.Errorf("only %d resources tested", tested)
	}
}

func TestDestroyKeepsTheCertificateOfACAP(t *testing.T) {
	row := MikrotikItem{"enabled": "false", "certificate": "none"}
	forEachResetTransport(t, "routeros_interface_wireless_cap", resetDestroy, row, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
		core.apply(unsetConfig{"enabled": cty.True, "certificate": cty.StringVal("CAP-1")})
		planned, _, err := core.destroy()
		if err != nil {
			t.Fatal(err)
		}
		wantText(t, planned, "nothing to reset", "certificate, enabled.")
		if got := core.router.row()["certificate"]; got != "CAP-1" {
			t.Errorf("certificate = %q", got)
		}
	})
}

// create_before_destroy, or a renamed resource without a moved block.
func TestDestroyAfterAnotherWrite(t *testing.T) {
	ntp := func(mode string) unsetConfig { return unsetConfig{"mode": cty.StringVal(mode)} }
	row := MikrotikItem{"mode": "unicast"}

	t.Run("create first", func(t *testing.T) {
		forEachResetTransport(t, "routeros_system_ntp_client", resetDestroy, row, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
			core.apply(ntp("broadcast"))
			core.server.writes.Clear() // that was an earlier run
			core.another().apply(ntp("multicast"))
			_, applied, err := core.destroyInThisRun()
			if err != nil {
				t.Fatal(err)
			}
			wantText(t, applied, "did not reset", "moved block")
			if got := core.router.row()["mode"]; got != "multicast" {
				t.Errorf("mode = %q", got)
			}
		})
	})
	t.Run("destroy first", func(t *testing.T) {
		forEachResetTransport(t, "routeros_system_ntp_client", resetDestroy, row, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
			core.apply(ntp("broadcast"))
			core.server.writes.Clear()
			if _, _, err := core.destroyInThisRun(); err != nil {
				t.Fatal(err)
			}
			if got := core.router.row()["mode"]; got != "unicast" {
				t.Errorf("mode = %q after the destroy", got)
			}
			core.another().apply(ntp("multicast"))
			if got := core.router.row()["mode"]; got != "multicast" {
				t.Errorf("mode = %q", got)
			}
		})
	})
	t.Run("at the same time", func(t *testing.T) {
		forEachResetTransport(t, "routeros_system_ntp_client", resetDestroy, row, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
			core.apply(ntp("broadcast"))
			core.server.writes.Clear()
			private := core.planDestroy().PlannedPrivate

			core.router.entered, core.router.release = make(chan struct{}, 4), make(chan struct{})
			created, destroyed := make(chan error, 1), make(chan error, 1)
			other := core.another()
			go func() { _, err := other.tryApply(ntp("multicast")); created <- err }()
			<-core.router.entered
			go func() { _, err := core.applyDestroy(private); destroyed <- err }()
			select {
			case <-core.router.entered:
				t.Error("the reset did not wait for the create")
			case <-time.After(200 * time.Millisecond):
			}
			close(core.router.release)
			for _, result := range []chan error{created, destroyed} {
				if err := <-result; err != nil {
					t.Error(err)
				}
			}
			if got := core.router.row()["mode"]; got != "multicast" {
				t.Errorf("mode = %q", got)
			}
		})
	})
	t.Run("failed create", func(t *testing.T) {
		forEachResetTransport(t, "routeros_system_ntp_client", resetDestroy, row, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
			core.apply(ntp("broadcast"))
			core.server.writes.Clear()
			core.router.lost = true
			if _, err := core.another().tryApply(ntp("multicast")); err == nil {
				t.Fatal("the create did not fail")
			}
			core.router.lost = false
			if _, _, err := core.destroyInThisRun(); err != nil {
				t.Fatal(err)
			}
			if got := core.router.row()["mode"]; got != "multicast" {
				t.Errorf("mode = %q", got)
			}
		})
	})
	t.Run("another entry", func(t *testing.T) {
		row := MikrotikItem{".id": "*1", "name": "telnet", "port": "23", "dynamic": "false"}
		forEachResetTransport(t, "routeros_ip_service", resetDestroy, row, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
			core.router.rows["*2"] = MikrotikItem{".id": "*2", "name": "ftp", "port": "21", "dynamic": "false"}
			service := func(name string, port int64) unsetConfig {
				return unsetConfig{"numbers": cty.StringVal(name), "port": cty.NumberIntVal(port), "max_sessions": cty.NumberIntVal(7)}
			}
			core.apply(service("telnet", 23))
			core.server.writes.Clear()
			core.another().apply(service("ftp", 21))
			core.router.hand(MikrotikItem{"max-sessions": "7"}) // the fake router does not know numbers
			if _, _, err := core.destroyInThisRun(); err != nil {
				t.Fatal(err)
			}
			if got := core.router.row()["max-sessions"]; got != "20" {
				t.Errorf("max-sessions = %q", got)
			}
		})
	})
}
