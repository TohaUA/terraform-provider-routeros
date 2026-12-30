package routeros

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/go-routeros/routeros/v3/proto"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// menuRouter keeps menus in memory and answers print, add, set and remove over the native API and REST. A menu whose
// row has no .id holds settings. It listens on a random port of the loopback interface only.
type menuRouter struct {
	mu       sync.Mutex
	menus    map[string][]MikrotikItem
	failures map[string]string // the error message for a command such as "/ip/pool/print"
	requests []string
	lastID   int
}

func newMenuRouter(t *testing.T, menus map[string][]MikrotikItem) *menuRouter {
	t.Helper()
	isolateClientGlobals(t)

	r := &menuRouter{menus: map[string][]MikrotikItem{}, failures: map[string]string{}, lastID: 0xA0}
	for menu, rows := range menus {
		r.menus[menu] = []MikrotikItem{}
		for _, row := range rows {
			r.menus[menu] = append(r.menus[menu], maps.Clone(row))
		}
	}
	r.menus["/system/resource"] = []MikrotikItem{{"version": "7.25.3 (stable)"}}

	return r
}

func (r *menuRouter) hostURL(t *testing.T, transport string) string {
	t.Helper()

	if transport == "REST" {
		server := httptest.NewServer(http.HandlerFunc(r.serveREST))
		t.Cleanup(server.Close)
		return server.URL
	}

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
			go r.serveAPI(conn)
		}
	}()

	return "api://" + listener.Addr().String()
}

// received returns the commands since the last call.
func (r *menuRouter) received() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	requests := r.requests
	r.requests = nil
	return requests
}

func (r *menuRouter) fail(command, message string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failures[command] = message
}

// clear removes all objects of a menu, as somebody else would.
func (r *menuRouter) clear(menu string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.menus[menu] = nil
}

func (r *menuRouter) execute(menu, verb string, args, query map[string]string) ([]MikrotikItem, string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.requests = append(r.requests, menu+"/"+verb)
	rows, ok := r.menus[menu]
	if message := r.failures[menu+"/"+verb]; message != "" {
		return nil, message
	} else if !ok {
		return nil, "no such command"
	}

	id := args[".id"]
	delete(args, ".id")
	for name, value := range args {
		args[name] = BoolFromMikrotikJSONStr(value) // accepts yes and no, reports true and false
	}
	index := slices.IndexFunc(rows, func(row MikrotikItem) bool { return row[".id"] == id })

	switch verb {
	case "print":
		var found []MikrotikItem
		for _, row := range rows {
			matches := true
			for name, value := range query {
				matches = matches && row[name] == value
			}
			if matches {
				found = append(found, maps.Clone(row))
			}
		}
		return found, ""
	case "add":
		r.lastID++
		row := MikrotikItem{".id": fmt.Sprintf("*%X", r.lastID)}
		maps.Copy(row, args)
		r.menus[menu] = append(rows, row)
		return []MikrotikItem{maps.Clone(row)}, ""
	case "set":
		if index < 0 {
			return nil, "no such item"
		}
		maps.Copy(rows[index], args)
		return []MikrotikItem{maps.Clone(rows[index])}, ""
	case "remove":
		if index < 0 {
			return nil, "no such item"
		}
		r.menus[menu] = slices.Delete(rows, index, index+1)
		return nil, ""
	}

	return nil, "no such command"
}

func (r *menuRouter) serveAPI(conn net.Conn) {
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

		args, query := map[string]string{}, map[string]string{}
		for _, word := range words[1:] {
			target := args
			if rest, ok := strings.CutPrefix(word, "?"); ok {
				target, word = query, "="+strings.TrimPrefix(rest, "=")
			}
			name, value, _ := strings.Cut(word[1:], "=")
			target[name] = value
		}

		at := strings.LastIndex(words[0], "/")
		verb := words[0][at+1:]
		rows, failure := r.execute(words[0][:at], verb, args, query)
		switch {
		case failure != "":
			send("!trap", MikrotikItem{"message": failure})
			send("!done", nil)
		case verb == "add":
			send("!done", MikrotikItem{"ret": rows[0][".id"]})
		default:
			if verb == "print" {
				for _, row := range rows {
					send("!re", row)
				}
			}
			send("!done", nil)
		}
	}
}

