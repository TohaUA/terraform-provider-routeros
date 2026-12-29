package routeros

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/go-routeros/routeros/v3/proto"
	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/go-cty/cty/msgpack"
	"github.com/hashicorp/terraform-plugin-go/tfprotov5"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const routingRulePath = "/routing/rule"

type fakeRuleCommand struct {
	name string
	args MikrotikItem
}

// fakeRuleTable is the /routing/rule menu of a router. It answers the native API and REST in their own framing, so that the
// tests use the real client of each transport. It listens on a random port of the loopback interface only.
type fakeRuleTable struct {
	mu        sync.Mutex
	rules     []MikrotikItem
	nextID    int
	commands  []fakeRuleCommand // everything but print
	listReads int               // how many times the whole table was read
	traps     map[string]string // command name -> error; "print" only fails a read of the whole table
}

func newFakeRuleTable(ids ...string) *fakeRuleTable {
	f := &fakeRuleTable{nextID: 0x10, traps: map[string]string{}}
	for _, id := range ids {
		f.rules = append(f.rules, MikrotikItem{".id": id, "action": "lookup", "disabled": "false", "inactive": "false",
			"table": "main", "comment": "rule " + id})
	}
	return f
}

func (f *fakeRuleTable) index(id string) int {
	return slices.IndexFunc(f.rules, func(r MikrotikItem) bool { return r[".id"] == id })
}

func (f *fakeRuleTable) execute(name string, args, query MikrotikItem) (rows []MikrotikItem, trap string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if name == "print" {
		if len(query) == 0 {
			f.listReads++
			if f.traps[name] != "" {
				return nil, f.traps[name]
			}
		}
		for _, r := range f.rules {
			if id, ok := query[".id"]; !ok || r[".id"] == id {
				rows = append(rows, maps.Clone(r))
			}
		}
		return rows, ""
	}

	f.commands = append(f.commands, fakeRuleCommand{name, maps.Clone(args)})
	if f.traps[name] != "" {
		return nil, f.traps[name]
	}

	const noItem = "no such item"
	switch name {
	case "add":
		rule := MikrotikItem{".id": fmt.Sprintf("*%X", f.nextID), "disabled": "false", "inactive": "false"}
		f.nextID++
		position := len(f.rules)
		if anchor, ok := args["place-before"]; ok {
			if position = f.index(anchor); position < 0 {
				return nil, noItem
			}
		}
		maps.Copy(rule, args)
		delete(rule, "place-before")
		f.rules = slices.Insert(f.rules, position, rule)
		return []MikrotikItem{maps.Clone(rule)}, ""
	case "set":
		i := f.index(args[".id"])
		if i < 0 {
			return nil, noItem
		}
		maps.Copy(f.rules[i], args)
		return []MikrotikItem{maps.Clone(f.rules[i])}, ""
	case "move":
		i := f.index(args["numbers"])
		if i < 0 || f.index(args["destination"]) < 0 {
			return nil, noItem
		}
		rule := f.rules[i]
		f.rules = slices.Delete(f.rules, i, i+1)
		f.rules = slices.Insert(f.rules, f.index(args["destination"]), rule)
		return nil, ""
	default:
		return nil, "no such command"
	}
}

func (f *fakeRuleTable) serveREST(w http.ResponseWriter, req *http.Request) {
	args, query := MikrotikItem{}, MikrotikItem{}
	if req.Method != http.MethodGet {
		if err := json.NewDecoder(req.Body).Decode(&args); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}

	rest, ok := strings.CutPrefix(req.URL.Path, "/rest"+routingRulePath)
	name := strings.TrimPrefix(rest, "/")
	switch {
	case req.Method == http.MethodGet && rest == "":
		name = "print"
		for k, v := range req.URL.Query() {
			query[k] = v[0]
		}
	case req.Method == http.MethodPut && rest == "":
		name = "add"
	case req.Method == http.MethodPatch:
		args[".id"], name = name, "set"
	case req.Method == http.MethodPost && name != "":
	default:
		ok = false
	}
	if !ok {
		http.Error(w, "{}", http.StatusNotFound)
		return
	}

	rows, trap := f.execute(name, args, query)
	w.Header().Set("Content-Type", "application/json")
	switch {
	case trap != "":
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": 400, "message": "Bad Request", "detail": trap})
	case (name == "add" || name == "set") && len(rows) == 1:
		_ = json.NewEncoder(w).Encode(rows[0])
	default:
		_ = json.NewEncoder(w).Encode(append([]MikrotikItem{}, rows...))
	}
}

