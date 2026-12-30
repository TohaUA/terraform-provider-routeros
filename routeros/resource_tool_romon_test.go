package routeros

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/go-routeros/routeros/v3/proto"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const (
	romonNoID       = "00:00:00:00:00:00"
	romonPortMAC    = "DC:2C:6E:E7:10:6B"
	romonPresetTrap = "failure: only cost, forbid and secrets can be changed for preset"
)

// romonRouter has the two RoMON menus and answers the native API and REST. It refuses the changes of the built-in port
// entry that the manual says RouterOS refuses, and it reports secrets in clear text.
type romonRouter struct {
	mu       sync.Mutex
	settings MikrotikItem
	ports    []MikrotikItem
	lastID   int
	writes   []string // such as "set /tool/romon enabled=yes id=...", with sorted arguments
	refuse   bool     // the next write
}

func newRomonRouter() *romonRouter {
	return &romonRouter{
		settings: MikrotikItem{"enabled": "false", "id": romonNoID, "secrets": ""},
		ports: []MikrotikItem{{
			".id": "*0", "interface": "all", "forbid": "false", "cost": "100", "secrets": "", "default": "true",
			"disabled": "false", "dynamic": "false",
		}},
	}
}

// takeWrites returns the writes since the last call.
func (r *romonRouter) takeWrites() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	writes := r.writes
	r.writes = nil
	return writes
}

func (r *romonRouter) port(name string) MikrotikItem {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, port := range r.ports {
		if port["interface"] == name {
			return maps.Clone(port)
		}
	}
	return nil
}

// change sets a value outside of Terraform.
func (r *romonRouter) change(item MikrotikItem, name, value string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	item[name] = value
}

func (r *romonRouter) refuseNextWrite() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refuse = true
}

func (r *romonRouter) execute(command, menu string, args, query MikrotikItem) ([]MikrotikItem, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if command == "print" {
		var rows []MikrotikItem
		switch menu {
		case "/system/resource":
			return []MikrotikItem{{"version": "7.25.3 (stable)"}}, nil
		case "/tool/romon":
			row := maps.Clone(r.settings)
			if row["enabled"] == "true" {
				row["current-id"] = row["id"]
				if row["id"] == romonNoID {
					row["current-id"] = romonPortMAC
				}
			}
			return []MikrotikItem{row}, nil
		case "/tool/romon/port":
			for _, port := range r.ports {
				matches := true
				for name, value := range query {
					matches = matches && port[name] == value
				}
				if matches {
					rows = append(rows, maps.Clone(port))
				}
			}
			return rows, nil
		}
		return nil, errors.New("no such command prefix")
	}

	if r.refuse {
		r.refuse = false
		return nil, errors.New("failure: refused by the test")
	}

	words := []string{command, menu}
	for _, name := range slices.Sorted(maps.Keys(args)) {
		words = append(words, name+"="+args[name])
	}
	r.writes = append(r.writes, strings.Join(words, " "))

	for name, value := range args {
		if value == "yes" || value == "no" {
			args[name] = fmt.Sprint(value == "yes")
		}
	}
	if menu == "/tool/romon" && command == "set" {
		maps.Copy(r.settings, args)
		return nil, nil
	}
	if menu != "/tool/romon/port" {
		return nil, errors.New("no such command prefix")
	}
	if command == "add" {
		if args["interface"] == "all" {
			return nil, errors.New("the built-in entry cannot be added")
		}
		r.lastID++
		port := MikrotikItem{".id": fmt.Sprintf("*%d", r.lastID), "forbid": "false", "cost": "100", "secrets": "",
			"default": "false", "disabled": "false", "dynamic": "false"}
		maps.Copy(port, args)
		r.ports = append(r.ports, port)
		return []MikrotikItem{maps.Clone(port)}, nil
	}
	i := slices.IndexFunc(r.ports, func(port MikrotikItem) bool { return port[".id"] == args[".id"] })
	if i < 0 {
		return nil, errors.New("no such item")
	}
	preset := r.ports[i]["default"] == "true"
	if command == "remove" {
		if preset {
			return nil, errors.New("the built-in entry cannot be removed")
		}
		r.ports = slices.Delete(r.ports, i, i+1)
		return nil, nil
	}
	for name := range args {
		if preset && !slices.Contains([]string{".id", "cost", "forbid", "secrets"}, name) {
			return nil, errors.New(romonPresetTrap)
		}
	}
	maps.Copy(r.ports[i], args)
	return []MikrotikItem{maps.Clone(r.ports[i])}, nil
}