func (r *menuRouter) serveREST(w http.ResponseWriter, req *http.Request) {
	menu := strings.TrimPrefix(req.URL.Path, "/rest")
	args, query := map[string]string{}, map[string]string{}
	if req.Method != http.MethodGet && req.Method != http.MethodDelete {
		if err := json.NewDecoder(req.Body).Decode(&args); err != nil {
			http.Error(w, `{"error":400,"message":"Bad Request","detail":"no JSON object"}`, http.StatusBadRequest)
			return
		}
	}

	var verb string
	switch req.Method {
	case http.MethodGet:
		verb = "print"
		for name, values := range req.URL.Query() {
			query[name] = values[0]
		}
	case http.MethodPut:
		verb = "add"
	case http.MethodPost:
		menu, verb = strings.TrimSuffix(menu, "/set"), "set"
	case http.MethodPatch, http.MethodDelete:
		at := strings.LastIndex(menu, "/")
		menu, args[".id"], verb = menu[:at], menu[at+1:], "set"
		if req.Method == http.MethodDelete {
			verb = "remove"
		}
	}

	rows, failure := r.execute(menu, verb, args, query)
	w.Header().Set("Content-Type", "application/json")
	switch {
	case failure != "":
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": 400, "message": "Bad Request", "detail": failure})
	case req.Method == http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
	case req.Method == http.MethodPost || rows == nil:
		_, _ = fmt.Fprint(w, "[]")
	case verb == "print" && rows[0][".id"] != "":
		_ = json.NewEncoder(w).Encode(rows)
	default:
		_ = json.NewEncoder(w).Encode(rows[0])
	}
}

// testTerraform calls the mux server the way Terraform does.
type testTerraform struct {
	tfprotov6.ProviderServer
	t          *testing.T
	router     *menuRouter
	schemas    *tfprotov6.GetProviderSchemaResponse
	identities map[string]*tfprotov6.ResourceIdentitySchema
}

func newTestTerraform(t *testing.T, transport string, sdkProvider *schema.Provider, menus map[string][]MikrotikItem) *testTerraform {
	t.Helper()
	testClearProviderEnv(t)

	router := newMenuRouter(t, menus)
	server := testMuxServer(t, sdkProvider)
	diags := testConfigureServer(t, server, map[string]any{
		"hosturl": router.hostURL(t, transport), "username": "admin", "password": "secret", "suppress_syso_del_warn": true,
	})
	if testHasErrorDiagnostic(diags) {
		t.Fatalf("ConfigureProvider() returned an error: %s", testDiagnosticText(diags))
	}
	router.received()

	tf := &testTerraform{ProviderServer: server, t: t, router: router, schemas: testProviderSchema(t, server)}
	identities, err := server.GetResourceIdentitySchemas(context.Background(), &tfprotov6.GetResourceIdentitySchemasRequest{})
	if err != nil {
		t.Fatal(err)
	}
	tf.identities = identities.IdentitySchemas

	return tf
}

func testListed(t *testing.T, typeName string) listedResource {
	t.Helper()
	i := slices.IndexFunc(listedResources, func(l listedResource) bool { return l.typeName == typeName })
	if i < 0 {
		t.Fatalf("%s is not in the registry", typeName)
	}

	return listedResources[i]
}

func (tf *testTerraform) stateType(typeName string) tftypes.Type {
	return tf.schemas.ResourceSchemas[typeName].ValueType()
}

func (tf *testTerraform) encode(value tftypes.Value) *tfprotov6.DynamicValue {
	tf.t.Helper()
	encoded, err := tfprotov6.NewDynamicValue(value.Type(), value)
	if err != nil {
		tf.t.Fatal(err)
	}

	return &encoded
}

// attributes decodes an object. A null object has none.
func (tf *testTerraform) attributes(value *tfprotov6.DynamicValue, valueType tftypes.Type) map[string]tftypes.Value {
	tf.t.Helper()
	decoded, err := value.Unmarshal(valueType)
	if err != nil {
		tf.t.Fatal(err)
	}
	var attributes map[string]tftypes.Value
	if err := decoded.As(&attributes); err != nil {
		tf.t.Fatal(err)
	}

	return attributes
}