func (f *fakeRuleTable) serveAPI(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	reader, w := bufio.NewReader(conn), proto.NewWriter(conn)
	send := func(word string, row MikrotikItem) {
		w.BeginSentence()
		w.WriteWord(word)
		for k, v := range row {
			w.WriteWord("=" + k + "=" + v)
		}
		_ = w.EndSentence()
	}

	for {
		words, err := readAPICommandWords(reader)
		if err != nil {
			return
		}
		args, query := MikrotikItem{}, MikrotikItem{}
		for _, word := range words[1:] {
			target := args
			if rest, ok := strings.CutPrefix(word, "?"); ok {
				target, word = query, "="+rest
			}
			k, v, _ := strings.Cut(word[1:], "=")
			target[k] = v
		}
		if words[0] == "/login" {
			send("!done", nil)
			continue
		}

		name, ok := strings.CutPrefix(words[0], routingRulePath+"/")
		if !ok {
			send("!trap", MikrotikItem{"message": "no such command prefix"})
			send("!done", nil)
			continue
		}
		rows, trap := f.execute(name, args, query)
		done := MikrotikItem{}
		switch {
		case trap != "":
			send("!trap", MikrotikItem{"message": trap})
		case name == "add":
			done["ret"] = rows[0][".id"]
		case name == "print":
			for _, row := range rows {
				send("!re", row)
			}
		}
		send("!done", done)
	}
}

func (f *fakeRuleTable) client(t *testing.T, transport string) Client {
	t.Helper()
	if transport == "REST" {
		return newMockRESTClient(t, f.serveREST)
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
			go f.serveAPI(conn)
		}
	}()

	client, err := newApiClient(context.Background(), listener.Addr().String(), "admin", "password", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.pool.expire)
	return client
}

func (f *fakeRuleTable) order() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var ids []string
	for _, r := range f.rules {
		ids = append(ids, r[".id"])
	}
	return ids
}

// takeCommands returns the writes since the last call.
func (f *fakeRuleTable) takeCommands() []fakeRuleCommand {
	f.mu.Lock()
	defer f.mu.Unlock()
	commands := f.commands
	f.commands = nil
	return commands
}

// routingRuleServer drives the resource through the plugin protocol, the way Terraform does.
type routingRuleServer struct {
	t      *testing.T
	server tfprotov5.ProviderServer
	ty     cty.Type
}

const routingRuleType = "routeros_routing_rule"

func newRoutingRuleServer(t *testing.T, table *fakeRuleTable, transport string) *routingRuleServer {
	t.Helper()
	res := ResourceRoutingRule()
	p := &schema.Provider{ResourcesMap: map[string]*schema.Resource{routingRuleType: res}}
	p.SetMeta(table.client(t, transport))
	return &routingRuleServer{t: t, server: schema.NewGRPCProviderServer(p), ty: res.CoreConfigSchema().ImpliedType()}
}

func (s *routingRuleServer) object(attrs map[string]any) cty.Value {
	s.t.Helper()
	values := map[string]cty.Value{}
	for name, ty := range s.ty.AttributeTypes() {
		values[name] = cty.NullVal(ty)
	}
	for name, v := range attrs {
		switch v := v.(type) {
		case string:
			values[name] = cty.StringVal(v)
		case bool:
			values[name] = cty.BoolVal(v)
		default:
			s.t.Fatalf("unsupported value %v for %s", v, name)
		}
	}
	return cty.ObjectVal(values)
}

func (s *routingRuleServer) encode(v cty.Value) *tfprotov5.DynamicValue {
	s.t.Helper()
	b, err := msgpack.Marshal(v, s.ty)
	if err != nil {
		s.t.Fatal(err)
	}
	return &tfprotov5.DynamicValue{MsgPack: b}
}

func (s *routingRuleServer) decode(v *tfprotov5.DynamicValue) cty.Value {
	s.t.Helper()
	res, err := msgpack.Unmarshal(v.MsgPack, s.ty)
	if err != nil {
		s.t.Fatal(err)
	}
	return res
}

func (s *routingRuleServer) check(err error, diags []*tfprotov5.Diagnostic) {
	s.t.Helper()
	if err != nil {
		s.t.Fatal(err)
	}
	if text := routingRuleErrors(diags); text != "" {
		s.t.Fatal(text)
	}
}