func (r *romonRouter) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	menu := strings.TrimPrefix(req.URL.Path, "/rest")
	command := map[string]string{"GET": "print", "PUT": "add", "PATCH": "set", "DELETE": "remove"}[req.Method]
	args, query := MikrotikItem{}, MikrotikItem{}
	for name, values := range req.URL.Query() {
		query[name] = values[0]
	}
	if body, _ := io.ReadAll(req.Body); len(body) != 0 {
		if err := json.Unmarshal(body, &args); err != nil {
			http.Error(w, `{"error":400,"message":"Bad Request","detail":"no JSON object"}`, http.StatusBadRequest)
			return
		}
	}
	switch req.Method {
	case http.MethodPost:
		menu, command = path.Split(menu)
		menu = strings.TrimSuffix(menu, "/")
	case http.MethodPatch, http.MethodDelete:
		args[".id"] = path.Base(menu)
		menu = path.Dir(menu)
	}

	w.Header().Set("Content-Type", "application/json")
	rows, err := r.execute(command, menu, args, query)
	switch {
	case err != nil:
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": 400, "message": "Bad Request", "detail": err.Error()})
	case command == "remove":
		w.WriteHeader(http.StatusNoContent)
	case command == "add", command == "set" && len(rows) == 1, menu == "/tool/romon" && command == "print":
		_ = json.NewEncoder(w).Encode(rows[0])
	case rows == nil:
		_, _ = fmt.Fprint(w, "[]")
	default:
		_ = json.NewEncoder(w).Encode(rows)
	}
}

func (r *romonRouter) serveAPI(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	reader, w := bufio.NewReader(conn), proto.NewWriter(conn)
	send := func(word string, row MikrotikItem) {
		w.BeginSentence()
		w.WriteWord(word)
		for name, value := range row {
			w.WriteWord("=" + name + "=" + value)
		}
		_ = w.EndSentence()
	}

	for {
		words, err := readAPICommandWords(reader)
		if err != nil {
			return
		}
		if words[0] == "/login" {
			send("!done", nil)
			continue
		}
		args, query := MikrotikItem{}, MikrotikItem{}
		for _, word := range words[1:] {
			target := args
			if rest, ok := strings.CutPrefix(word, "?"); ok {
				target, word = query, "="+strings.TrimPrefix(rest, "=")
			}
			name, value, _ := strings.Cut(word[1:], "=")
			target[name] = value
		}
		menu, command := path.Split(words[0])
		rows, err := r.execute(command, strings.TrimSuffix(menu, "/"), args, query)
		var done MikrotikItem
		switch {
		case err != nil:
			send("!trap", MikrotikItem{"message": err.Error()})
		case command == "add":
			done = MikrotikItem{"ret": rows[0][".id"]}
		case command == "print":
			for _, row := range rows {
				send("!re", row)
			}
		}
		send("!done", done)
	}
}

// romonResource drives one resource through the provider server the way Terraform does.
type romonResource struct {
	t        *testing.T
	server   tfprotov6.ProviderServer
	typeName string
	schema   *tfprotov6.Schema
	state    tftypes.Value
	private  []byte
	secrets  []string // must not show up in a plan or in the state
}

func newRomonServer(t *testing.T, transport string) (*romonRouter, func(t *testing.T, typeName string) *romonResource) {
	t.Helper()
	testClearProviderEnv(t)
	isolateClientGlobals(t)

	router := newRomonRouter()
	var hostURL string
	if transport == "REST" {
		srv := httptest.NewServer(router)
		t.Cleanup(srv.Close)
		hostURL = srv.URL
	} else {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = listener.Close() })
		go func() {
			for {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				go router.serveAPI(conn)
			}
		}()
		hostURL = "api://" + listener.Addr().String()
	}

	server := testMuxServer(t, NewProvider())
	diags := testConfigureServer(t, server, map[string]any{"hosturl": hostURL, "username": "admin", "password": "admin"})
	if testHasErrorDiagnostic(diags) {
		t.Fatalf("ConfigureProvider() returned an error: %+v", diags[0])
	}
	schemas := testProviderSchema(t, server).ResourceSchemas

	return router, func(t *testing.T, typeName string) *romonResource {
		t.Helper()
		s, ok := schemas[typeName]
		if !ok {
			t.Fatalf("the provider does not serve %s", typeName)
		}
		return &romonResource{t: t, server: server, typeName: typeName, schema: s, state: tftypes.NewValue(s.ValueType(), nil)}
	}
}

