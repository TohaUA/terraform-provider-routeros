package routeros

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/go-routeros/routeros/v3/proto"
	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/go-cty/cty/msgpack"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// unsetRouter keeps the rows of one menu and answers REST and the native API from them. It listens on a random port of
// the loopback interface only.
type unsetRouter struct {
	mu     sync.Mutex
	rows   map[string]MikrotikItem
	always MikrotikItem // what every row prints although nobody configured it
	sets   []MikrotikItem
	reject bool // the next changes fail
	lost   bool // the next changes are made, but the answer is an error
	// printsAlways answers a command such as monitor with the rows.
	printsAlways bool
	asked        []string // then: the commands with their filters
	// hook runs before every command and can change the rows. If it returns true, it has executed the command, with an
	// error if trap is not empty. The trap connectionLost ends the connection without a reply, and so does serverError, which
	// is a status 502 with REST.
	hook func(command string, args map[string]string) (trap string, done bool)

	entered, release chan struct{} // if set, a `set` announces itself and waits
}

const connectionLost, serverError = "connection lost", "server error"

func (r *unsetRouter) execute(command string, args, query map[string]string) (rows []MikrotikItem, trap string) {
	if command == "set" && r.entered != nil {
		r.entered <- struct{}{}
		<-r.release
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	apply := func(row MikrotikItem) {
		for name, value := range args {
			unset, isUnset := strings.CutPrefix(name, "!")
			switch {
			case isUnset:
				delete(row, unset)
			case name == "preamble-puncturing" || name == "add-default-route": // an enum, which RouterOS prints as it is
				row[name] = value
			case value == "yes":
				row[name] = "true"
			case value == "no":
				row[name] = "false"
			default:
				row[name] = value
			}
		}
	}

	if r.hook != nil {
		if trap, done := r.hook(command, args); done {
			return nil, trap
		}
	}

	if r.printsAlways {
		request := command
		for _, name := range slices.Sorted(maps.Keys(query)) {
			request += " " + name + "=" + query[name]
		}
		r.asked = append(r.asked, request)
		command = "print"
	}
	switch command {
	case "remove":
		delete(r.rows, args[".id"])
		return nil, ""
	case "print":
		for _, id := range slices.Sorted(maps.Keys(r.rows)) {
			row, printed := r.rows[id], maps.Clone(r.always)
			if printed == nil {
				printed = MikrotikItem{}
			}
			maps.Copy(printed, row)
			matches := true
			for name, value := range query {
				matches = matches && printed[name] == value
			}
			if matches {
				rows = append(rows, printed)
			}
		}
		return rows, ""
	case "add":
		id := fmt.Sprintf("*%d", len(r.rows)+1)
		row := MikrotikItem{}
		apply(row)
		row[".id"] = id
		r.rows[id] = row
		return []MikrotikItem{row}, ""
	case "set":
		if r.reject {
			return nil, "failure: rejected by the test"
		}
		r.sets = append(r.sets, maps.Clone(MikrotikItem(args)))
		row := r.rows[args[".id"]]
		if row == nil { // a menu without entries, or the only entry
			row = r.rows["*1"]
		}
		apply(row)
		if r.lost {
			return nil, "failure: the reply got lost"
		}
		return nil, ""
	}
	if command == "remove" {
		delete(r.rows, strings.TrimPrefix(args[".id"], ".id="))
		return nil, ""
	}
	return nil, "no such command"
}

func (r *unsetRouter) serveREST(w http.ResponseWriter, req *http.Request) {
	args, query := map[string]string{}, map[string]string{}
	for name, values := range req.URL.Query() {
		query[name] = values[0]
	}
	if req.Method != http.MethodGet {
		_ = json.NewDecoder(req.Body).Decode(&args)
	}
	command := map[string]string{http.MethodGet: "print", http.MethodPut: "add", http.MethodPatch: "set", http.MethodDelete: "remove"}[req.Method]
	last, _ := url.PathUnescape(req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:])
	switch {
	case command == "set" || command == "remove":
		args[".id"] = last
	case req.Method == http.MethodPost:
		command = last
	}

	rows, trap := r.execute(command, args, query)
	if trap == connectionLost {
		panic(http.ErrAbortHandler)
	}
	if trap == serverError {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	if (command == "add" || command == "set") && trap == "" {
		// REST answers a change with the whole row.
		if command == "add" {
			args[".id"] = rows[0][".id"]
		}
		rows, _ = r.execute("print", nil, map[string]string{".id": args[".id"]})
	}
	if trap != "" {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": http.StatusBadRequest, "message": "Bad Request", "detail": trap})
		return
	}
	if rows == nil {
		rows = []MikrotikItem{}
	}
	_ = json.NewEncoder(w).Encode(rows)
}

func (r *unsetRouter) serveAPI(conn net.Conn) {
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
		args, query := map[string]string{}, map[string]string{}
		for _, word := range words[1:] {
			target := args
			if rest, ok := strings.CutPrefix(word, "?"); ok {
				target, word = query, "="+strings.TrimPrefix(rest, "=")
			}
			name, value, _ := strings.Cut(word[1:], "=")
			target[name] = value
		}
		if words[0] == "/login" {
			send("!done", nil)
			continue
		}

		command := words[0][strings.LastIndex(words[0], "/")+1:]
		rows, trap := r.execute(command, args, query)
		switch {
		case trap == connectionLost, trap == serverError:
			return
		case trap != "":
			send("!trap", MikrotikItem{"message": trap})
			send("!done", nil)
		case command == "add":
			send("!done", MikrotikItem{"ret": rows[0][".id"]})
		default:
			for _, row := range rows {
				send("!re", row)
			}
			send("!done", nil)
		}
	}
}