func (tf *testTerraform) text(value tftypes.Value) string {
	tf.t.Helper()
	var text string
	if err := value.As(&text); err != nil {
		tf.t.Fatal(err)
	}

	return text
}

// identity returns the value of the only attribute, after checking its name.
func (tf *testTerraform) identity(typeName string, data *tfprotov6.ResourceIdentityData) string {
	tf.t.Helper()
	if data == nil || data.IdentityData == nil {
		tf.t.Fatalf("%s: there is no identity", typeName)
	}
	attributes := tf.attributes(data.IdentityData, tf.identities[typeName].ValueType())
	name := testListed(tf.t, typeName).identityAttribute()
	if len(attributes) != 1 || attributes[name].IsNull() {
		tf.t.Fatalf("%s: identity = %v, want only %s", typeName, attributes, name)
	}

	return tf.text(attributes[name])
}

func (tf *testTerraform) identityData(typeName, value string) *tfprotov6.ResourceIdentityData {
	tf.t.Helper()
	return &tfprotov6.ResourceIdentityData{IdentityData: tf.encode(tftypes.NewValue(tf.identities[typeName].ValueType(),
		map[string]tftypes.Value{testListed(tf.t, typeName).identityAttribute(): tftypes.NewValue(tftypes.String, value)}))}
}

// testNullValue stands for null in a filter.
const testNullValue = "<null>"

// listConfig encodes a config block. A nil filter leaves out the block, which Terraform sends as a null object.
func (tf *testTerraform) listConfig(typeName string, filter map[string]string) *tfprotov6.DynamicValue {
	tf.t.Helper()

	configType := tf.schemas.ListResourceSchemas[typeName].ValueType()
	if filter == nil {
		return tf.encode(tftypes.NewValue(configType, nil))
	}
	values := map[string]tftypes.Value{}
	for name, value := range filter {
		values[name] = tftypes.NewValue(tftypes.String, value)
		if value == testNullValue {
			values[name] = tftypes.NewValue(tftypes.String, nil)
		}
	}

	return tf.encode(tftypes.NewValue(configType, map[string]tftypes.Value{
		KeyFilter: tftypes.NewValue(tftypes.Map{ElementType: tftypes.String}, values),
	}))
}

func (tf *testTerraform) list(typeName string, filter map[string]string, includeResource bool, limit int64) []tfprotov6.ListResourceResult {
	tf.t.Helper()

	stream, err := tf.ProviderServer.(tfprotov6.ListResourceServer).ListResource(context.Background(), &tfprotov6.ListResourceRequest{
		TypeName: typeName, Config: tf.listConfig(typeName, filter), IncludeResource: includeResource, Limit: limit,
	})
	if err != nil {
		tf.t.Fatal(err)
	}

	return slices.Collect(stream.Results)
}

// listNames returns the display names and accepts no diagnostics.
func (tf *testTerraform) listNames(typeName string, filter map[string]string, limit int64) []string {
	tf.t.Helper()

	names := []string{}
	for _, result := range tf.list(typeName, filter, false, limit) {
		if len(result.Diagnostics) != 0 {
			tf.t.Fatalf("%s: unexpected diagnostics: %s", typeName, testDiagnosticText(result.Diagnostics))
		}
		if result.Resource != nil {
			tf.t.Errorf("%s: got a resource without include_resource", typeName)
		}
		names = append(names, result.DisplayName)
	}

	return names
}

func (tf *testTerraform) importState(typeName, id string, identity *tfprotov6.ResourceIdentityData) (*tfprotov6.ImportedResource, string) {
	tf.t.Helper()

	resp, err := tf.ImportResourceState(context.Background(),
		&tfprotov6.ImportResourceStateRequest{TypeName: typeName, ID: id, Identity: identity})
	if err != nil {
		tf.t.Fatal(err)
	}
	if len(resp.ImportedResources) != 1 {
		return nil, testDiagnosticText(resp.Diagnostics)
	}

	return resp.ImportedResources[0], testDiagnosticText(resp.Diagnostics)
}