func (r *romonResource) encode(value tftypes.Value) *tfprotov6.DynamicValue {
	r.t.Helper()
	encoded, err := tfprotov6.NewDynamicValue(r.schema.ValueType(), value)
	if err != nil {
		r.t.Fatal(err)
	}
	return &encoded
}

func (r *romonResource) decode(value *tfprotov6.DynamicValue) tftypes.Value {
	r.t.Helper()
	for _, secret := range r.secrets {
		if bytes.Contains(value.MsgPack, []byte(secret)) || bytes.Contains(value.JSON, []byte(secret)) {
			r.t.Errorf("a plan or the state of %s contains the secret %q", r.typeName, secret)
		}
	}
	decoded, err := value.Unmarshal(r.schema.ValueType())
	if err != nil {
		r.t.Fatal(err)
	}
	return decoded
}

func romonDiagnostics(diags []*tfprotov6.Diagnostic) string {
	var lines []string
	for _, d := range diags {
		lines = append(lines, d.Severity.String()+": "+d.Summary+": "+d.Detail)
	}
	return strings.Join(lines, "\n")
}

func (r *romonResource) plan(config map[string]any) *tfprotov6.PlanResourceChangeResponse {
	r.t.Helper()
	configValue := testProviderConfigValue(r.t, r.schema, config)

	// Terraform proposes the configuration, plus the prior value of a computed attribute.
	var proposed, prior map[string]tftypes.Value
	if err := configValue.As(&proposed); err != nil {
		r.t.Fatal(err)
	}
	if err := r.state.As(&prior); err != nil {
		r.t.Fatal(err)
	}
	proposed = maps.Clone(proposed) // As returns the map of the value itself
	for _, attr := range r.schema.Block.Attributes {
		if value, ok := prior[attr.Name]; ok && attr.Computed && proposed[attr.Name].IsNull() {
			proposed[attr.Name] = value
		}
	}

	resp, err := r.server.PlanResourceChange(context.Background(), &tfprotov6.PlanResourceChangeRequest{
		TypeName: r.typeName, PriorState: r.encode(r.state), Config: r.encode(configValue),
		ProposedNewState: r.encode(tftypes.NewValue(r.schema.ValueType(), proposed)), PriorPrivate: r.private,
	})
	if err != nil {
		r.t.Fatal(err)
	}
	return resp
}

func (r *romonResource) apply(config map[string]any) {
	r.t.Helper()
	plan := r.plan(config)
	if len(plan.Diagnostics) != 0 {
		r.t.Fatalf("plan: %s", romonDiagnostics(plan.Diagnostics))
	}
	r.decode(plan.PlannedState)
	r.applyPlanned(plan.PlannedState, testProviderConfigValue(r.t, r.schema, config), plan.PlannedPrivate, "")
}

func (r *romonResource) applyPlanned(planned *tfprotov6.DynamicValue, config tftypes.Value, private []byte, want string) {
	r.t.Helper()
	resp, err := r.server.ApplyResourceChange(context.Background(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName: r.typeName, PriorState: r.encode(r.state), PlannedState: planned, Config: r.encode(config), PlannedPrivate: private,
	})
	if err != nil {
		r.t.Fatal(err)
	}
	if got := romonDiagnostics(resp.Diagnostics); (want == "") != (got == "") || !strings.Contains(got, want) {
		r.t.Fatalf("apply: diagnostics = %q, want %q", got, want)
	}
	r.state, r.private = r.decode(resp.NewState), resp.Private
}

// destroy expects no diagnostics, or one that contains want.
func (r *romonResource) destroy(want string) {
	r.t.Helper()
	null := tftypes.NewValue(r.schema.ValueType(), nil)
	r.applyPlanned(r.encode(null), null, r.private, want)
	if !r.state.IsNull() {
		r.t.Fatalf("%s is still in the state", r.typeName)
	}
}