func (r *unsetRouter) client(t *testing.T, transport string) Client {
	t.Helper()

	if transport == "REST" {
		return newMockRESTClient(t, r.serveREST)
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

	client, err := newApiClient(context.Background(), listener.Addr().String(), "admin", "", false)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// hand is somebody who changes the only row at the console.
func (r *unsetRouter) hand(values MikrotikItem) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for name, value := range values {
		if unset, ok := strings.CutPrefix(name, "!"); ok {
			delete(r.rows["*1"], unset)
			continue
		}
		r.rows["*1"][name] = value
	}
}

func (r *unsetRouter) row() MikrotikItem {
	r.mu.Lock()
	defer r.mu.Unlock()
	return maps.Clone(r.rows["*1"])
}

// lastSet returns the arguments of the last `set`, and the names of the properties it unset.
func (r *unsetRouter) lastSet(t *testing.T) (args MikrotikItem, unset []string) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.sets) == 0 {
		t.Fatal("the router got no set command")
	}
	args = r.sets[len(r.sets)-1]
	for name := range args {
		if name, ok := strings.CutPrefix(name, "!"); ok {
			unset = append(unset, name)
		}
	}
	slices.Sort(unset)
	return args, unset
}

func (r *unsetRouter) setCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.sets)
}

// unsetCore is the part of Terraform that keeps the state of one resource and its private data, and calls the provider.
type unsetCore struct {
	t        *testing.T
	server   *routerServer
	router   *unsetRouter
	typeName string
	resource *schema.Resource
	block    cty.Type
	schema   *tfprotov6.SchemaBlock // see announced

	state         cty.Value
	private       []byte
	ignoreChanges []string // attributes, as in the lifecycle block
}

type unsetConfig map[string]cty.Value

func newUnsetCore(t *testing.T, transport, typeName string, router *unsetRouter) *unsetCore {
	t.Helper()

	if router.rows == nil {
		router.rows = map[string]MikrotikItem{}
	}
	p := Provider()
	p.SetMeta(router.client(t, transport))
	r := p.ResourcesMap[typeName]
	block := r.ImpliedType()

	return &unsetCore{
		t: t, server: testRouterServer(t, p), router: router,
		typeName: typeName, resource: r, block: block, state: cty.NullVal(block),
	}
}

func testRouterServer(t *testing.T, p *schema.Provider) *routerServer {
	t.Helper()
	for name, r := range p.ResourcesMap {
		p.ResourcesMap[name] = reportsPlanOrRouter(r)
	}
	return newRouterServer(p)
}

// announced returns the schema that Terraform gets, from the library that serves the resource.
func (c *unsetCore) announced() *tfprotov6.SchemaBlock {
	c.t.Helper()
	if c.schema != nil {
		return c.schema
	}
	resp, err := c.server.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		c.t.Fatal(err)
	}
	c.schema = resp.ResourceSchemas[c.typeName].Block
	return c.schema
}

func (c *unsetCore) pack(value cty.Value) *tfprotov6.DynamicValue {
	c.t.Helper()
	packed, err := msgpack.Marshal(value, c.block)
	if err != nil {
		c.t.Fatal(err)
	}
	return &tfprotov6.DynamicValue{MsgPack: packed}
}

func (c *unsetCore) unpack(value *tfprotov6.DynamicValue) cty.Value {
	c.t.Helper()
	unpacked, err := msgpack.Unmarshal(value.MsgPack, c.block)
	if err != nil {
		c.t.Fatal(err)
	}
	return unpacked
}

func (c *unsetCore) object(config unsetConfig) cty.Value {
	values := map[string]cty.Value{}
	for name, attrType := range c.block.AttributeTypes() {
		values[name] = cty.NullVal(attrType)
	}
	maps.Copy(values, config)
	return cty.ObjectVal(values)
}

func unsetErrors(diags []*tfprotov6.Diagnostic) error {
	for _, d := range diags {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			return fmt.Errorf("%s: %s", d.Summary, d.Detail)
		}
	}
	return nil
}

func (c *unsetCore) read() {
	c.t.Helper()
	resp, err := c.server.ReadResource(context.Background(), &tfprotov6.ReadResourceRequest{
		TypeName: c.typeName, CurrentState: c.pack(c.state), Private: c.private,
	})
	if err == nil {
		err = unsetErrors(resp.Diagnostics)
	}
	if err != nil {
		c.t.Fatalf("read: %v", err)
	}
	c.state, c.private = c.unpack(resp.NewState), resp.Private
}

func (c *unsetCore) planRequest(config unsetConfig) *tfprotov6.PlanResourceChangeRequest {
	c.t.Helper()
	configured := c.object(config).AsValueMap()
	if !c.state.IsNull() {
		// Terraform plans with the configuration that ignore_changes leaves, and applies the real one.
		for _, name := range c.ignoreChanges {
			configured[name] = c.state.GetAttr(name)
		}
	}
	proposed := maps.Clone(configured)
	for _, attr := range c.announced().Attributes {
		if attr.Computed && proposed[attr.Name].IsNull() && !c.state.IsNull() {
			proposed[attr.Name] = c.state.GetAttr(attr.Name)
		}
	}
	return &tfprotov6.PlanResourceChangeRequest{
		TypeName: c.typeName, PriorState: c.pack(c.state), PriorPrivate: c.private,
		Config: c.pack(cty.ObjectVal(configured)), ProposedNewState: c.pack(cty.ObjectVal(proposed)),
	}
}

// plan returns the planned state. A plan without changes returns the state itself.
func (c *unsetCore) plan(config unsetConfig) (cty.Value, []byte) {
	c.t.Helper()
	req := c.planRequest(config)
	resp, err := c.server.PlanResourceChange(context.Background(), req)
	if err == nil {
		err = unsetErrors(resp.Diagnostics)
	}
	if err != nil {
		c.t.Fatalf("plan: %v", err)
	}
	if !resp.UnsafeToUseLegacyTypeSystem { //nolint:staticcheck // SDKv2 sets it
		for _, refused := range refusedPlan(c.announced(), c.state, c.unpack(req.Config), c.unpack(resp.PlannedState)) {
			c.t.Errorf("Terraform refuses the plan: %s", refused)
		}
	}
	return c.unpack(resp.PlannedState), resp.PlannedPrivate
}