func routingRuleErrors(diags []*tfprotov5.Diagnostic) string {
	var lines []string
	for _, d := range diags {
		if d.Severity == tfprotov5.DiagnosticSeverityError {
			lines = append(lines, d.Summary+d.Detail)
		}
	}
	return strings.Join(lines, "\n")
}

func (s *routingRuleServer) upgrade(state map[string]any) cty.Value {
	s.t.Helper()
	b, err := json.Marshal(state)
	if err != nil {
		s.t.Fatal(err)
	}
	resp, err := s.server.UpgradeResourceState(context.Background(), &tfprotov5.UpgradeResourceStateRequest{
		TypeName: routingRuleType, RawState: &tfprotov5.RawState{JSON: b},
	})
	s.check(err, resp.Diagnostics)
	return s.decode(resp.UpgradedState)
}

func (s *routingRuleServer) refresh(state cty.Value) cty.Value {
	s.t.Helper()
	resp, err := s.server.ReadResource(context.Background(), &tfprotov5.ReadResourceRequest{
		TypeName: routingRuleType, CurrentState: s.encode(state),
	})
	s.check(err, resp.Diagnostics)
	return s.decode(resp.NewState)
}

// plan fails the test if the plan replaces an existing rule.
func (s *routingRuleServer) plan(state, config cty.Value) (planned cty.Value, private []byte) {
	s.t.Helper()
	proposed := config.AsValueMap()
	if !state.IsNull() {
		for _, computed := range []string{"id", KeyInactive} {
			proposed[computed] = state.GetAttr(computed)
		}
	}
	resp, err := s.server.PlanResourceChange(context.Background(), &tfprotov5.PlanResourceChangeRequest{
		TypeName: routingRuleType, PriorState: s.encode(state), Config: s.encode(config),
		ProposedNewState: s.encode(cty.ObjectVal(proposed)),
	})
	s.check(err, resp.Diagnostics)
	if !state.IsNull() && len(resp.RequiresReplace) != 0 {
		s.t.Fatalf("the plan replaces the rule because of %v", resp.RequiresReplace)
	}
	return s.decode(resp.PlannedState), resp.PlannedPrivate
}

func (s *routingRuleServer) wantNoDiff(state, config cty.Value) {
	s.t.Helper()
	if planned, _ := s.plan(state, config); !planned.RawEquals(state) {
		s.t.Fatalf("the plan is not empty\nstate:   %#v\nplanned: %#v", state, planned)
	}
}

// apply plans and applies. A test fails if there is nothing to do. It returns the new state and the text of the errors.
func (s *routingRuleServer) apply(state, config cty.Value) (cty.Value, string) {
	s.t.Helper()
	planned, private := s.plan(state, config)
	if planned.RawEquals(state) {
		s.t.Fatal("the plan is empty")
	}
	resp, err := s.server.ApplyResourceChange(context.Background(), &tfprotov5.ApplyResourceChangeRequest{
		TypeName: routingRuleType, PriorState: s.encode(state), PlannedState: s.encode(planned), Config: s.encode(config),
		PlannedPrivate: private,
	})
	if err != nil {
		s.t.Fatal(err)
	}
	return s.decode(resp.NewState), routingRuleErrors(resp.Diagnostics)
}

func (s *routingRuleServer) mustApply(state, config cty.Value) cty.Value {
	s.t.Helper()
	next, errs := s.apply(state, config)
	if errs != "" {
		s.t.Fatal(errs)
	}
	return next
}

func (s *routingRuleServer) wantAttr(state cty.Value, name, want string) {
	s.t.Helper()
	got := ""
	if v := state.GetAttr(name); !v.IsNull() {
		got = v.AsString()
	}
	if got != want {
		s.t.Errorf("%s = %q, want %q", name, got, want)
	}
}

func wantRuleOrder(t *testing.T, table *fakeRuleTable, want ...string) {
	t.Helper()
	if got := table.order(); !slices.Equal(got, want) {
		t.Fatalf("the router has the rules %v, want %v", got, want)
	}
}

// wantRuleCommand checks that the router received exactly this write since the last check.
func wantRuleCommand(t *testing.T, table *fakeRuleTable, name string, args MikrotikItem) {
	t.Helper()
	commands := table.takeCommands()
	if len(commands) != 1 || commands[0].name != name || !maps.Equal(commands[0].args, args) {
		t.Fatalf("the router received %v, want only %s %v", commands, name, args)
	}
}