func (r *romonResource) refresh() {
	r.t.Helper()
	resp, err := r.server.ReadResource(context.Background(), &tfprotov6.ReadResourceRequest{
		TypeName: r.typeName, CurrentState: r.encode(r.state), Private: r.private,
	})
	if err != nil {
		r.t.Fatal(err)
	}
	if len(resp.Diagnostics) != 0 {
		r.t.Fatalf("read: %s", romonDiagnostics(resp.Diagnostics))
	}
	r.state, r.private = r.decode(resp.NewState), resp.Private
}

// load imports the resource into an empty state.
func (r *romonResource) load(id string) {
	r.t.Helper()
	resp, err := r.server.ImportResourceState(context.Background(), &tfprotov6.ImportResourceStateRequest{TypeName: r.typeName, ID: id})
	if err != nil {
		r.t.Fatal(err)
	}
	if len(resp.Diagnostics) != 0 || len(resp.ImportedResources) != 1 {
		r.t.Fatalf("import %q: %d resources, %s", id, len(resp.ImportedResources), romonDiagnostics(resp.Diagnostics))
	}
	r.state, r.private = r.decode(resp.ImportedResources[0].State), resp.ImportedResources[0].Private
	r.refresh()
}

// changed returns the attributes that a plan for config changes.
func (r *romonResource) changed(config map[string]any) []string {
	r.t.Helper()
	plan := r.plan(config)
	if len(plan.Diagnostics) != 0 {
		r.t.Fatalf("plan: %s", romonDiagnostics(plan.Diagnostics))
	}
	var before, after map[string]tftypes.Value
	if err := r.state.As(&before); err != nil {
		r.t.Fatal(err)
	}
	if err := r.decode(plan.PlannedState).As(&after); err != nil {
		r.t.Fatal(err)
	}
	var names []string
	for _, name := range slices.Sorted(maps.Keys(after)) {
		// The internal service fields are not in an imported state.
		if !reMetadataFields.MatchString(name) && !after[name].Equal(before[name]) {
			names = append(names, name)
		}
	}
	return names
}

func (r *romonResource) wantState(want map[string]any) {
	r.t.Helper()
	var state map[string]tftypes.Value
	if err := r.state.As(&state); err != nil {
		r.t.Fatal(err)
	}
	for _, name := range slices.Sorted(maps.Keys(want)) {
		if wanted := tftypes.NewValue(state[name].Type(), want[name]); !state[name].Equal(wanted) {
			r.t.Errorf("%s: %s = %s, want %s", r.typeName, name, state[name], wanted)
		}
	}
}

func wantRomonStrings(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s = %q, want %q", what, got, want)
	}
}

func TestToolRomonLifecycle(t *testing.T) {
	const idA, idB = "02:00:00:00:00:0A", "02:00:00:00:00:0B"

	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			router, newResource := newRomonServer(t, transport)
			romon := newResource(t, "routeros_tool_romon")
			romon.secrets = []string{"first-secret", "second-secret"}

			config := map[string]any{"enabled": true, "romon_id": idA, "secrets": "first-secret", "secrets_wo_version": 1}
			romon.apply(config)
			wantRomonStrings(t, "writes", router.takeWrites(), "set /tool/romon enabled=yes id="+idA+" secrets=first-secret")
			romon.wantState(map[string]any{
				"id": "tool.romon", "romon_id": idA, "current_id": idA, "enabled": true, "secrets": nil, "secrets_wo_version": 1,
			})
			romon.refresh()
			wantRomonStrings(t, "changes", romon.changed(config))

			// The RouterOS property changes only romon_id, never the ID Terraform uses.
			router.change(router.settings, "id", idB)
			romon.refresh()
			romon.wantState(map[string]any{"id": "tool.romon", "romon_id": idB, "current_id": idB, "secrets": nil})
			wantRomonStrings(t, "changes", romon.changed(config), "current_id", "romon_id")

			// Without romon_id in the configuration the router keeps its value.
			delete(config, "romon_id")
			wantRomonStrings(t, "changes", romon.changed(config))

			// A new secret alone is no change; the version sends it.
			config["secrets"] = "second-secret,first-secret"
			wantRomonStrings(t, "changes", romon.changed(config))
			config["secrets_wo_version"] = 2
			romon.apply(config)
			wantRomonStrings(t, "writes", router.takeWrites(), "set /tool/romon enabled=yes id="+idB+" secrets=second-secret,first-secret")

			config["enabled"] = false
			romon.apply(config)
			wantRomonStrings(t, "writes", router.takeWrites(), "set /tool/romon enabled=no id="+idB)

			romon.destroy("Delete operation on a system object")
			wantRomonStrings(t, "writes", router.takeWrites())

			romon.load(".")
			romon.wantState(map[string]any{"id": "tool.romon", "romon_id": idB, "enabled": false, "secrets": nil})
			wantRomonStrings(t, "changes", romon.changed(map[string]any{"enabled": false, "romon_id": strings.ToLower(idB)}))
		})
	}
}