// tryApply is `terraform apply`: it reads, plans, and changes the resource if the plan is not empty.
func (c *unsetCore) tryApply(config unsetConfig) (changed bool, err error) {
	c.t.Helper()
	if !c.state.IsNull() {
		c.read()
	}
	planned, private := c.plan(config)
	if planned.RawEquals(c.state) {
		return false, nil
	}
	resp, err := c.server.ApplyResourceChange(context.Background(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName: c.typeName, PriorState: c.pack(c.state), PlannedState: c.pack(planned), PlannedPrivate: private,
		Config: c.pack(c.object(config)),
	})
	if err != nil {
		c.t.Fatalf("apply: %v", err)
	}
	c.state, c.private = c.unpack(resp.NewState), resp.Private
	if err = unsetErrors(resp.Diagnostics); err == nil && !resp.UnsafeToUseLegacyTypeSystem { //nolint:staticcheck // SDKv2 sets it
		for _, refused := range refusedResult(c.typeName, planned, c.state) {
			c.t.Errorf("Terraform refuses the result: %s", refused)
		}
	}
	return true, err
}

func (c *unsetCore) apply(config unsetConfig) {
	c.t.Helper()
	changed, err := c.tryApply(config)
	if err != nil {
		c.t.Fatalf("apply: %v", err)
	}
	if !changed {
		c.t.Fatal("the plan is empty")
	}
}

func (c *unsetCore) wantNoChange(config unsetConfig) {
	c.t.Helper()
	sets := c.router.setCount()
	if changed, err := c.tryApply(config); changed || err != nil {
		c.t.Errorf("the plan is not empty (error %v): %#v", err, c.state)
	}
	if c.router.setCount() != sets {
		c.t.Error("the router got a set command")
	}
}

// wantUnset checks that the last set unset exactly these properties, and that it did not send their old values.
func (c *unsetCore) wantUnset(want ...string) {
	c.t.Helper()
	args, unset := c.router.lastSet(c.t)
	slices.Sort(want)
	if !slices.Equal(unset, want) {
		c.t.Errorf("unset %v, want %v", unset, want)
	}
	for _, name := range want {
		if value, ok := args[name]; ok {
			c.t.Errorf("the update also sent %s=%q", name, value)
		}
		if value, ok := c.router.row()[name]; ok {
			c.t.Errorf("the router still has %s=%q", name, value)
		}
	}
}

func stringMap(values map[string]string) cty.Value {
	elements := map[string]cty.Value{}
	for name, value := range values {
		elements[name] = cty.StringVal(value)
	}
	if len(elements) == 0 {
		return cty.MapValEmpty(cty.String)
	}
	return cty.MapVal(elements)
}

// forEachUnsetTransport runs the test with both libraries, whichever serves the resource in a release.
func forEachUnsetTransport(t *testing.T, typeName string, test func(t *testing.T, core *unsetCore)) {
	t.Helper()
	for _, transport := range testNames {
		for library, framework := range map[string]bool{"SDK": false, "Framework": true} {
			t.Run(transport+"/"+library, func(t *testing.T) {
				// RouterOS prints this one for every configuration profile and interface.
				router := &unsetRouter{always: MikrotikItem{"security.connect-priority": "0"}}
				if !strings.HasSuffix(typeName, "_configuration") && typeName != "routeros_wifi" {
					router.always = nil
				}
				core := newUnsetCore(t, transport, typeName, router)
				core.server = serverOf(t, core.server.provider, framework)
				test(t, core)
			})
		}
	}
}

// The example of the issue: an inline value stays on the router and wins over the profile beside it.
func TestUnsetRemovedInlineKey(t *testing.T) {
	forEachUnsetTransport(t, "routeros_wifi_configuration", func(t *testing.T, core *unsetCore) {
		config := func(channel map[string]string) unsetConfig {
			return unsetConfig{"name": cty.StringVal("example"), "channel": stringMap(channel)}
		}
		core.apply(config(map[string]string{"config": "ch1", "frequency": "2412", "reselect_interval": "1h"}))
		core.wantNoChange(config(map[string]string{"config": "ch1", "frequency": "2412", "reselect_interval": "1h"}))
		core.router.hand(MikrotikItem{"channel.width": "20mhz"})

		without := config(map[string]string{"config": "ch1", "reselect_interval": "1h"})
		core.apply(without)

		core.wantUnset("channel.frequency")
		if row := core.router.row(); row["channel"] != "ch1" || row["channel.reselect-interval"] != "1h" || row["channel.width"] != "20mhz" {
			t.Errorf("the other values changed: %v", row)
		}
		core.read() // in an apply, only SDKv2 can add what the router has to a configured map
		if want := stringMap(map[string]string{"config": "ch1", "reselect_interval": "1h", "width": "20mhz"}); !core.state.GetAttr("channel").RawEquals(want) {
			t.Errorf("channel = %#v", core.state.GetAttr("channel"))
		}
		core.wantNoChange(without)
	})
}

// A map can go away in four ways, and with the map goes the reference to the profile, which is called `channel` alone.
func TestUnsetRemovedMap(t *testing.T) {
	name, country := cty.StringVal("example"), cty.StringVal("Latvia")
	null := cty.NullVal(cty.Map(cty.String))
	for _, tc := range []struct {
		name    string
		channel cty.Value
		empty   cty.Value // channel after the update, when the router has no other key
	}{
		{"null", null, null},
		{"empty", stringMap(nil), cty.MapValEmpty(cty.String)},
		{"null elements", cty.MapVal(map[string]cty.Value{"config": cty.NullVal(cty.String), "frequency": cty.NullVal(cty.String)}), cty.NilVal},
	} {
		for _, byHand := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/by hand %v", tc.name, byHand), func(t *testing.T) {
				forEachUnsetTransport(t, "routeros_wifi_configuration", func(t *testing.T, core *unsetCore) {
					core.apply(unsetConfig{"name": name, "country": country, "channel": stringMap(map[string]string{"config": "ch1", "frequency": "2412"})})
					if byHand {
						core.router.hand(MikrotikItem{"channel.width": "20mhz"})
					}
					config := unsetConfig{"name": name, "country": country, "channel": tc.channel}
					core.apply(config)

					core.wantUnset("channel", "channel.frequency")
					want := tc.empty
					if byHand {
						want = stringMap(map[string]string{"width": "20mhz"})
						core.read()
					}
					if got := core.state.GetAttr("channel"); want != cty.NilVal && !got.RawEquals(want) {
						t.Errorf("channel = %#v, want %#v", got, want)
					}
					if row := core.router.row(); row["country"] != "Latvia" || byHand && row["channel.width"] != "20mhz" {
						t.Errorf("the other values changed: %v", row)
					}
					core.wantNoChange(config)
				})
			})
		}
	}
}