func wantNoRuleCommand(t *testing.T, table *fakeRuleTable) {
	t.Helper()
	if commands := table.takeCommands(); len(commands) != 0 {
		t.Fatalf("the router received %v, want no writes", commands)
	}
}

func forEachRuleTransport(t *testing.T, test func(t *testing.T, transport string)) {
	t.Helper()
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) { test(t, transport) })
	}
}

// A rule from before place_before existed: the upgrade must not plan anything, and reads and writes stay the same.
func TestRoutingRuleWithoutOrderAttributes(t *testing.T) {
	forEachRuleTransport(t, func(t *testing.T, transport string) {
		table := newFakeRuleTable("*99", "*1")
		s := newRoutingRuleServer(t, table, transport)
		config := s.object(map[string]any{"action": "lookup", "table": "main", "comment": "rule *1"})

		state := s.upgrade(map[string]any{
			"___id___": 1, "___path___": routingRulePath, "id": "*1", "action": "lookup", "table": "main",
			"comment": "rule *1", "disabled": false, "inactive": false, "dst_address": nil, "interface": nil,
			"min_prefix": nil, "routing_mark": nil, "src_address": nil,
		})
		s.wantNoDiff(state, config) // terraform plan -refresh=false
		state = s.refresh(state)
		s.wantNoDiff(state, config)

		state = s.mustApply(state, s.object(map[string]any{"action": "lookup", "table": "main", "comment": "new"}))
		wantRuleCommand(t, table, "set", MikrotikItem{".id": "*1", "action": "lookup", "table": "main", "comment": "new"})
		s.wantAttr(state, "id", "*1")

		created := s.mustApply(cty.NullVal(s.ty), config)
		wantRuleCommand(t, table, "add", MikrotikItem{"action": "lookup", "table": "main", "comment": "rule *1"})
		wantRuleOrder(t, table, "*99", "*1", "*10")
		s.wantNoDiff(s.refresh(created), config)

		if table.listReads != 0 {
			t.Errorf("the whole table was read %d times, want 0", table.listReads)
		}
	})
}

func TestRoutingRulePlaceBeforeCreate(t *testing.T) {
	forEachRuleTransport(t, func(t *testing.T, transport string) {
		for _, enforce := range []bool{false, true} {
			t.Run("enforce_"+strconv.FormatBool(enforce), func(t *testing.T) {
				table := newFakeRuleTable("*1", "*99")
				s := newRoutingRuleServer(t, table, transport)
				attrs := map[string]any{"action": "drop", "comment": "a", "place_before": "*99"}
				if enforce {
					attrs["enforce_order"] = true
				}
				config := s.object(attrs)
				add := MikrotikItem{"action": "drop", "comment": "a", "place-before": "*99"}

				state := s.mustApply(cty.NullVal(s.ty), config)
				wantRuleCommand(t, table, "add", add)
				wantRuleOrder(t, table, "*1", "*10", "*99")
				s.wantAttr(state, "id", "*10")
				s.wantAttr(state, "place_before", "*99")
				state = s.refresh(state)
				s.wantNoDiff(state, config)

				// Someone removes the rule on the router. The new one must not land behind the anchor.
				table.rules = slices.Delete(table.rules, 1, 2)
				state = s.refresh(state)
				if !state.IsNull() {
					t.Fatalf("a removed rule is still in the state: %#v", state)
				}
				state = s.mustApply(state, config)
				wantRuleCommand(t, table, "add", add)
				wantRuleOrder(t, table, "*1", "*11", "*99")
				s.wantNoDiff(s.refresh(state), config)
			})
		}
	})
}