// The router selects the ID in use. This one reports it only while RoMON is enabled.
func TestToolRomonCurrentID(t *testing.T) {
	const idA, idB = "02:00:00:00:00:0A", "02:00:00:00:00:0B"

	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			router, newResource := newRomonServer(t, transport)
			romon := newResource(t, "routeros_tool_romon")
			romon.apply(map[string]any{"enabled": true, "romon_id": idA})
			romon.wantState(map[string]any{"current_id": idA})

			for _, tc := range []struct {
				name   string
				config map[string]any
				want   []string
			}{
				{"same ID in lower case", map[string]any{"enabled": true, "romon_id": strings.ToLower(idA)}, nil},
				{"new secret", map[string]any{"enabled": true, "romon_id": idA, "secrets_wo_version": 1}, []string{"secrets_wo_version"}},
				{"new ID", map[string]any{"enabled": true, "romon_id": idB}, []string{"current_id", "romon_id"}},
				{"unknown ID", map[string]any{"enabled": true, "romon_id": tftypes.UnknownValue}, []string{"current_id", "romon_id"}},
				{"disabled", map[string]any{"enabled": false, "romon_id": idA}, []string{"current_id", "enabled"}},
			} {
				wantRomonStrings(t, "changes with "+tc.name, romon.changed(tc.config), tc.want...)
			}

			romon.apply(map[string]any{"enabled": true, "romon_id": idB})
			romon.wantState(map[string]any{"current_id": idB})
			romon.apply(map[string]any{"enabled": false, "romon_id": idB})
			romon.wantState(map[string]any{"current_id": ""})
			romon.refresh()
			romon.wantState(map[string]any{"current_id": ""})
			romon.apply(map[string]any{"enabled": true, "romon_id": idB})
			romon.wantState(map[string]any{"current_id": idB})

			// A refresh drops the old ID after a change outside of Terraform.
			router.change(router.settings, "enabled", "false")
			romon.refresh()
			romon.wantState(map[string]any{"enabled": false, "current_id": ""})
			wantRomonStrings(t, "changes", romon.changed(map[string]any{"enabled": false, "romon_id": idB}))
		})
	}
}

// The router does not report secrets_wo_version, so only the state can tell that a new secret was not sent.
func TestToolRomonFailedUpdateIsRetried(t *testing.T) {
	for _, transport := range testNames {
		for _, tc := range []struct {
			typeName string
			config   map[string]any
		}{
			{"routeros_tool_romon", map[string]any{"enabled": true}},
			{"routeros_tool_romon_port", map[string]any{"interface": "ether1"}},
			{"routeros_tool_romon_port", map[string]any{"interface": romonPortAll}},
		} {
			t.Run(fmt.Sprint(transport, " ", tc.typeName, " ", tc.config["interface"]), func(t *testing.T) {
				router, newResource := newRomonServer(t, transport)
				romon := newResource(t, tc.typeName)
				romon.secrets = []string{"first-secret", "second-secret"}

				config := maps.Clone(tc.config)
				config["secrets"], config["secrets_wo_version"] = "first-secret", 1
				romon.apply(config)
				router.takeWrites()

				config["secrets"], config["secrets_wo_version"] = "second-secret", 2
				plan := romon.plan(config)
				router.refuseNextWrite()
				romon.applyPlanned(plan.PlannedState, testProviderConfigValue(t, romon.schema, config), plan.PlannedPrivate, "refused by the test")
				wantRomonStrings(t, "writes", router.takeWrites())

				romon.refresh()
				wantRomonStrings(t, "changes after the failure", romon.changed(config), "secrets_wo_version")
				romon.apply(config)
				if writes := router.takeWrites(); len(writes) != 1 || !strings.HasSuffix(writes[0], " secrets=second-secret") {
					t.Errorf("writes = %q, want one with the new secret", writes)
				}
				wantRomonStrings(t, "changes", romon.changed(config))
			})
		}
	}
}