// Every attribute of every menu: a scalar, a list, a set and a map, suppressed or not, and false, which the SDK never
// plans to remove.
func TestUnsetRemovedEveryAttribute(t *testing.T) {
	for typeName, r := range Provider().ResourcesMap {
		path := r.Schema[MetaResourcePath].Default.(string)
		if unsetOnRemoval[path] == nil {
			continue
		}
		for _, boolean := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%v", typeName, boolean), func(t *testing.T) {
				forEachUnsetTransport(t, typeName, func(t *testing.T, core *unsetCore) {
					base := unsetConfig{"name": cty.StringVal("example")}
					switch path {
					case "/ipv6/firewall/mangle", "/ipv6/firewall/nat":
						base = unsetConfig{"chain": cty.StringVal("example"), "action": cty.StringVal("accept")}
					case "/tool/netwatch":
						base["host"] = cty.StringVal("192.0.2.1")
					case "/interface/ethernet", "/interface/ethernet/pon":
						base = maps.Clone(onuResources[typeName])
						core.router.rows["*1"] = MikrotikItem{".id": "*1", "name": "ether1", "default-name": "ether1"}
					case "/interface/wifi/access-list", "/interface/wifi/network":
						base = unsetConfig{"comment": cty.StringVal("example")}
					case "/interface/wifi/radio/settings":
						base = unsetConfig{"wifi_band": cty.StringVal("5GHz")}
						core.router.rows["*1"] = MikrotikItem{}
					}
					config := maps.Clone(base)
					var wires []string
					for _, name := range unsetOnRemoval[path] {
						wire := wireName(core.resource.Schema, name)
						wires = append(wires, wire)
						switch f := core.resource.Schema[name]; f.Type {
						case schema.TypeString:
							config[name] = cty.StringVal("1h")
						case schema.TypeInt:
							config[name] = cty.NumberIntVal(7)
						case schema.TypeBool:
							config[name] = cty.BoolVal(boolean)
						case schema.TypeList:
							config[name] = cty.ListVal([]cty.Value{cty.StringVal("2412"), cty.StringVal("2437")})
						case schema.TypeSet:
							config[name] = cty.SetVal([]cty.Value{cty.NumberIntVal(1), cty.NumberIntVal(2)})
							if name == "days" {
								config[name] = cty.SetVal([]cty.Value{cty.StringVal("mon"), cty.StringVal("sun")})
							}
						case schema.TypeMap:
							config[name] = stringMap(map[string]string{"config": "profile", "some_key": "value"})
							wires = append(wires, wire+".some-key")
						default:
							t.Fatalf("%s: no value for the type %v", name, f.Type)
						}
					}
					core.apply(config)
					core.wantNoChange(config)

					without := maps.Clone(base)
					core.apply(without)
					core.wantUnset(wires...)
					core.wantNoChange(without)

					// During an apply the SDK brings back a value whose removal the suppression hides.
					switch path {
					case "/interface/wifi/radio/settings":
						without["wifi_band"] = cty.StringVal("2.4GHz")
					case "/interface/ethernet/pon":
						without["disabled"] = cty.True
					default:
						without["comment"] = cty.StringVal("changed")
					}
					core.apply(without)
					args, unset := core.router.lastSet(t)
					if len(unset) != 0 {
						t.Errorf("an unrelated update unset %v", unset)
					}
					for _, wire := range wires {
						if value, ok := args[wire]; ok {
							t.Errorf("an unrelated update sent %s=%q", wire, value)
						}
					}
				})
			})
		}
	}
}

// The point of the suppression: nobody has to repeat in the configuration what was set on the router.
func TestUnsetRemovedLeavesRouterValues(t *testing.T) {
	forEachUnsetTransport(t, "routeros_wifi_configuration", func(t *testing.T, core *unsetCore) {
		config := unsetConfig{"name": cty.StringVal("example"), "channel": stringMap(map[string]string{"config": "ch1"})}
		core.apply(config)
		byHand := MikrotikItem{
			"channel.width": "20mhz", "datapath.vlan-id": "7", "security": "sec1", // map keys
			"beacon-interval": "200ms", "hw-protection-mode": "rts-cts", "max-clients": "5", "station-roaming": "true", // suppressed
			"antenna-gain": "0", "hide-ssid": "false", // not suppressed, but the SDK takes them for unset
		}
		core.router.hand(byHand)
		core.wantNoChange(config)

		check := func(step string) {
			t.Helper()
			if _, unset := core.router.lastSet(t); len(unset) != 0 {
				t.Errorf("%s: unset %v", step, unset)
			}
			for name, value := range byHand {
				if got := core.router.row()[name]; got != value {
					t.Errorf("%s: %s = %q, want %q", step, name, got, value)
				}
			}
		}
		config["comment"] = cty.StringVal("changed")
		core.apply(config)
		check("another attribute changed")
		config["channel"] = stringMap(map[string]string{"config": "ch2"})
		core.apply(config)
		check("another key changed")

		// With and without a record: these maps have elements, but none from the configuration.
		config["datapath"], config["security"] = stringMap(nil), stringMap(nil)
		core.wantNoChange(config)
		core.private = nil
		core.wantNoChange(config)
		config["comment"] = cty.StringVal("changed again")
		core.apply(config)
		check("the maps are empty in the configuration")
	})
}