func TestRoutingRuleRejectsBadOrderBeforeCreate(t *testing.T) {
	forEachRuleTransport(t, func(t *testing.T, transport string) {
		for _, tc := range []struct {
			name, listError, wantErr string
			attrs                    map[string]any
		}{
			{"no_anchor", "", "enforce_order requires place_before to be set", map[string]any{"enforce_order": true}},
			{"missing_anchor", "", `anchor rule "*99" not found in /routing/rule`, map[string]any{"place_before": "*99"}},
			{"missing_anchor_enforced", "", `anchor rule "*99" not found in /routing/rule`,
				map[string]any{"place_before": "*99", "enforce_order": true}},
			{"failed_lookup", "lookup failed", "lookup failed", map[string]any{"place_before": "*1"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				table := newFakeRuleTable("*1")
				table.traps["print"] = tc.listError
				s := newRoutingRuleServer(t, table, transport)

				state, errs := s.apply(cty.NullVal(s.ty), s.object(tc.attrs))
				if !strings.Contains(errs, tc.wantErr) {
					t.Errorf("error = %q, want it to contain %q", errs, tc.wantErr)
				}
				if !state.IsNull() {
					t.Errorf("a rejected rule is in the state: %#v", state)
				}
				wantNoRuleCommand(t, table)
			})
		}
	})
}

func TestRoutingRuleEnforceOrderMovesInPlace(t *testing.T) {
	forEachRuleTransport(t, func(t *testing.T, transport string) {
		table := newFakeRuleTable("*1", "*99")
		s := newRoutingRuleServer(t, table, transport)
		attrs := map[string]any{"comment": "rule *1", "place_before": "*99", "enforce_order": true}
		config := s.object(attrs)

		// After an import the state has no place_before. The rule is already in front, so nothing is written.
		state := s.refresh(s.object(map[string]any{"id": "*1"}))
		state = s.mustApply(state, config)
		wantNoRuleCommand(t, table)
		s.wantNoDiff(s.refresh(state), config)

		// Someone moves the anchor to the top.
		slices.Reverse(table.rules)
		state = s.refresh(state)
		s.wantAttr(state, "place_before", "")
		wantNoRuleCommand(t, table)
		state = s.mustApply(state, config)
		wantRuleCommand(t, table, "move", MikrotikItem{"numbers": "*1", "destination": "*99"})
		wantRuleOrder(t, table, "*1", "*99")
		s.wantAttr(state, "id", "*1")
		s.wantAttr(state, "place_before", "*99")
		s.wantNoDiff(s.refresh(state), config)

		// A change of a property never sends the position.
		attrs["comment"] = "new"
		config = s.object(attrs)
		state = s.mustApply(state, config)
		commands := table.takeCommands()
		if len(commands) != 1 || commands[0].name != "set" || commands[0].args["comment"] != "new" {
			t.Fatalf("the router received %v, want one set with the new comment", commands)
		}
		for _, key := range []string{"place-before", "enforce-order"} {
			if v, ok := commands[0].args[key]; ok {
				t.Errorf("the update sent %s=%s", key, v)
			}
		}
		wantRuleOrder(t, table, "*1", "*99")

		// The router refuses the move: the order stays pending, and the next apply repeats it.
		slices.Reverse(table.rules)
		state = s.refresh(state)
		table.traps["move"] = "move refused"
		state, errs := s.apply(state, config)
		if !strings.Contains(errs, "move refused") {
			t.Fatalf("error = %q, want the error of the router", errs)
		}
		s.wantAttr(state, "place_before", "")
		delete(table.traps, "move")
		state = s.mustApply(state, config)
		wantRuleOrder(t, table, "*1", "*99")
		s.wantNoDiff(s.refresh(state), config)
	})
}

// In a chain, a moved rule can pass an earlier one that has no planned change. The plan must stay not empty until the whole
// chain is in order again.
func TestRoutingRuleEnforceOrderRepairsChain(t *testing.T) {
	forEachRuleTransport(t, func(t *testing.T, transport string) {
		table := newFakeRuleTable("*C", "*A", "*B") // someone moved *C to the top
		s := newRoutingRuleServer(t, table, transport)

		// Terraform updates *B first, because *A refers to its ID.
		chain := []string{"*B", "*A"}
		configs, states := map[string]cty.Value{}, map[string]cty.Value{}
		for id, anchor := range map[string]string{"*A": "*B", "*B": "*C"} {
			attrs := map[string]any{"comment": "rule " + id, "place_before": anchor, "enforce_order": true}
			configs[id] = s.object(attrs)
			attrs["id"] = id
			states[id] = s.object(attrs)
		}

		for applies := 0; ; applies++ {
			var pending []string
			for _, id := range chain {
				states[id] = s.refresh(states[id])
				if planned, _ := s.plan(states[id], configs[id]); !planned.RawEquals(states[id]) {
					pending = append(pending, id)
				}
			}
			t.Logf("after %d applies: rules %v, planned %v", applies, table.order(), pending)
			if len(pending) == 0 {
				break
			}
			if applies == len(chain) {
				t.Fatalf("the plan is not empty after %d applies: %v, rules %v", applies, pending, table.order())
			}
			for _, id := range pending {
				states[id] = s.mustApply(states[id], configs[id])
			}
		}
		wantRuleOrder(t, table, "*A", "*B", "*C")
	})
}