// read accepts no diagnostics.
func (tf *testTerraform) read(typeName string, state *tfprotov6.DynamicValue, identity *tfprotov6.ResourceIdentityData, private []byte) *tfprotov6.ReadResourceResponse {
	tf.t.Helper()

	resp, err := tf.ReadResource(context.Background(),
		&tfprotov6.ReadResourceRequest{TypeName: typeName, CurrentState: state, CurrentIdentity: identity, Private: private})
	if err != nil {
		tf.t.Fatal(err)
	}
	if len(resp.Diagnostics) != 0 {
		tf.t.Fatalf("%s: unexpected diagnostics after a read: %s", typeName, testDiagnosticText(resp.Diagnostics))
	}

	return resp
}

func testTransports(t *testing.T, test func(t *testing.T, transport string)) {
	t.Helper()
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) { test(t, transport) })
	}
}

const testListSecret = "do-not-show-me"

// testMenus has a sample of every menu in the registry.
var testMenus = map[string][]MikrotikItem{
	"/interface/bridge": {{
		".id": "*8", "name": "bridge", "mtu": "auto", "actual-mtu": "1500", "l2mtu": "65535", "arp": "enabled",
		"arp-timeout": "auto", "mac-address": "02:00:00:00:00:08", "protocol-mode": "rstp", "fast-forward": "true",
		"igmp-snooping": "true", "igmp-version": "2", "mld-version": "1", "multicast-router": "temporary-query",
		"multicast-querier": "false", "startup-query-count": "2", "last-member-query-count": "2", "last-member-query-interval": "1s",
		"membership-interval": "4m20s", "querier-interval": "4m15s", "query-interval": "2m5s", "query-response-interval": "10s",
		"startup-query-interval": "31s250ms", "auto-mac": "true", "ageing-time": "5m", "priority": "0x8000", "max-message-age": "20s",
		"forward-delay": "15s", "transmit-hold-count": "6", "vlan-filtering": "true", "ether-type": "0x8100", "pvid": "1",
		"frame-types": "admit-all", "ingress-filtering": "true", "dhcp-snooping": "false", "port-cost-mode": "long", "mvrp": "false",
		"max-learned-entries": "auto", "running": "true", "disabled": "false", "dynamic": "false", "comment": "defconf",
	}},
	"/interface/bridge/port": {{
		".id": "*0", ".nextid": "*1", "auto-isolate": "false", "bpdu-guard": "false", "bridge": "bridge", "broadcast-flood": "true",
		"comment": "defconf", "debug-info": " prio 0x0 num 2\n", "designated-bridge": "0x8000.74:4D:28:8F:CA:7D",
		"designated-cost": "0", "designated-port-number": "1", "disabled": "false", "dynamic": "false", "edge": "auto",
		"edge-port": "false", "edge-port-discovery": "true", "external-fdb-status": "false", "fast-leave": "false",
		"forward-transitions": "1", "forwarding": "true", "frame-types": "admit-only-vlan-tagged", "horizon": "none", "hw": "true",
		"hw-offload": "false", "inactive": "false", "ingress-filtering": "true", "interface": "ether2", "internal-path-cost": "10",
		"learn": "auto", "learning": "true", "multicast-router": "temporary-query", "path-cost": "10", "point-to-point": "auto",
		"point-to-point-port": "true", "port-number": "2", "priority": "0x80", "pvid": "1", "restricted-role": "false",
		"restricted-tcn": "false", "role": "root-port", "root-path-cost": "10", "sending-rstp": "true", "status": "in-bridge",
		"tag-stacking": "false", "trusted": "false", "unknown-multicast-flood": "true", "unknown-unicast-flood": "true",
	}},
	"/interface/list": {
		{".id": "*2000000", "name": "all", "comment": "contains all interfaces", "dynamic": "false", "builtin": "true", "exclude": "", "include": ""},
		{".id": "*1", "name": "wan", "dynamic": "false", "builtin": "false", "exclude": "", "include": ""},
		{".id": "*2", "name": "made", "dynamic": "true", "builtin": "false", "exclude": "", "include": ""},
		{".id": "*2000001", "name": "both", "dynamic": "true", "builtin": "true", "exclude": "", "include": ""},
		{".id": "*3", "name": "lan", "comment": "local", "dynamic": "false", "builtin": "false", "exclude": "", "include": "wan"},
		{".id": "*4", "name": "dmz", "dynamic": "false", "builtin": "false", "exclude": "", "include": ""},
	},
	"/interface/list/member": {{".id": "*1", "list": "wan", "interface": "ether1", "disabled": "false", "dynamic": "false"}},
	"/interface/vlan": {{
		".id": "*9", "name": "vlan10", "interface": "ether2", "vlan-id": "10", "mtu": "1500", "l2mtu": "1500",
		"mac-address": "02:00:00:00:00:09", "arp": "enabled", "arp-timeout": "auto", "disabled": "false", "running": "true",
		"use-service-tag": "false", "loop-protect": "default", "loop-protect-status": "off", "loop-protect-send-interval": "5s",
		"loop-protect-disable-time": "5m", "mvrp": "false",
	}},
	"/ip/address": {{
		".id": "*2", "actual-interface": "vlan2", "address": "10.0.0.1/24", "disabled": "false", "dynamic": "false",
		"interface": "vlan15", "invalid": "false", "network": "10.0.0.0", "slave": "false", "vrf": "main",
	}},
	"/ip/firewall/address-list": {{
		".id": "*1", "address": "192.0.2.1", "creation-time": "2026-01-01 00:00:00", "disabled": "false", "dynamic": "false", "list": "AAA",
	}},
	"/ip/pool": {{
		".id": "*1", "name": "dhcp", "ranges": "10.0.0.2-10.0.0.9,10.0.1.2-10.0.1.9", "available": "16", "total": "16", "used": "0",
	}},
	"/snmp": {{
		"contact": "", "enabled": "false", "engine-id": "80003a8c04", "engine-id-suffix": "", "location": "rack 1", "src-address": "::",
		"trap-community": testListSecret, "trap-generators": "temp-exception", "trap-target": "", "trap-version": "1", "vrf": "main",
	}},
	"/system/identity": {{"name": "MikroTik"}},
	"/system/ntp/client": {{
		"enabled": "true", "freq-drift": "3.109", "mode": "unicast", "servers": "168.119.4.163,time.example", "status": "synchronized",
		"synced-server": "168.119.4.163", "synced-stratum": "1", "system-offset": "1.703", "vrf": "main",
	}},
}