// State from before this feature has no record. Its plan is the one of the SDK: no surprise after an upgrade, at the price that a
// hidden removal stays hidden until one apply has changed the resource.
func TestUnsetRemovedStateWithoutRecord(t *testing.T) {
	name := cty.StringVal("example")
	configured := unsetConfig{"name": name, "country": cty.StringVal("Latvia"), "beacon_interval": cty.StringVal("100ms"),
		"channel": stringMap(map[string]string{"config": "ch1", "frequency": "2412"})}
	for privateName, private := range map[string][]byte{
		"none": nil, "null": []byte("null"), "empty": []byte("{}"), "of the SDK": []byte(`{"schema_version":"0"}`),
		"empty record": []byte(`{"routeros_configured":[]}`), "no list": []byte(`{"routeros_configured":"country"}`),
	} {
		t.Run(privateName, func(t *testing.T) {
			forEachUnsetTransport(t, "routeros_wifi_configuration", func(t *testing.T, core *unsetCore) {
				core.apply(configured)
				core.router.hand(MikrotikItem{"channel.width": "20mhz"})
				core.private = private
				core.wantNoChange(configured)

				without := unsetConfig{"name": name, "channel": stringMap(map[string]string{"config": "ch1"})}
				req := core.planRequest(without)
				got, err := core.server.PlanResourceChange(context.Background(), req)
				if err != nil {
					t.Fatal(err)
				}
				want, err := core.server.fullProviderServer.PlanResourceChange(context.Background(), req)
				if err != nil {
					t.Fatal(err)
				}
				if gotPlan, wantPlan := core.unpack(got.PlannedState), core.unpack(want.PlannedState); !gotPlan.RawEquals(wantPlan) {
					t.Errorf("the plan differs from the one without the record: %v", refusedResult("", wantPlan, gotPlan))
				}
				got.PlannedState, want.PlannedState = nil, nil // the Framework writes a map in any order
				if !reflect.DeepEqual(got, want) {
					t.Errorf("the plan is %+v, without the record %+v", got, want)
				}

				// country has no suppression, so this removal was always planned. It used to send an empty value.
				core.apply(without)
				core.wantUnset("country")
				if row := core.router.row(); row["channel.frequency"] != "2412" || row["beacon-interval"] != "100ms" {
					t.Errorf("a value changed that the plan did not show: %v", row)
				}

				// The key has to come back for one apply that changes something. After that its removal is planned.
				without["comment"], without["channel"] = cty.StringVal("changed"), configured["channel"]
				core.apply(without)
				without["channel"] = stringMap(map[string]string{"config": "ch1"})
				core.apply(without)
				core.wantUnset("channel.frequency")
			})
		})
	}
}

func TestUnsetRemovedUnknownValues(t *testing.T) {
	config := func(channel cty.Value) unsetConfig {
		return unsetConfig{"name": cty.StringVal("example"), "channel": channel}
	}
	unknown := cty.UnknownVal(cty.String)

	for _, tc := range []struct {
		name      string
		planned   cty.Value
		applied   cty.Value
		wantUnset string
		wantRow   MikrotikItem
	}{
		{
			name:      "another key is removed",
			planned:   cty.MapVal(map[string]cty.Value{"config": cty.StringVal("ch1"), "frequency": unknown}),
			applied:   stringMap(map[string]string{"config": "ch1", "frequency": "2437"}),
			wantUnset: "channel.band",
			wantRow:   MikrotikItem{"channel": "ch1", "channel.frequency": "2437", "channel.width": "20mhz"},
		},
		{
			name:    "the unknown value is null in the end",
			planned: cty.MapVal(map[string]cty.Value{"config": cty.StringVal("ch1"), "frequency": unknown, "band": cty.StringVal("2ghz-n")}),
			applied: cty.MapVal(map[string]cty.Value{
				"config": cty.StringVal("ch1"), "frequency": cty.NullVal(cty.String), "band": cty.StringVal("2ghz-n"),
			}),
			wantUnset: "channel.frequency",
			wantRow:   MikrotikItem{"channel": "ch1", "channel.band": "2ghz-n", "channel.width": "20mhz"},
		},
		{
			name:      "the whole map is unknown",
			planned:   cty.UnknownVal(cty.Map(cty.String)),
			applied:   stringMap(map[string]string{"config": "ch2", "band": "2ghz-ax"}),
			wantUnset: "channel.frequency",
			wantRow:   MikrotikItem{"channel": "ch2", "channel.band": "2ghz-ax", "channel.width": "20mhz"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			forEachUnsetTransport(t, "routeros_wifi_configuration", func(t *testing.T, core *unsetCore) {
				core.apply(config(stringMap(map[string]string{"config": "ch1", "frequency": "2412", "band": "2ghz-n"})))
				core.router.hand(MikrotikItem{"channel.width": "20mhz"})
				core.read()

				// Both libraries plan a map with one unknown element as unknown.
				planned, _ := core.plan(config(tc.planned))
				if got := planned.GetAttr("channel"); got.IsWhollyKnown() {
					t.Errorf("planned %#v, want an unknown value", got)
				}

				// Terraform plans again during the apply, when it knows the value.
				core.apply(config(tc.applied))
				core.wantUnset(tc.wantUnset)
				row := core.router.row()
				delete(row, ".id")
				delete(row, "name")
				maps.DeleteFunc(row, func(name, _ string) bool { return strings.HasPrefix(name, "security.") })
				if !maps.Equal(row, tc.wantRow) {
					t.Errorf("the router has %v, want %v", row, tc.wantRow)
				}
				core.wantNoChange(config(tc.applied))
			})
		})
	}
}

// ignore_changes gives the attribute back to the router. What the router has then must not look like configuration.
func TestUnsetRemovedIgnoreChanges(t *testing.T) {
	forEachUnsetTransport(t, "routeros_wifi_configuration", func(t *testing.T, core *unsetCore) {
		config := func(comment string, channel map[string]string) unsetConfig {
			return unsetConfig{"name": cty.StringVal("example"), "comment": cty.StringVal(comment), "channel": stringMap(channel)}
		}
		core.apply(config("1", map[string]string{"config": "ch1", "frequency": "2412"}))
		core.router.hand(MikrotikItem{"channel.width": "20mhz", "channel.band": "5ghz-ax"})

		// The router never gets the band of this configuration.
		core.ignoreChanges = []string{"channel"}
		core.apply(config("2", map[string]string{"config": "ch1", "band": "2ghz-n"}))
		if _, unset := core.router.lastSet(t); len(unset) != 0 {
			t.Errorf("unset %v in spite of ignore_changes", unset)
		}
		if got, want := recordedKeys(core.private), []string{"channel.config", "channel.frequency", "comment"}; !slices.Equal(got, want) {
			t.Errorf("recorded %v, want %v", got, want)
		}

		core.ignoreChanges = nil
		core.apply(config("2", map[string]string{"config": "ch1"}))
		core.wantUnset("channel.frequency")
		if row := core.router.row(); row["channel.width"] != "20mhz" || row["channel.band"] != "5ghz-ax" {
			t.Errorf("a value of the router is lost: %v", row)
		}
	})
}