func TestToolRomonPortLifecycle(t *testing.T) {
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			router, newResource := newRomonServer(t, transport)
			port := newResource(t, "routeros_tool_romon_port")
			port.secrets = []string{"port-secret"}

			config := map[string]any{"interface": "ether1", "forbid": true, "comment": "wan", "secrets": "port-secret", "secrets_wo_version": 1}
			port.apply(config)
			wantRomonStrings(t, "writes", router.takeWrites(),
				"add /tool/romon/port comment=wan forbid=yes interface=ether1 secrets=port-secret")
			port.wantState(map[string]any{
				"id": "*1", "interface": "ether1", "forbid": true, "cost": 100, "disabled": false, "default": false, "secrets": nil,
			})
			port.refresh()
			wantRomonStrings(t, "changes", port.changed(config))

			// Another physical port is an update in place.
			config["interface"], config["cost"], config["disabled"] = "ether2", 200, true
			if plan := port.plan(config); len(plan.RequiresReplace) != 0 {
				t.Errorf("a new port replaces the resource: %v", plan.RequiresReplace)
			}
			port.apply(config)
			wantRomonStrings(t, "writes", router.takeWrites(),
				"set /tool/romon/port .id=*1 comment=wan cost=200 disabled=yes forbid=yes interface=ether2")

			port.load("interface=ether2")
			port.wantState(map[string]any{"id": "*1", "cost": 200, "disabled": true, "secrets": nil})

			port.destroy("")
			wantRomonStrings(t, "writes", router.takeWrites(), "remove /tool/romon/port .id=*1")
		})
	}
}

func TestToolRomonPortAdoptsBuiltinEntry(t *testing.T) {
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			router, newResource := newRomonServer(t, transport)
			port := newResource(t, "routeros_tool_romon_port")
			port.secrets = []string{"port-secret"}

			// Nothing to set: the entry is adopted as it is.
			port.apply(map[string]any{"interface": "all"})
			wantRomonStrings(t, "writes", router.takeWrites())
			port.wantState(map[string]any{"id": "*0", "default": true, "cost": 100, "forbid": false})

			// `disabled = false` is what the entry always is, so it is accepted and not sent.
			config := map[string]any{"interface": "all", "forbid": true, "disabled": false, "secrets": "port-secret", "secrets_wo_version": 1}
			port.apply(config)
			wantRomonStrings(t, "writes", router.takeWrites(), "set /tool/romon/port .id=*0 forbid=yes secrets=port-secret")
			port.wantState(map[string]any{"id": "*0", "interface": "all", "forbid": true, "disabled": false, "secrets": nil})
			wantRomonStrings(t, "changes", port.changed(config))

			router.change(router.ports[0], "forbid", "false")
			port.refresh()
			wantRomonStrings(t, "changes", port.changed(config), "forbid")
			port.apply(config)
			wantRomonStrings(t, "writes", router.takeWrites(), "set /tool/romon/port .id=*0 forbid=yes")

			// The entry stays on the router with its settings.
			port.destroy("Delete operation on a system object")
			wantRomonStrings(t, "writes", router.takeWrites())
			if entry := router.port("all"); entry["forbid"] != "true" {
				t.Errorf("the built-in entry after destroy = %v, want forbid=true", entry)
			}

			port.apply(config)
			wantRomonStrings(t, "writes", router.takeWrites(), "set /tool/romon/port .id=*0 forbid=yes secrets=port-secret")

			port.load("interface=all")
			port.wantState(map[string]any{"id": "*0", "interface": "all", "default": true, "forbid": true, "secrets": nil})
			wantRomonStrings(t, "changes", port.changed(map[string]any{"interface": "all", "forbid": true}))
		})
	}
}