// The registry only works for resources that follow its rules. A new entry has to pass this test and the comparison with
// an import below.
func TestListedResourcesFollowTheRules(t *testing.T) {
	resources := Provider().ResourcesMap
	seen := map[string]bool{}
	for _, listed := range listedResources {
		r := resources[listed.typeName]
		if seen[listed.typeName] {
			t.Errorf("%s is in the registry twice", listed.typeName)
		}
		seen[listed.typeName] = true

		if !listed.singleton && GetMetadata(r.Schema).IdType != Id {
			t.Errorf("%s: the ID is not the .id, so it can change", listed.typeName)
		}
		if r.Schema[MetaTransformSet] != nil {
			t.Errorf("%s: the filter does not know the names in a transform set", listed.typeName)
		}
		for _, name := range listed.display {
			if attribute := r.Schema[KebabToSnake(name)]; attribute == nil || attribute.Sensitive || attribute.WriteOnly {
				t.Errorf("%s: %q cannot be a display name", listed.typeName, name)
			}
		}
		if len(testMenus[resourceMenu(r)]) == 0 {
			t.Errorf("%s: testMenus has no sample of %s", listed.typeName, resourceMenu(r))
		}
	}
}

func TestListResourceFindsObjects(t *testing.T) {
	testTransports(t, func(t *testing.T, transport string) {
		tf := newTestTerraform(t, transport, NewProvider(), testMenus)

		for name, tc := range map[string]struct {
			filter map[string]string
			limit  int64
			want   []string
		}{
			"no config block":         {limit: 100, want: []string{"wan", "lan", "dmz"}},
			"empty filter":            {filter: map[string]string{}, limit: 100, want: []string{"wan", "lan", "dmz"}},
			"filter":                  {filter: map[string]string{"name": "lan"}, limit: 100, want: []string{"lan"}},
			"both conditions apply":   {filter: map[string]string{"name": "lan", "include": "dmz"}, limit: 100, want: []string{}},
			"no such object":          {filter: map[string]string{"name": "guest"}, limit: 100, want: []string{}},
			"limit skips left out":    {limit: 2, want: []string{"wan", "lan"}},
			"dynamic asked for":       {filter: map[string]string{"dynamic": "true"}, limit: 100, want: []string{"made", "both"}},
			"builtin asked for":       {filter: map[string]string{"builtin": "true"}, limit: 100, want: []string{"all", "both"}},
			"only builtin in filter":  {filter: map[string]string{"builtin": "false"}, limit: 100, want: []string{"wan", "lan", "dmz"}},
			"left out if not a match": {filter: map[string]string{"name": "all"}, limit: 100, want: []string{}},
		} {
			t.Run(name, func(t *testing.T) {
				tf.t = t
				if got := tf.listNames("routeros_interface_list", tc.filter, tc.limit); !slices.Equal(got, tc.want) {
					t.Errorf("listed %q, want %q", got, tc.want)
				}
				if got, want := tf.router.received(), []string{"/interface/list/print"}; !slices.Equal(got, want) {
					t.Errorf("the router received %q, want %q", got, want)
				}
			})
		}
	})
}