func TestUnsetRemovedRetriesAfterFailure(t *testing.T) {
	forEachUnsetTransport(t, "routeros_wifi_configuration", func(t *testing.T, core *unsetCore) {
		core.apply(unsetConfig{"name": cty.StringVal("example"), "country": cty.StringVal("Latvia"), "hide_ssid": cty.False,
			"channel": stringMap(map[string]string{"frequency": "2412"})})
		recorded := recordedKeys(core.private)

		without := unsetConfig{"name": cty.StringVal("example"), "ssid": cty.StringVal("new")}
		core.router.reject = true
		if changed, err := core.tryApply(without); !changed || err == nil {
			t.Fatalf("changed = %v, error = %v, want an error of the router", changed, err)
		}
		if got, want := recordedKeys(core.private), append([]string{sentMark + "ssid"}, recorded...); !slices.Equal(got, want) {
			t.Errorf("recorded %v after a failed update, want %v", got, want)
		}

		core.router.reject = false
		core.apply(without)
		core.wantUnset("country", "hide-ssid", "channel.frequency")
		core.wantNoChange(without)
	})
}

// The router made the change, and only the answer was an error. The next plan is empty, so no apply can record the new keys.
func TestUnsetRemovedAfterLostReply(t *testing.T) {
	forEachUnsetTransport(t, "routeros_wifi_configuration", func(t *testing.T, core *unsetCore) {
		config := unsetConfig{"name": cty.StringVal("example"), "channel": stringMap(map[string]string{"config": "ch1"})}
		core.apply(config)

		added := maps.Clone(config)
		added["channel"] = stringMap(map[string]string{"config": "ch1", "frequency": "2412"})
		added["beacon_interval"], added["max_clients"] = cty.StringVal("1000ms"), cty.NumberIntVal(5)
		core.router.lost = true
		if changed, err := core.tryApply(added); !changed || err == nil {
			t.Fatalf("changed = %v, error = %v, want an error of the router", changed, err)
		}
		core.router.lost = false
		core.router.hand(MikrotikItem{"beacon-interval": "1s"}) // as RouterOS writes it
		core.wantNoChange(added)

		core.apply(config)
		core.wantUnset("channel.frequency", "beacon-interval", "max-clients")
		core.wantNoChange(config)
	})
}

// The router refused the change, so what it has under the same keys was set by hand.
func TestUnsetRemovedAfterRejectedValue(t *testing.T) {
	forEachUnsetTransport(t, "routeros_wifi_configuration", func(t *testing.T, core *unsetCore) {
		config := unsetConfig{"name": cty.StringVal("example"), "channel": stringMap(map[string]string{"config": "ch1"})}
		core.apply(config)
		byHand := MikrotikItem{"channel.frequency": "5180", "channel.width": "20mhz", "max-clients": "5"}
		core.router.hand(byHand)

		rejected := maps.Clone(config)
		rejected["channel"] = stringMap(map[string]string{"config": "ch1", "frequency": "2412", "width": "20mhz"})
		rejected["max_clients"] = cty.NumberIntVal(7)
		core.router.reject = true
		if changed, err := core.tryApply(rejected); !changed || err == nil {
			t.Fatalf("changed = %v, error = %v, want an error of the router", changed, err)
		}
		core.router.reject = false

		// With -refresh=false the plan comes before a read has compared the values.
		if planned, _ := core.plan(config); !planned.RawEquals(core.state) {
			t.Errorf("the plan without a read is not empty: %#v", planned)
		}
		core.wantNoChange(config)
		if got, want := recordedKeys(core.private), []string{"channel.config"}; !slices.Equal(got, want) {
			t.Errorf("recorded %v, want %v", got, want)
		}

		config["comment"] = cty.StringVal("changed")
		core.apply(config)
		if _, unset := core.router.lastSet(t); len(unset) != 0 {
			t.Errorf("unset %v", unset)
		}
		for name, value := range byHand {
			if got := core.router.row()[name]; got != value {
				t.Errorf("%s = %q, want %q", name, got, value)
			}
		}
	})
}

// The router refused the change and prints nothing under the new keys, so there is nothing to unset.
func TestUnsetRemovedAfterRejectedNewKey(t *testing.T) {
	forEachUnsetTransport(t, "routeros_wifi_configuration", func(t *testing.T, core *unsetCore) {
		config := unsetConfig{"name": cty.StringVal("example")}
		core.apply(config)

		rejected := maps.Clone(config)
		rejected["channel"] = stringMap(map[string]string{"frequency": "2412"})
		rejected["beacon_interval"], rejected["max_clients"] = cty.StringVal("1s"), cty.NumberIntVal(5)
		core.router.reject = true
		if changed, err := core.tryApply(rejected); !changed || err == nil {
			t.Fatalf("changed = %v, error = %v, want an error of the router", changed, err)
		}
		core.router.reject = false

		core.read()
		if got := recordedKeys(core.private); len(got) != 0 {
			t.Errorf("recorded %v, want nothing", got)
		}
		core.wantNoChange(config)

		if changed, err := core.tryApply(rejected); !changed || err != nil {
			t.Errorf("changed = %v, error = %v, want the keys to be sent again", changed, err)
		}
	})
}

// A value that disappears from the router and comes back is not the one the configuration set.
func TestUnsetRemovedForgetsLostKeys(t *testing.T) {
	forEachUnsetTransport(t, "routeros_wifi_configuration", func(t *testing.T, core *unsetCore) {
		core.apply(unsetConfig{"name": cty.StringVal("example"), "channel": stringMap(map[string]string{"config": "ch1", "frequency": "2412"})})
		core.router.hand(MikrotikItem{"!channel.frequency": ""})
		core.read()
		if got, want := recordedKeys(core.private), []string{"channel.config"}; !slices.Equal(got, want) {
			t.Errorf("recorded %v, want %v", got, want)
		}

		core.router.hand(MikrotikItem{"channel.frequency": "2437"})
		core.wantNoChange(unsetConfig{"name": cty.StringVal("example"), "channel": stringMap(map[string]string{"config": "ch1"})})
	})
}