func TestToolRomonPortBuiltinEntryLimits(t *testing.T) {
	router, newResource := newRomonServer(t, "REST")

	for name, tc := range map[string]struct {
		config map[string]any
		want   string
	}{
		"disabled": {map[string]any{"interface": "all", "disabled": true}, "set forbid = true"},
		"comment":  {map[string]any{"interface": "all", "comment": "x"}, "remove the comment"},
	} {
		t.Run(name, func(t *testing.T) {
			plan := newResource(t, "routeros_tool_romon_port").plan(tc.config)
			if got := romonDiagnostics(plan.Diagnostics); !strings.Contains(got, tc.want) {
				t.Errorf("plan diagnostics = %q, want %q", got, tc.want)
			}
		})
	}

	// The router can neither rename the built-in entry nor turn another one into it.
	for _, names := range [][2]string{{"all", "ether1"}, {"ether1", "all"}} {
		t.Run(names[0]+" to "+names[1], func(t *testing.T) {
			port := newResource(t, "routeros_tool_romon_port")
			port.apply(map[string]any{"interface": names[0], "cost": 10})
			plan := port.plan(map[string]any{"interface": names[1], "cost": 10})
			if len(plan.Diagnostics) != 0 || !slices.ContainsFunc(plan.RequiresReplace, tftypes.NewAttributePath().WithAttributeName("interface").Equal) {
				t.Errorf("requires replace = %v, want interface; %s", plan.RequiresReplace, romonDiagnostics(plan.Diagnostics))
			}
		})
	}

	router.mu.Lock()
	router.ports = nil
	router.mu.Unlock()
	t.Run("missing", func(t *testing.T) {
		port := newResource(t, "routeros_tool_romon_port")
		config := map[string]any{"interface": "all", "forbid": true}
		port.applyPlanned(port.plan(config).PlannedState, testProviderConfigValue(t, port.schema, config), nil, "found 0")
	})
}

func TestToolRomonSecretsAreRedacted(t *testing.T) {
	if !isSensitiveName("secrets") {
		t.Error("the debug log shows the RoMON secrets")
	}
}

const (
	testToolRomon        = "routeros_tool_romon.test"
	testToolRomonPort    = "routeros_tool_romon_port.test"
	testToolRomonPortAll = "routeros_tool_romon_port.all"
)

// testCheckRomonSettings compares the settings on the router, which has no .id for them.
func testCheckRomonSettings(name, want string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		res := MikrotikItem{}
		if err := testAccProvider.Meta().(Client).SendRequest(crudRead, &URL{Path: "/tool/romon"}, nil, &res); err != nil {
			return err
		}
		if res[name] != want {
			return fmt.Errorf("/tool/romon %s = %q, want %q", name, res[name], want)
		}
		return nil
	}
}

func TestAccToolRomon_basic(t *testing.T) {
	const romonID = "02:00:00:00:00:0A"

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
						Config: testAccToolRomonConfig(true, romonID, "acc-first", 1),
						Check: resource.ComposeTestCheckFunc(
							resource.TestCheckResourceAttr(testToolRomon, "id", "tool.romon"),
							resource.TestCheckResourceAttr(testToolRomon, "enabled", "true"),
							resource.TestCheckResourceAttr(testToolRomon, "romon_id", romonID),
							resource.TestCheckNoResourceAttr(testToolRomon, "secrets"),
							testCheckRomonSettings("id", romonID),
							testCheckRomonSettings("secrets", "acc-first"),
						),
					},
					{
						Config: testAccToolRomonConfig(true, romonID, "acc-second", 2),
						Check: resource.ComposeTestCheckFunc(
							resource.TestCheckResourceAttr(testToolRomon, "current_id", romonID),
							resource.TestCheckNoResourceAttr(testToolRomon, "secrets"),
							testCheckRomonSettings("secrets", "acc-second"),
						),
					},
					{
						ResourceName:            testToolRomon,
						ImportState:             true,
						ImportStateId:           ".",
						ImportStateVerify:       true,
						ImportStateVerifyIgnore: []string{"secrets_wo_version"},
					},
					// Destroy leaves the settings on the router, so the last step puts the defaults back.
					{
						Config: testAccToolRomonConfig(false, romonNoID, "", 3),
						Check: resource.ComposeTestCheckFunc(
							resource.TestCheckResourceAttr(testToolRomon, "enabled", "false"),
							resource.TestCheckResourceAttr(testToolRomon, "romon_id", romonNoID),
							testCheckRomonSettings("secrets", ""),
						),
					},
				},
			})
		})
	}
}