// Without enforce_order, the order is checked only when place_before itself changes.
func TestRoutingRulePlaceBeforeWithoutEnforceOrder(t *testing.T) {
	forEachRuleTransport(t, func(t *testing.T, transport string) {
		table := newFakeRuleTable("*88", "*99", "*1")
		s := newRoutingRuleServer(t, table, transport)
		attrs := map[string]any{"comment": "rule *1", "place_before": "*88"}

		state := s.refresh(s.object(map[string]any{"id": "*1", "place_before": "*88"}))
		s.wantNoDiff(state, s.object(attrs))
		if table.listReads != 0 {
			t.Errorf("the whole table was read %d times, want 0", table.listReads)
		}

		attrs["place_before"] = "*99"
		state = s.mustApply(state, s.object(attrs))
		wantRuleCommand(t, table, "move", MikrotikItem{"numbers": "*1", "destination": "*99"})
		wantRuleOrder(t, table, "*88", "*1", "*99")
		s.wantAttr(state, "id", "*1")
		s.wantNoDiff(s.refresh(state), s.object(attrs))
	})
}

func TestRoutingRuleRejectsBadOrderBeforeUpdate(t *testing.T) {
	forEachRuleTransport(t, func(t *testing.T, transport string) {
		for _, tc := range []struct {
			name, oldAnchor, anchor, missing, listError, wantErr string
			optOut                                               bool
		}{
			{name: "missing_anchor", oldAnchor: "*99", anchor: "*99", missing: "*99",
				wantErr: `anchor rule "*99" not found in /routing/rule`},
			{name: "missing_new_anchor_not_enforced", oldAnchor: "*88", anchor: "*77", optOut: true,
				wantErr: `anchor rule "*77" not found in /routing/rule`},
			{name: "missing_rule", oldAnchor: "*99", anchor: "*99", missing: "*1",
				wantErr: `managed rule "*1" not found in /routing/rule`},
			{name: "self_reference", oldAnchor: "*99", anchor: "*1", wantErr: `rule "*1" cannot use itself`},
			{name: "failed_lookup", oldAnchor: "*99", anchor: "*99", listError: "lookup failed", wantErr: "lookup failed"},
			{name: "no_anchor", oldAnchor: "*99", wantErr: "enforce_order requires place_before to be set"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				table := newFakeRuleTable("*99", "*1", "*88")
				s := newRoutingRuleServer(t, table, transport)
				state := s.object(map[string]any{
					"id": "*1", "comment": "old", "place_before": tc.oldAnchor, "enforce_order": !tc.optOut,
				})
				attrs := map[string]any{"comment": "new", "enforce_order": !tc.optOut}
				if tc.anchor != "" {
					attrs["place_before"] = tc.anchor
				}
				if tc.missing != "" {
					i := table.index(tc.missing)
					table.rules = slices.Delete(table.rules, i, i+1)
				}
				table.traps["print"] = tc.listError

				after, errs := s.apply(state, s.object(attrs))
				if !strings.Contains(errs, tc.wantErr) {
					t.Errorf("error = %q, want it to contain %q", errs, tc.wantErr)
				}
				wantNoRuleCommand(t, table)
				s.wantAttr(after, "id", "*1")
				s.wantAttr(after, "comment", "old")
				s.wantAttr(after, "place_before", tc.oldAnchor)
			})
		}
	})
}

const (
	testRoutingRuleAnchor   = "routeros_routing_rule.anchor"
	testRoutingRulePlaced   = "routeros_routing_rule.placed"
	testRoutingRuleEnforced = "routeros_routing_rule.enforced"
)

// checkRoutingRuleOrder fails unless the router returns the rule before the anchor.
func checkRoutingRuleOrder(client Client, ruleID, anchorID string) error {
	rules, err := ReadItems(nil, routingRulePath, client)
	if err != nil {
		return err
	}
	ruleIdx, anchorIdx := findFirewallRuleAndAnchorIndex(*rules, ruleID, anchorID)
	if ruleIdx < 0 || anchorIdx < 0 || ruleIdx >= anchorIdx {
		return fmt.Errorf("the rule %s is not in front of %s: %v", ruleID, anchorID, *rules)
	}
	return nil
}