// After a replacement the private data can still be the one of the old object.
func TestUnsetRemovedRecordStartsAgainAfterReplacement(t *testing.T) {
	forEachUnsetTransport(t, "routeros_wifi_configuration", func(t *testing.T, core *unsetCore) {
		config := unsetConfig{"name": cty.StringVal("example"), "ssid": cty.StringVal("new")}
		planned, _ := core.plan(config)
		resp, err := core.server.ApplyResourceChange(context.Background(), &tfprotov6.ApplyResourceChangeRequest{
			TypeName: core.typeName, PriorState: core.pack(core.state), PlannedState: core.pack(planned), Config: core.pack(core.object(config)),
			PlannedPrivate: []byte(`{"routeros_configured":["channel.frequency","country"]}`),
		})
		if err != nil || unsetErrors(resp.Diagnostics) != nil {
			t.Fatal(err, unsetErrors(resp.Diagnostics))
		}
		if got, want := recordedKeys(resp.Private), []string{"ssid"}; !slices.Equal(got, want) {
			t.Errorf("recorded %v, want %v", got, want)
		}
	})
}

// An import cannot know what the configuration sets. The next change says it, also where the router writes the value in
// another way.
func TestUnsetRemovedAfterImport(t *testing.T) {
	forEachUnsetTransport(t, "routeros_wifi_configuration", func(t *testing.T, core *unsetCore) {
		core.apply(unsetConfig{"name": cty.StringVal("example")})
		core.router.hand(MikrotikItem{"beacon-interval": "1s", "channel.frequency": "2412", "channel.width": "20mhz"})
		resp, err := core.server.ImportResourceState(context.Background(), &tfprotov6.ImportResourceStateRequest{TypeName: core.typeName, ID: "example"})
		if err != nil || unsetErrors(resp.Diagnostics) != nil {
			t.Fatal(err, unsetErrors(resp.Diagnostics))
		}
		core.state, core.private = core.unpack(resp.ImportedResources[0].State), resp.ImportedResources[0].Private
		core.wantNoChange(unsetConfig{"name": cty.StringVal("example")})

		config := unsetConfig{"name": cty.StringVal("example"), "beacon_interval": cty.StringVal("1000ms"), "channel": stringMap(map[string]string{"frequency": "2412"})}
		core.wantNoChange(config)
		config["comment"] = cty.StringVal("changed")
		core.apply(config)
		core.apply(unsetConfig{"name": cty.StringVal("example"), "comment": cty.StringVal("changed")})
		core.wantUnset("beacon-interval", "channel.frequency")
		if got := core.router.row()["channel.width"]; got != "20mhz" {
			t.Errorf("channel.width = %q", got)
		}
	})
}

func TestUnsetRemovedRecordHoldsNamesOnly(t *testing.T) {
	forEachUnsetTransport(t, "routeros_wifi_configuration", func(t *testing.T, core *unsetCore) {
		core.apply(unsetConfig{"name": cty.StringVal("example"), "ssid": cty.StringVal("value-of-ssid"), "country": cty.NullVal(cty.String),
			"security": stringMap(map[string]string{"passphrase": "value-of-passphrase"})})
		if got, want := recordedKeys(core.private), []string{"security.passphrase", "ssid"}; !slices.Equal(got, want) {
			t.Errorf("recorded %v, want %v", got, want)
		}
		if strings.Contains(string(core.private), "value-of") {
			t.Errorf("the private data holds a value: %s", core.private)
		}
	})
}

// An empty value in the configuration is not a removal. It goes to the router as before.
func TestUnsetRemovedExplicitEmptyValues(t *testing.T) {
	forEachUnsetTransport(t, "routeros_wifi_configuration", func(t *testing.T, core *unsetCore) {
		core.apply(unsetConfig{"name": cty.StringVal("example"), "ssid": cty.StringVal("test"), "country": cty.StringVal("Latvia"),
			"chains": cty.SetVal([]cty.Value{cty.NumberIntVal(1)}), "installation": cty.StringVal("indoor")})
		config := unsetConfig{"name": cty.StringVal("example"), "ssid": cty.StringVal(""), "country": cty.StringVal(""),
			"chains": cty.SetValEmpty(cty.Number), "installation": cty.StringVal("")}
		core.apply(config)

		args, unset := core.router.lastSet(t)
		for _, name := range []string{"ssid", "country", "chains"} {
			if value, ok := args[name]; !ok || value != "" {
				t.Errorf("%s = %q (sent %v), want an empty value", name, value, ok)
			}
		}
		if want := []string{"installation"}; !slices.Equal(unset, want) { // it is in MetaSetUnsetFields
			t.Errorf("unset %v, want %v", unset, want)
		}
		core.wantNoChange(config)
	})
}