// The filter takes the attribute names of the resource. RouterOS spells them with dashes, or has another name.
func TestListResourceFilterNames(t *testing.T) {
	testTransports(t, func(t *testing.T, transport string) {
		tf := newTestTerraform(t, transport, NewProvider(), testMenus)
		for _, tc := range []struct{ typeName, attribute, value, want string }{
			{"routeros_interface_vlan", "vlan_id", "10", "vlan10"},
			{"routeros_interface_bridge", "last_member_interval", "1s", "bridge"},
			{"routeros_interface_list", "id", "*3", "lan"},
		} {
			if got := tf.listNames(tc.typeName, map[string]string{tc.attribute: tc.value}, 100); !slices.Equal(got, []string{tc.want}) {
				t.Errorf("%s with %s = %q: listed %q, want %q", tc.typeName, tc.attribute, tc.value, got, tc.want)
			}
		}
	})

	const typeName = "routeros_interface_vlan"
	tf := newTestTerraform(t, "REST", NewProvider(), testMenus)
	for name, want := range map[string]string{"vlan_id": "", "id": "", "dynamic": "", "vlan-id": "Invalid attribute name", "vlan": "Invalid attribute name", MetaResourcePath: "Invalid attribute name"} {
		resp, err := tf.ProviderServer.(tfprotov6.ListResourceServer).ValidateListResourceConfig(context.Background(),
			&tfprotov6.ValidateListResourceConfigRequest{TypeName: typeName, Config: tf.listConfig(typeName, map[string]string{name: "10"})})
		if err != nil {
			t.Fatal(err)
		}
		if got := testDiagnosticText(resp.Diagnostics); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%s: diagnostics = %q, want %q", name, got, want)
		}
	}
}

// A variable can be null. Without the condition, the query would list every object.
func TestListResourceRefusesANullFilterValue(t *testing.T) {
	testTransports(t, func(t *testing.T, transport string) {
		tf := newTestTerraform(t, transport, NewProvider(), testMenus)
		for attribute, want := range map[string]string{"name": "Missing filter value", "nam": "Invalid attribute name"} {
			results := tf.list("routeros_interface_list", map[string]string{attribute: testNullValue}, false, 100)
			if len(results) != 1 || !strings.Contains(testDiagnosticText(results[0].Diagnostics), want) {
				t.Errorf("%s: want one result with the error %q, got %+v", attribute, want, results)
			}
		}
		if got := tf.router.received(); len(got) != 0 {
			t.Errorf("the router received %q", got)
		}
	})
}