func TestAccRoutingRule_order(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			var anchorID, enforcedID string
			client := func() Client { return testAccProvider.Meta().(Client) }
			inFront := func(*terraform.State) error { return checkRoutingRuleOrder(client(), enforcedID, anchorID) }
			planned := func(action plancheck.ResourceActionType) resource.ConfigPlanChecks {
				return resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(testRoutingRuleEnforced, action)},
				}
			}

			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy(routingRulePath, routingRuleType),
				Steps: []resource.TestStep{
					{
						// The anchor exists first, so only place-before can put the other two in front of it.
						Config: testAccRoutingRuleOrderConfig("first"),
						Check: func(s *terraform.State) error {
							rules := s.RootModule().Resources
							anchorID, enforcedID = rules[testRoutingRuleAnchor].Primary.ID, rules[testRoutingRuleEnforced].Primary.ID
							if err := checkRoutingRuleOrder(client(), rules[testRoutingRulePlaced].Primary.ID, anchorID); err != nil {
								return err
							}
							return inFront(s)
						},
					},
					{
						// Someone moves the anchor in front of the rule. The plan must show it, and the apply must move the rule.
						PreConfig: func() {
							path := routingRulePath
							if client().GetTransport() == TransportREST {
								path += "/move"
							}
							item := MikrotikItem{"numbers": anchorID, "destination": enforcedID}
							if err := client().SendRequest(crudMove, &URL{Path: path}, item, nil); err != nil {
								t.Fatalf("move the anchor: %v", err)
							}
							if err := checkRoutingRuleOrder(client(), anchorID, enforcedID); err != nil {
								t.Fatalf("the move does not show in the order that the router returns: %v", err)
							}
						},
						Config:           testAccRoutingRuleOrderConfig("first"),
						ConfigPlanChecks: planned(plancheck.ResourceActionUpdate),
						Check: resource.ComposeTestCheckFunc(
							resource.TestCheckResourceAttrPtr(testRoutingRuleEnforced, "id", &enforcedID), inFront,
						),
					},
					{
						// A change of a property keeps the rule and its place.
						Config:           testAccRoutingRuleOrderConfig("second"),
						ConfigPlanChecks: planned(plancheck.ResourceActionUpdate),
						Check: resource.ComposeTestCheckFunc(
							resource.TestCheckResourceAttr(testRoutingRuleEnforced, "comment", "tf-acc-order-second"),
							resource.TestCheckResourceAttrPtr(testRoutingRuleEnforced, "id", &enforcedID), inFront,
						),
					},
					{
						// A rule that someone removed must come back in front of the anchor.
						PreConfig: func() {
							if err := DeleteItem(&ItemId{Id, enforcedID}, routingRulePath, client()); err != nil {
								t.Fatalf("remove the rule: %v", err)
							}
						},
						Config:           testAccRoutingRuleOrderConfig("second"),
						ConfigPlanChecks: planned(plancheck.ResourceActionCreate),
						Check: func(s *terraform.State) error {
							enforcedID = s.RootModule().Resources[testRoutingRuleEnforced].Primary.ID
							return inFront(s)
						},
					},
				},
			})
		})
	}
}

// The rules are disabled and match only documentation addresses, so they never change how the router forwards.
func testAccRoutingRuleOrderConfig(comment string) string {
	return fmt.Sprintf(`%v
resource "routeros_routing_rule" "anchor" {
  dst_address = "198.51.100.0/24"
  action      = "lookup"
  table       = "main"
  disabled    = true
  comment     = "tf-acc-order-anchor"
}

resource "routeros_routing_rule" "placed" {
  dst_address  = "198.51.100.128/26"
  action       = "lookup"
  table        = "main"
  disabled     = true
  comment      = "tf-acc-order-placed"
  place_before = routeros_routing_rule.anchor.id
}

resource "routeros_routing_rule" "enforced" {
  dst_address   = "198.51.100.0/26"
  action        = "lookup"
  table         = "main"
  disabled      = true
  comment       = "tf-acc-order-%v"
  place_before  = routeros_routing_rule.anchor.id
  enforce_order = true
}
`, providerConfig, comment)
}