// A resource that is not in the table gets the record, for a later opt-in, and otherwise the answers of the SDK, byte for byte.
func TestUnsetRemovedOtherResources(t *testing.T) {
	forEachUnsetTransport(t, "routeros_wifi_interworking", func(t *testing.T, core *unsetCore) {
		core.apply(unsetConfig{"name": cty.StringVal("example"), "esr": cty.True, "internet": cty.True})
		if got, want := string(core.private), `{"routeros_configured":["esr","internet"]}`; got != want {
			t.Errorf("private data = %s, want %s", got, want)
		}

		req := core.planRequest(unsetConfig{"name": cty.StringVal("example"), "comment": cty.StringVal("changed")})
		got, err := core.server.PlanResourceChange(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		want, err := core.server.fullProviderServer.PlanResourceChange(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		if keys := recordedKeys(got.PlannedPrivate); !slices.Equal(keys, []string{"esr", "internet"}) {
			t.Errorf("the plan recorded %v", keys)
		}
		got.PlannedPrivate = want.PlannedPrivate
		if !reflect.DeepEqual(got, want) {
			t.Error("the plan differs from the one of the SDK")
		}
	})
}

func TestRecordKeysKeepsOtherPrivateData(t *testing.T) {
	timeouts := `"e2bfb730-ecaa-11e6-8f88-34363bc7c4c0":{"create":12345678901234567890}`
	for _, tc := range []struct {
		private string
		keys    []string
		want    string
	}{
		{"", []string{"b", "a", "b"}, `{"routeros_configured":["a","b"]}`},
		{"null", []string{"a"}, `{"routeros_configured":["a"]}`},
		{"null", nil, `{}`},
		{`{` + timeouts + `}`, []string{"a"}, `{` + timeouts + `,"routeros_configured":["a"]}`},
		{`{` + timeouts + `,"routeros_configured":["a"]}`, nil, `{` + timeouts + `}`},
	} {
		got, err := recordKeys([]byte(tc.private), tc.keys)
		if err != nil || string(got) != tc.want {
			t.Errorf("recordKeys(%s, %v) = %s, %v, want %s", tc.private, tc.keys, got, err, tc.want)
		}
	}
	if _, err := recordKeys([]byte("no JSON"), nil); err == nil {
		t.Error("broken private data gives no error")
	}
}

// The guards read the version through optional methods, which a wrapper hides if it does not forward them.
func TestUnsetClientForwardsVersion(t *testing.T) {
	var c Client = unsetClient{Client: &RestClient{Version: "7.25.3", Build: "2026-12-01 10:00:00"}}
	if got := (wifi7InputClient{Client: c}).GetRouterOSVersion(); got != "7.25.3" {
		t.Errorf("version = %q", got)
	}
	if got := (wifi7InputClient{Client: c}).GetRouterOSBuild(); got != "2026-12-01 10:00:00" {
		t.Errorf("build = %q", got)
	}
}

// A new attribute of these menus needs a decision, and a wrong name in the table would panic.
func TestUnsetOnRemovalCoversSchema(t *testing.T) {
	notUnset := map[string][]string{
		"/interface/wifi":               {"arp_timeout", "comment", "deprioritize_unii_3_4", "disabled", "mac_address"},
		"/interface/wifi/channel":       {"comment", "disabled"},
		"/interface/wifi/configuration": {"comment", "deprioritize_unii_3_4", "disabled", "manager"},
		"/interface/wifi/datapath":      {"comment", "disabled"},
	}
	// The plan hides the removal of these. All other attributes of the menu show it without unsetOnRemoval.
	hidden := map[string][]string{
		"/ipv6/firewall/mangle": {"disabled", "dst_prefix", "src_prefix"}, // RouterOS ignores the unset of a prefix
		"/ipv6/firewall/nat":    {"address_list_timeout", "disabled", "randomise_ports"},
		"/tool/netwatch": {"accept_icmp_time_exceeded", "disabled", "dns_server", "http_code_max", "http_code_min", "interval",
			"packet_count", "packet_interval", "packet_size", "port", "record_type", "start_delay", "startup_delay", "thr_avg",
			"thr_http_time", "thr_jitter", "thr_loss_count", "thr_loss_percent", "thr_max", "thr_stdev", "thr_tcp_conn_time",
			"timeout", "type"},
		"/interface/wifi/access-list": {"disabled", "vlan_id"},
		"/interface/wifi/steering":    {"disabled"},
	}
	// The plan has always hidden the removal of nearly every attribute of these. Only the new ones need a decision.
	onlyNew := map[string][]string{
		// The version argument unsets a password.
		"/interface/ethernet":            {"loid_password", "loid_password_wo_version", "ploam_password", "ploam_password_wo_version"},
		"/interface/ethernet/pon":        {"disabled", "loid_password", "loid_password_wo_version", "ploam_password", "ploam_password_wo_version"},
		"/interface/wifi/network":        nil,
		"/interface/wifi/radio/settings": nil,
	}
	menus := 0
	for typeName, r := range Provider().ResourcesMap {
		path := r.Schema[MetaResourcePath].Default.(string)
		names := unsetOnRemoval[path]
		if names == nil {
			continue
		}
		menus++

		var rest []string
		for name, f := range r.Schema {
			if f.Optional && !reMetadataFields.MatchString(name) && !slices.Contains(names, name) {
				rest = append(rest, name)
			}
		}
		slices.Sort(rest)
		want := notUnset[path]
		if names, ok := hidden[path]; ok {
			want = names
			nothing := map[string]cty.Value{}
			for name, attrType := range r.ImpliedType().AttributeTypes() {
				nothing[name] = cty.NullVal(attrType)
			}
			nobodySetIt := resourceDataOf(r, cty.ObjectVal(nothing))
			rest = slices.DeleteFunc(rest, func(name string) bool {
				suppress := r.Schema[name].DiffSuppressFunc
				return suppress == nil || !suppress(name, "7m", "", nobodySetIt)
			})
		}
		if names, ok := onlyNew[path]; ok {
			want = names
			rest = slices.DeleteFunc(rest, func(name string) bool { return newSinceRelease[typeName+"."+name] == "" })
		}
		if !slices.Equal(rest, want) {
			t.Errorf("%s: %v are not in unsetOnRemoval, want %v", typeName, rest, want)
		}
		for _, name := range names {
			if f := r.Schema[name]; f == nil || !f.Optional || f.Computed || f.Default != nil || f.ForceNew {
				t.Errorf("%s.%s cannot be unset by an update: %#v", typeName, name, f)
			} else if f.Type == schema.TypeMap && f.DiffSuppressFunc == nil { // withPriorElements relies on it
				t.Errorf("%s.%s plans the removal of elements that nobody configured", typeName, name)
			}
		}
		for _, name := range notUnset[path] {
			// Removing a comment already clears it, with an empty value.
			if name != "comment" && !strings.Contains(r.Description, "`"+name+"`") {
				t.Errorf("the description of %s does not say that %s is not unset", typeName, name)
			}
		}
	}
	if menus != len(unsetOnRemoval) {
		t.Errorf("%d menus of unsetOnRemoval have a resource, want %d", menus, len(unsetOnRemoval))
	}
}