// A listed object is what an import by its identity reads, but without secrets. The configuration that Terraform
// generates from it has no id, which Terraform would reject.
func TestListResourceMatchesImport(t *testing.T) {
	testTransports(t, func(t *testing.T, transport string) {
		tf := newTestTerraform(t, transport, NewProvider(), testMenus)

		for _, listed := range listedResources {
			t.Run(listed.typeName, func(t *testing.T) {
				tf.t = t
				stateType := tf.stateType(listed.typeName)
				results := tf.list(listed.typeName, nil, true, 1)
				if len(results) != 1 || len(results[0].Diagnostics) != 0 {
					t.Fatalf("want one result without diagnostics, got %+v", results)
				}

				imported, diags := tf.importState(listed.typeName, "", results[0].Identity)
				if diags != "" {
					t.Fatalf("import: %s", diags)
				}
				read := tf.read(listed.typeName, imported.State, imported.Identity, imported.Private)
				if got, want := tf.identity(listed.typeName, results[0].Identity), tf.identity(listed.typeName, read.NewIdentity); got != want {
					t.Errorf("identity = %q, want %q", got, want)
				}

				got, want := tf.attributes(results[0].Resource, stateType), tf.attributes(read.NewState, stateType)
				for _, attribute := range tf.schemas.ResourceSchemas[listed.typeName].Block.Attributes {
					if attribute.Sensitive || attribute.WriteOnly {
						want[attribute.Name] = tftypes.NewValue(attribute.Type, nil)
					}
				}
				for name := range want {
					if !got[name].Equal(want[name]) {
						t.Errorf("%s: listed %s, imported %s", name, got[name], want[name])
					}
				}

				generated, err := tf.GenerateResourceConfig(context.Background(),
					&tfprotov6.GenerateResourceConfigRequest{TypeName: listed.typeName, State: results[0].Resource})
				if err != nil {
					t.Fatal(err)
				}
				if len(generated.Diagnostics) != 0 {
					t.Errorf("GenerateResourceConfig() returned: %s", testDiagnosticText(generated.Diagnostics))
				}
				if config := tf.attributes(generated.Config, stateType); len(config) == 0 || !config["id"].IsNull() {
					t.Errorf("the generated configuration is empty or has an id: %v", config)
				}
			})
		}
	})
}

func TestListResourceDisplayNames(t *testing.T) {
	tf := newTestTerraform(t, "REST", NewProvider(), testMenus)

	for typeName, want := range map[string]string{
		"routeros_interface_bridge":      "bridge",
		"routeros_interface_bridge_port": "bridge ether2",
		"routeros_interface_list_member": "wan ether1",
		"routeros_interface_vlan":        "vlan10",
		"routeros_ip_address":            "10.0.0.1/24 vlan15",
		"routeros_ip_firewall_addr_list": "AAA 192.0.2.1",
		"routeros_ip_pool":               "dhcp",
		"routeros_snmp":                  "/snmp",
		"routeros_system_identity":       "MikroTik",
		"routeros_system_ntp_client":     "/system/ntp/client",
	} {
		if got := tf.listNames(typeName, nil, 100); !slices.Equal(got, []string{want}) {
			t.Errorf("%s: display names = %q, want %q", typeName, got, want)
		}
	}
}

func TestListResourceReportsRouterErrors(t *testing.T) {
	testTransports(t, func(t *testing.T, transport string) {
		tf := newTestTerraform(t, transport, NewProvider(), testMenus)
		for typeName, menu := range map[string]string{"routeros_ip_pool": "/ip/pool", "routeros_snmp": "/snmp"} {
			tf.router.fail(menu+"/print", "not enough permissions (9)")

			results := tf.list(typeName, nil, false, 100)
			if len(results) != 1 {
				t.Fatalf("%s: got %d results, want 1", typeName, len(results))
			}
			wantDiagnostic(t, testDiagnosticText(results[0].Diagnostics), "ERROR", menu, "not enough permissions (9)")
		}
	})
}

// Terraform drops all results after an error, so the message has to name the object.
func TestListResourceNamesTheObjectInAnError(t *testing.T) {
	const typeName = "routeros_interface_vlan"

	tf := newTestTerraform(t, "REST", NewProvider(), map[string][]MikrotikItem{"/interface/vlan": {
		{".id": "*1", "name": "good", "vlan-id": "10"}, {".id": "*2", "name": "bad", "vlan-id": "ten"},
	}})

	if got, want := tf.listNames(typeName, nil, 100), []string{"good", "bad"}; !slices.Equal(got, want) {
		t.Errorf("without include_resource, listed %q, want %q", got, want)
	}
	results := tf.list(typeName, nil, true, 100)
	if len(results) != 2 || len(results[0].Diagnostics) != 0 {
		t.Fatalf("want two results, the first without diagnostics, got %+v", results)
	}
	wantDiagnostic(t, testDiagnosticText(results[1].Diagnostics), "ERROR", "vlan_id", typeName+" bad")
}