func TestAccToolRomonPort_basic(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			var port MikrotikItem
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/tool/romon/port", "routeros_tool_romon_port"),
				Steps: []resource.TestStep{
					{
						Config: testAccToolRomonPortConfig(true, 200, "acc-first", 1),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testToolRomonPort),
							testCheckResourceExists(testToolRomonPort, "/tool/romon/port", &port),
							testCheckMikrotikItemAttr(testToolRomonPort, &port, "secrets", "acc-first"),
							resource.TestCheckResourceAttr(testToolRomonPort, "interface", "ether3"),
							resource.TestCheckResourceAttr(testToolRomonPort, "forbid", "true"),
							resource.TestCheckResourceAttr(testToolRomonPort, "cost", "200"),
							resource.TestCheckNoResourceAttr(testToolRomonPort, "secrets"),
						),
					},
					{
						Config: testAccToolRomonPortConfig(false, 300, "acc-second", 2),
						Check: resource.ComposeTestCheckFunc(
							testCheckResourceExists(testToolRomonPort, "/tool/romon/port", &port),
							testCheckMikrotikItemAttr(testToolRomonPort, &port, "secrets", "acc-second"),
							resource.TestCheckResourceAttr(testToolRomonPort, "forbid", "false"),
							resource.TestCheckResourceAttr(testToolRomonPort, "cost", "300"),
						),
					},
					{
						ResourceName:            testToolRomonPort,
						ImportState:             true,
						ImportStateId:           "interface=ether3",
						ImportStateVerify:       true,
						ImportStateVerifyIgnore: []string{"secrets_wo_version"},
					},
				},
			})
		})
	}
}

func TestAccToolRomonPort_builtin(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			var port MikrotikItem
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy: func(*terraform.State) error {
					rows, err := ReadItemsFiltered([]string{"interface=all"}, "/tool/romon/port", testAccProvider.Meta().(Client))
					if err != nil {
						return err
					}
					if len(*rows) != 1 {
						return fmt.Errorf("found %d entries with interface=all after destroy, want 1", len(*rows))
					}
					return nil
				},
				Steps: []resource.TestStep{
					{
						Config: testAccToolRomonPortAllConfig(true, 50, "acc-first", 1),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testToolRomonPortAll),
							testCheckResourceExists(testToolRomonPortAll, "/tool/romon/port", &port),
							testCheckMikrotikItemAttr(testToolRomonPortAll, &port, "secrets", "acc-first"),
							resource.TestCheckResourceAttr(testToolRomonPortAll, "default", "true"),
							resource.TestCheckResourceAttr(testToolRomonPortAll, "forbid", "true"),
							resource.TestCheckResourceAttr(testToolRomonPortAll, "cost", "50"),
							resource.TestCheckNoResourceAttr(testToolRomonPortAll, "secrets"),
						),
					},
					{
						ResourceName:            testToolRomonPortAll,
						ImportState:             true,
						ImportStateId:           "interface=all",
						ImportStateVerify:       true,
						ImportStateVerifyIgnore: []string{"secrets_wo_version"},
					},
					// Destroy leaves the settings on the router, so the last step puts the defaults back.
					{
						Config: testAccToolRomonPortAllConfig(false, 100, "", 2),
						Check: resource.ComposeTestCheckFunc(
							testCheckResourceExists(testToolRomonPortAll, "/tool/romon/port", &port),
							testCheckMikrotikItemAttr(testToolRomonPortAll, &port, "secrets", ""),
							resource.TestCheckResourceAttr(testToolRomonPortAll, "forbid", "false"),
							resource.TestCheckResourceAttr(testToolRomonPortAll, "cost", "100"),
						),
					},
				},
			})
		})
	}
}

func testAccToolRomonConfig(enabled bool, id, secrets string, version int) string {
	return fmt.Sprintf(`%v

resource "routeros_tool_romon" "test" {
  enabled            = %v
  romon_id           = %q
  secrets            = %q
  secrets_wo_version = %d
}
`, providerConfig, enabled, id, secrets, version)
}

func testAccToolRomonPortConfig(forbid bool, cost int, secrets string, version int) string {
	return fmt.Sprintf(`%v

resource "routeros_tool_romon_port" "test" {
  interface          = "ether3"
  forbid             = %v
  cost               = %d
  secrets            = %q
  secrets_wo_version = %d
}
`, providerConfig, forbid, cost, secrets, version)
}

func testAccToolRomonPortAllConfig(forbid bool, cost int, secrets string, version int) string {
	return fmt.Sprintf(`%v

resource "routeros_tool_romon_port" "all" {
  interface          = "all"
  forbid             = %v
  cost               = %d
  secrets            = %q
  secrets_wo_version = %d
}
`, providerConfig, forbid, cost, secrets, version)
}