func TestListResourceNeedsAConfiguredProvider(t *testing.T) {
	testClearProviderEnv(t)
	server := testMuxServer(t, NewProvider())
	tf := &testTerraform{ProviderServer: server, t: t, schemas: testProviderSchema(t, server)}

	results := tf.list("routeros_ip_pool", nil, false, 100)
	if len(results) != 1 {
		t.Fatalf("got %d results, want 1", len(results))
	}
	wantDiagnostic(t, testDiagnosticText(results[0].Diagnostics), "ERROR", "Provider not configured")
}

// `terraform query -json` prints sensitive values, so none may leave the provider. The resources of the registry have
// theirs at the top level only. This one has more places for them.
func TestListResourceHidesSecrets(t *testing.T) {
	const typeName = "routeros_test"
	text := func(s schema.Schema) *schema.Schema {
		s.Type, s.Optional = schema.TypeString, true
		return &s
	}

	testTransports(t, func(t *testing.T, transport string) {
		resSchema := map[string]*schema.Schema{
			MetaResourcePath: PropResourcePath("/test"),
			MetaId:           PropId(Id),
			KeyName:          text(schema.Schema{}),
			"password":       text(schema.Schema{Sensitive: true}),
			"write_only":     text(schema.Schema{WriteOnly: true}),
			"passwords":      {Type: schema.TypeList, Optional: true, Sensitive: true, Elem: text(schema.Schema{})},
			"block": {Type: schema.TypeList, Optional: true, Computed: true, Elem: &schema.Resource{Schema: map[string]*schema.Schema{
				KeyName:    text(schema.Schema{}),
				"password": text(schema.Schema{Sensitive: true}),
			}}},
		}
		sdkProvider := NewProvider()
		sdkProvider.ResourcesMap[typeName] = &schema.Resource{
			CreateContext: DefaultCreate(resSchema), ReadContext: DefaultRead(resSchema), UpdateContext: DefaultUpdate(resSchema),
			DeleteContext: DefaultDelete(resSchema), Schema: resSchema,
			Importer: &schema.ResourceImporter{StateContext: ImportStateCustomContext(resSchema)},
		}

		// The log redaction builds a provider of its own on first use, and that one does not have the test resource.
		loadSensitiveNames()

		listed, previous := listedResource{typeName: typeName, display: []string{"name"}}, listedResources
		listed.addIdentity(sdkProvider.ResourcesMap[typeName])
		listedResources = append(slices.Clone(previous), listed)
		t.Cleanup(func() { listedResources = previous })

		tf := newTestTerraform(t, transport, sdkProvider, map[string][]MikrotikItem{"/test": {{
			".id": "*1", "name": "shown", "password": testListSecret, "write-only": testListSecret, "passwords": testListSecret,
			"block.name": "shown", "block.password": testListSecret,
		}}})

		results := tf.list(typeName, nil, true, 100)
		if len(results) != 1 || len(results[0].Diagnostics) != 0 {
			t.Fatalf("want one result without diagnostics, got %+v", results)
		}
		listedValue, err := results[0].Resource.Unmarshal(tf.stateType(typeName))
		if err != nil {
			t.Fatal(err)
		}
		if got := listedValue.String(); strings.Contains(got, testListSecret) || strings.Count(got, `"shown"`) != 2 {
			t.Errorf("want both names and no secret, got %s", got)
		}

		// Without this, the test would also pass for a resource that never had the secrets.
		imported, _ := tf.importState(typeName, "*1", nil)
		state, err := tf.read(typeName, imported.State, imported.Identity, imported.Private).NewState.Unmarshal(tf.stateType(typeName))
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Count(state.String(), testListSecret); got != 3 {
			t.Errorf("the state has %d secrets, want 3: %s", got, state)
		}
	})
}
