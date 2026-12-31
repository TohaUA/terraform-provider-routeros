package routeros

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-routeros/routeros/v3/proto"
	"github.com/hashicorp/go-cty/cty"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

const build726 = "7.26rc4 (testing)"

// recorder726 is a device with an exact build. Reads are counted apart from
// everything that can change the router.
type recorder726 struct {
	build, board string
	transport    TransportType
	reads        int
	writes       []MikrotikItem
	rows         []MikrotikItem
	reported     MikrotikItem // extra values the router reports on read and in write replies
}

func (c *recorder726) GetTransport() TransportType  { return c.transport }
func (c *recorder726) GetExtraParams() *ExtraParams { return &ExtraParams{} }
func (c *recorder726) GetRouterOSBuild() string     { return c.build }
func (c *recorder726) GetRouterOSVersion() string {
	return numericRouterOSVersion.FindString(c.build)
}

func (c *recorder726) SendRequest(method crudMethod, url *URL, item MikrotikItem, result interface{}) error {
	if method == crudRead {
		c.reads++
		row := MikrotikItem{".id": "*1", "board-name": c.board}
		maps.Copy(row, c.reported)
		switch r := result.(type) {
		case *[]MikrotikItem:
			*r = append(*r, row)
		case *MikrotikItem:
			maps.Copy(*r, row)
		}
		return nil
	}
	c.writes = append(c.writes, maps.Clone(item))
	switch r := result.(type) {
	case *[]MikrotikItem:
		*r = append(*r, c.rows...)
	case *MikrotikItem:
		// A REST write replies with the item as the router now holds it.
		(*r)[".id"] = "*1"
		maps.Copy(*r, c.reported)
	}
	return nil
}

func device726() *recorder726 {
	return &recorder726{build: build726, board: "fixture-board", transport: TransportREST}
}

func observed726(wire, operation, transport, access string) (string, routerOS726Field) {
	return operation, routerOS726Field{Wire: wire, Access: access, Build: "7.26rc4",
		Board: "fixture-board", Package: "system", Transport: transport}
}

// fixtureMenu726 builds a catalog entry: documented inputs plus observations.
// Verified inputs are writable for every given operation on both transports.
func fixtureMenu726(verified, unverified []string, operations ...string) routerOS726Menu {
	m := routerOS726Menu{Operations: map[string][]routerOS726Field{}}
	for _, wire := range append(slices.Clone(verified), unverified...) {
		m.Operations[routerOS726Documented] = append(m.Operations[routerOS726Documented],
			routerOS726Field{Wire: wire, Access: "unobserved"})
	}
	for _, wire := range verified {
		for _, operation := range operations {
			for _, transport := range []string{"api", "rest"} {
				op, f := observed726(wire, operation, transport, "writable")
				m.Operations[op] = append(m.Operations[op], f)
			}
		}
	}
	return m
}

func useCatalog726(t *testing.T, path string, menu routerOS726Menu) {
	t.Helper()
	useRecords726(t, map[string]routerOS726Menu{path: menu})
}

func useRecords726(t *testing.T, records map[string]routerOS726Menu) {
	t.Helper()
	previous := routerOS726Records
	routerOS726Records = records
	t.Cleanup(func() { routerOS726Records = previous })
}

func legacyValue726(v cty.Value) interface{} {
	switch {
	case v.IsNull():
		return nil
	case v.Type() == cty.String:
		return v.AsString()
	case v.Type() == cty.Bool:
		return v.True()
	case v.Type() == cty.Number:
		n, _ := v.AsBigFloat().Int64()
		return int(n)
	case v.Type().IsListType() || v.Type().IsSetType() || v.Type().IsTupleType():
		list := []interface{}{}
		for _, e := range v.AsValueSlice() {
			list = append(list, legacyValue726(e))
		}
		return list
	default:
		m := map[string]interface{}{}
		for k, e := range v.AsValueMap() {
			if !e.IsNull() {
				m[k] = legacyValue726(e)
			}
		}
		return m
	}
}

// apply726 plans and applies configuration, so that HasChange, the raw
// configuration and the saved state are the real ones. An empty state is a
// create.
func apply726(t *testing.T, r *schema.Resource, prior map[string]string, values map[string]cty.Value, m interface{}) (*InstanceState, diag.Diagnostics) {
	t.Helper()
	state, diff := plan726(t, r, prior, values, m)
	return flat(r).Apply(context.Background(), state, diff, m)
}

func plan726(t *testing.T, r *schema.Resource, prior map[string]string, values map[string]cty.Value, m interface{}) (*InstanceState, *InstanceDiff) {
	t.Helper()
	raw := map[string]cty.Value{}
	legacy := map[string]interface{}{}
	for name, typ := range r.ImpliedType().AttributeTypes() {
		raw[name] = cty.NullVal(typ)
		if typ.IsListType() && typ.ElementType().IsObjectType() {
			raw[name] = cty.ListValEmpty(typ.ElementType())
		}
	}
	for name, value := range values {
		raw[name] = value
		legacy[name] = legacyValue726(value)
	}
	config := NewResourceConfigRaw(legacy)
	config.CtyValue = cty.ObjectVal(raw)
	state := &InstanceState{Attributes: map[string]string{}, RawConfig: config.CtyValue}
	if prior != nil {
		state.ID = "*1"
		state.Attributes = maps.Clone(prior)
		state.Attributes["id"] = "*1"
	}
	diff, err := flat(r).Diff(context.Background(), state, config, m)
	if err != nil {
		t.Fatal(err)
	}
	if diff == nil {
		t.Fatal("nothing was planned")
	}
	return state, diff
}

func optionalComputed726(t schema.ValueType) *schema.Schema {
	return &schema.Schema{Type: t, Optional: true, Computed: true}
}

const path726 = "/interface/ethernet" // real removal entry: bandwidth

func fixtureSchema726() map[string]*schema.Schema {
	return map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath(path726),
		MetaId:           PropId(Id),
		"name":           {Type: schema.TypeString, Optional: true},
		"comment":        optionalComputed726(schema.TypeString),
		"new_option":     optionalComputed726(schema.TypeString),
		"new_flag":       optionalComputed726(schema.TypeBool),
		"bad_option":     optionalComputed726(schema.TypeString),
		"cleared_option": {Type: schema.TypeString, Optional: true},
		"bandwidth":      optionalComputed726(schema.TypeString),
		"datapath": {Type: schema.TypeMap, Optional: true, Computed: true,
			Elem: &schema.Schema{Type: schema.TypeString}},
		"output": {Type: schema.TypeList, Optional: true, Computed: true, MaxItems: 1,
			Elem: &schema.Resource{Schema: map[string]*schema.Schema{
				"affinity":   optionalComputed726(schema.TypeString),
				"new_nested": optionalComputed726(schema.TypeString),
			}}},
	}
}

func fixtureCatalog726() routerOS726Menu {
	m := fixtureMenu726(
		[]string{"new-option", "new-flag", "cleared-option"},
		[]string{"bad-option", "datapath.batman-adv", "output.new-nested"},
		"add", "set")
	op, f := observed726("bad-option", "set", "rest", "unsupported")
	m.Operations[op] = append(m.Operations[op], f)
	return m
}

// guarded726 is the way a menu is expected to use writeSchema726.
func guarded726(s map[string]*schema.Schema) *schema.Resource {
	guard := func(op crudMethod, next func(map[string]*schema.Schema) schema.CreateContextFunc) schema.CreateContextFunc {
		return func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			request, diags := writeSchema726(s, d, m.(Client), op)
			if diags.HasError() {
				return diags
			}
			return next(request)(ctx, d, m)
		}
	}
	return &schema.Resource{
		Schema:        s,
		CreateContext: guard(crudCreate, DefaultCreate),
		ReadContext:   func(context.Context, *schema.ResourceData, interface{}) diag.Diagnostics { return nil },
		UpdateContext: schema.UpdateContextFunc(guard(crudUpdate, func(s map[string]*schema.Schema) schema.CreateContextFunc {
			return schema.CreateContextFunc(DefaultUpdate(s))
		})),
		DeleteContext: func(context.Context, *schema.ResourceData, interface{}) diag.Diagnostics { return nil },
	}
}

func requireRejected726(t *testing.T, diags diag.Diagnostics, words ...string) {
	t.Helper()
	if !diags.HasError() {
		t.Fatal("expected a diagnostic")
	}
	var text strings.Builder
	for _, d := range diags {
		text.WriteString(d.Summary + " " + d.Detail + "\n")
	}
	for _, word := range words {
		if !strings.Contains(text.String(), word) {
			t.Fatalf("diagnostic lacks %q: %s", word, text.String())
		}
	}
}

func TestRouterOS726WriteFields(t *testing.T) {
	useCatalog726(t, path726, fixtureCatalog726())
	str := cty.StringVal
	strMap := func(k, v string) cty.Value { return cty.MapVal(map[string]cty.Value{k: str(v)}) }
	block := func(affinity, nested cty.Value) cty.Value {
		return cty.ListVal([]cty.Value{cty.ObjectVal(map[string]cty.Value{"affinity": affinity, "new_nested": nested})})
	}
	s := fixtureSchema726()
	r := guarded726(s)
	original := fixtureSchema726()

	sent := func(t *testing.T, c *recorder726, prior map[string]string, values map[string]cty.Value) MikrotikItem {
		t.Helper()
		_, diags := apply726(t, r, prior, values, c)
		if diags.HasError() {
			t.Fatal(diags)
		}
		if len(c.writes) != 1 {
			t.Fatalf("writes = %d, want 1", len(c.writes))
		}
		return c.writes[0]
	}
	rejected := func(t *testing.T, c *recorder726, prior map[string]string, values map[string]cty.Value, words ...string) {
		t.Helper()
		after, diags := apply726(t, r, prior, values, c)
		requireRejected726(t, diags, words...)
		if len(c.writes) != 0 {
			t.Fatalf("rejected configuration reached the router: %v", c.writes)
		}
		if prior != nil && after.Attributes["comment"] != prior["comment"] {
			t.Fatalf("rejected update saved the planned value: %v", after.Attributes)
		}
	}
	absent := func(t *testing.T, item MikrotikItem, wires ...string) {
		t.Helper()
		for _, wire := range wires {
			if v, ok := item[wire]; ok {
				t.Fatalf("%s=%q reached the router", wire, v)
			}
		}
	}

	t.Run("adoption sends verified values including false", func(t *testing.T) {
		item := sent(t, device726(), nil, map[string]cty.Value{"new_option": str("on"), "new_flag": cty.False})
		if item["new-option"] != "on" || item["new-flag"] != "no" {
			t.Fatalf("payload = %v", item)
		}
		absent(t, item, "bad-option", "bandwidth", "cleared-option", "comment")
	})
	t.Run("update sends verified explicit false", func(t *testing.T) {
		item := sent(t, device726(), map[string]string{"new_flag": "true"}, map[string]cty.Value{"new_flag": cty.False})
		if item["new-flag"] != "no" {
			t.Fatalf("payload = %v", item)
		}
	})
	t.Run("omitted prior state is not written back", func(t *testing.T) {
		prior := map[string]string{
			"comment": "old", "new_option": "kept", "new_flag": "true", "bad_option": "stale",
			"bandwidth": "100M", "datapath.%": "2", "datapath.batman-adv": "stale", "datapath.bridge": "br",
			"output.#": "1", "output.0.affinity": "a", "output.0.new_nested": "stale",
		}
		item := sent(t, device726(), prior, map[string]cty.Value{"comment": str("new")})
		if item["comment"] != "new" {
			t.Fatalf("payload = %v", item)
		}
		absent(t, item, "new-option", "new-flag", "bad-option", "bandwidth", "datapath.batman-adv", "output.new-nested")
	})
	t.Run("omitted inputs are still read back", func(t *testing.T) {
		c := device726()
		c.reported = MikrotikItem{"new-option": "router", "bad-option": "router-bad", "datapath.bridge": "br", "datapath.batman-adv": "x"}
		prior := map[string]string{"comment": "old", "datapath.%": "1", "datapath.batman-adv": "stale"}
		// The state of an apply keeps the planned values until the next read, so look at what the update itself reports.
		state, diff := plan726(t, r, prior, map[string]cty.Value{"comment": str("new")}, c)
		d := dataOfDiff(t, r, state, diff)
		if diags := r.UpdateContext(context.Background(), d, c); diags.HasError() {
			t.Fatal(diags)
		}
		after := stateOf(d)
		absent(t, c.writes[0], "new-option", "bad-option", "datapath.batman-adv", "datapath.bridge")
		read := func(after *InstanceState) {
			t.Helper()
			for key, want := range map[string]string{"new_option": "router", "bad_option": "router-bad", "datapath.bridge": "br", "datapath.batman_adv": "x"} {
				if got := after.Attributes[key]; got != want {
					t.Fatalf("state %s = %q, want %q from the router: %v", key, got, want, after.Attributes)
				}
			}
		}
		read(after)

		// The router has the values only after the apply here: the STALE check of TestMain refuses an apply that hides them.
		later := device726()
		after, diags := apply726(t, r, prior, map[string]cty.Value{"comment": str("new")}, later)
		if diags.HasError() {
			t.Fatal(diags)
		}
		later.reported = c.reported
		readable := *r
		readable.ReadContext = DefaultRead(s)
		if after, diags = flat(&readable).Refresh(context.Background(), after, later); diags.HasError() {
			t.Fatal(diags)
		}
		read(after)
	})
	t.Run("supported removal is sent as a clear", func(t *testing.T) {
		item := sent(t, device726(), map[string]string{"cleared_option": "old"}, map[string]cty.Value{"comment": str("x")})
		if v, ok := item["cleared-option"]; !ok || v != "" {
			t.Fatalf("clear lost: %v", item)
		}
	})
	t.Run("unsupported removal is not sent", func(t *testing.T) {
		c := device726()
		c.build = "7.26 (stable)"
		item := sent(t, c, map[string]string{"cleared_option": "old"}, map[string]cty.Value{"comment": str("x")})
		absent(t, item, "cleared-option")
	})
	t.Run("legacy map and block values still go out", func(t *testing.T) {
		item := sent(t, device726(), nil, map[string]cty.Value{
			"datapath": strMap("bridge", "br"),
			"output":   block(str("alone"), cty.NullVal(cty.String)),
		})
		if item["datapath.bridge"] != "br" || item["output.affinity"] != "alone" {
			t.Fatalf("payload = %v", item)
		}
		absent(t, item, "output.new-nested")
	})

	for _, tc := range []struct {
		name   string
		values map[string]cty.Value
		field  string
	}{
		{"unobserved map key", map[string]cty.Value{"datapath": strMap("batman_adv", "x")}, "datapath.batman_adv"},
		{"unobserved nested field", map[string]cty.Value{"output": block(cty.NullVal(cty.String), str("x"))}, "output.new_nested"},
		{"unsupported option", map[string]cty.Value{"bad_option": str("x")}, "bad_option"},
		{"removed input", map[string]cty.Value{"bandwidth": str("1G")}, "bandwidth"},
		{"explicit empty unsupported", map[string]cty.Value{"bad_option": str("")}, "bad_option"},
	} {
		for _, operation := range []struct {
			name  string
			prior map[string]string
		}{{"adoption", nil}, {"update", map[string]string{"comment": "old"}}} {
			t.Run(operation.name+" rejects "+tc.name, func(t *testing.T) {
				values := maps.Clone(tc.values)
				values["comment"] = str("new")
				rejected(t, device726(), operation.prior, values, tc.field, build726)
			})
		}
	}

	for _, tc := range []struct {
		name   string
		mutate func(*recorder726)
		build  string
	}{
		{"unknown build", func(c *recorder726) { c.build = "" }, "unknown"},
		{"other build", func(c *recorder726) { c.build = "7.26 (stable)" }, "7.26 (stable)"},
		{"older build", func(c *recorder726) { c.build = "7.25.3 (stable)" }, "7.25.3"},
		{"other board", func(c *recorder726) { c.board = "another" }, build726},
	} {
		t.Run(tc.name+" rejects explicit false", func(t *testing.T) {
			c := device726()
			tc.mutate(c)
			rejected(t, c, map[string]string{"comment": "old"},
				map[string]cty.Value{"comment": str("new"), "new_flag": cty.False}, "new_flag", tc.build)
		})
		t.Run(tc.name+" keeps legacy writes", func(t *testing.T) {
			c := device726()
			tc.mutate(c)
			item := sent(t, c, map[string]string{"comment": "old", "new_flag": "true", "new_option": "v"},
				map[string]cty.Value{"comment": str("new")})
			absent(t, item, "new-flag", "new-option")
		})
	}
	t.Run("removed input stays usable before 7.26", func(t *testing.T) {
		for _, version := range []string{"7.25.3 (stable)", ""} {
			c := device726()
			c.build = version
			if item := sent(t, c, nil, map[string]cty.Value{"bandwidth": str("1G")}); item["bandwidth"] != "1G" {
				t.Fatalf("legacy input lost on %q: %v", version, item)
			}
		}
	})
	t.Run("observation is per transport", func(t *testing.T) {
		menu := fixtureCatalog726()
		for op, fields := range menu.Operations {
			menu.Operations[op] = slices.DeleteFunc(slices.Clone(fields), func(f routerOS726Field) bool { return f.Transport == "api" })
		}
		useCatalog726(t, path726, menu)
		c := device726()
		c.transport = TransportAPI
		rejected(t, c, nil, map[string]cty.Value{"new_option": str("x")}, "new_option")
	})

	t.Run("shared schema is unchanged", func(t *testing.T) {
		for name, want := range original {
			got := s[name]
			if got == nil || got.Computed != want.Computed || got.Optional != want.Optional || !reflect.DeepEqual(got.Default, want.Default) {
				t.Fatalf("%s changed: %+v", name, got)
			}
		}
		if len(s) != len(original) {
			t.Fatal("metadata was added to the shared schema")
		}
		nested := s["output"].Elem.(*schema.Resource).Schema["new_nested"]
		if !nested.Optional || !nested.Computed {
			t.Fatal("nested schema changed")
		}
	})

	t.Run("REST fixture", func(t *testing.T) {
		var mu sync.Mutex
		var writes []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			if r.Method != http.MethodGet {
				mu.Lock()
				writes = append(writes, r.Method+" "+r.URL.Path+" "+string(body))
				mu.Unlock()
			}
			if r.URL.Path == "/rest/system/resource" {
				_, _ = w.Write([]byte(`{"board-name":"fixture-board"}`))
				return
			}
			_, _ = w.Write([]byte(`{".id":"*1"}`))
		}))
		defer srv.Close()
		c := &RestClient{ctx: context.Background(), HostURL: srv.URL, Transport: TransportREST, Build: build726, Client: srv.Client(), extra: &ExtraParams{}}
		_, diags := apply726(t, r, nil, map[string]cty.Value{"bad_option": str("x")}, c)
		requireRejected726(t, diags, "bad_option")
		if len(writes) != 0 {
			t.Fatalf("writes = %v", writes)
		}
		if _, diags := apply726(t, r, nil, map[string]cty.Value{"new_flag": cty.False}, c); diags.HasError() {
			t.Fatal(diags)
		}
		if want := []string{`PUT /rest/interface/ethernet {"new-flag":"no"}`}; !slices.Equal(writes, want) {
			t.Fatalf("writes = %v", writes)
		}
	})

	// Singleton adoption: a "set" without a prior object, then a plain print.
	t.Run("native API framing", func(t *testing.T) {
		c, commands := apiFixture726(t)
		r := guarded726(s)
		r.CreateContext = func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			request, diags := writeSchema726(s, d, m.(Client), crudPost)
			if diags.HasError() {
				return diags
			}
			return DefaultSystemCreate(request)(ctx, d, m)
		}
		_, diags := apply726(t, r, nil, map[string]cty.Value{"bad_option": str("x")}, c)
		requireRejected726(t, diags, "bad_option")
		isRead := func(command string) bool { return strings.Contains(command, "/print") }
		if got := slices.DeleteFunc(commands(), isRead); len(got) != 0 {
			t.Fatalf("writes = %v", got)
		}
		if _, diags := apply726(t, r, nil, map[string]cty.Value{"new_flag": cty.False}, c); diags.HasError() {
			t.Fatal(diags)
		}
		if got, want := slices.DeleteFunc(commands(), isRead), []string{"/interface/ethernet/set =new-flag=no"}; !slices.Equal(got, want) {
			t.Fatalf("writes = %v", got)
		}
	})

	// The real catalog has no observations, and lists changed legacy parameters
	// next to new ones. Only the former may stay writable without evidence.
	t.Run("real catalog", func(t *testing.T) {
		useRecords726(t, routerOS726Reference)
		real := map[string]*schema.Schema{
			MetaResourcePath:     PropResourcePath("/interface/bridge"),
			MetaId:               PropId(Id),
			"mlag_lacp_fallback": optionalComputed726(schema.TypeBool),
		}
		c := device726()
		_, diags := apply726(t, guarded726(real), nil, map[string]cty.Value{"mlag_lacp_fallback": cty.False}, c)
		requireRejected726(t, diags, "mlag_lacp_fallback", build726)
		if len(c.writes) != 0 {
			t.Fatal("unverified input reached the router")
		}
		legacy := map[string]*schema.Schema{
			MetaResourcePath: PropResourcePath("/certificate"),
			MetaId:           PropId(Id),
			"key_size":       optionalComputed726(schema.TypeString),
		}
		if _, diags := apply726(t, guarded726(legacy), nil, map[string]cty.Value{"key_size": str("2048")}, c); diags.HasError() {
			t.Fatal(diags)
		}
		if len(c.writes) != 1 || c.writes[0]["key-size"] != "2048" {
			t.Fatalf("legacy input lost: %v", c.writes)
		}
	})

	t.Run("legacy inputs match the snapshot", func(t *testing.T) {
		data, err := os.ReadFile("../tools/schema_changes/routeros-7.26-api.json")
		if err != nil {
			t.Fatal(err)
		}
		var inv inventory726
		if err := json.Unmarshal(data, &inv); err != nil {
			t.Fatal(err)
		}
		added := map[string][]string{}
		for _, change := range inv.Delta.ChangedCommands {
			added[change.Path] = change.Added.Params
		}
		want := map[string][]string{}
		for path, menu := range inv.Menus {
			if slices.Contains(inv.Delta.AddedCommands, path) || slices.Contains(inv.Delta.RemovedCommands, path) {
				continue
			}
			for _, f := range menu.Fields {
				// The MLAG fallback is new, although the name comparison misses it.
				if !f.ReadOnly && !slices.Contains(added[path], f.Wire) && f.Wire != "mlag-lacp-fallback" {
					want["/"+path] = append(want["/"+path], f.Wire)
				}
			}
		}
		if !reflect.DeepEqual(want, routerOS726LegacyInputs) {
			t.Fatalf("legacy inputs = %v, snapshot says %v", routerOS726LegacyInputs, want)
		}
	})
}

// apiFixture726 is a native API peer that records each command sentence.
func apiFixture726(t *testing.T) (*ApiClient, func() []string) {
	t.Helper()
	f := &fakeDialer{}
	pool := newAPIPool(f.dial, 2*time.Second, 1)
	session, err := pool.acquire()
	if err != nil {
		t.Fatal(err)
	}
	pool.release(session, true)
	peer := f.peer(0)
	t.Cleanup(func() { _ = peer.Close() })
	var mu sync.Mutex
	var commands []string
	go func() {
		r, w := proto.NewReader(peer), proto.NewWriter(peer)
		for {
			s, err := r.ReadSentence()
			if err != nil {
				return
			}
			command := s.Word
			for _, pair := range s.List {
				command += " =" + pair.Key + "=" + pair.Value
			}
			mu.Lock()
			commands = append(commands, command)
			mu.Unlock()
			if strings.HasSuffix(s.Word, "/print") {
				w.BeginSentence()
				w.WriteWord("!re")
				w.WriteWord("=.id=*1")
				w.WriteWord("=board-name=fixture-board")
				_ = w.EndSentence()
			}
			w.BeginSentence()
			w.WriteWord("!done")
			_ = w.EndSentence()
		}
	}()
	client := &ApiClient{ctx: context.Background(), Transport: TransportAPI, Build: build726, pool: pool, extra: &ExtraParams{}}
	return client, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(commands)
	}
}

func TestRouterOS726ActionArguments(t *testing.T) {
	const path = "/fixture/run"
	fields := []api725Field{
		{Wire: "target", Kind: "string"},
		{Wire: "new-flag", Kind: "bool"},
		{Wire: "new-option", Kind: "string"},
		{Wire: "bad-option", Kind: "string"},
		{Wire: "status", Kind: "string", ReadOnly: true},
		{Wire: "private-key", Kind: "string", ReadOnly: true, Sensitive: true, Omit: true},
	}
	menu := fixtureMenu726([]string{"new-flag", "new-option", "extra"}, []string{"bad-option", "hidden"}, "run")
	useCatalog726(t, path, menu)
	r := newCatalogAction(path, fields)
	if err := checkResourceDeclaration(r); err != nil {
		t.Fatal(err)
	}
	if r.Schema["private_key"] != nil {
		t.Fatal("a filtered reply field is declared")
	}
	str := cty.StringVal
	args := func(kv ...string) cty.Value {
		m := map[string]cty.Value{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = str(kv[i+1])
		}
		return cty.MapVal(m)
	}
	prior := map[string]string{"target": "old", "new_flag": "true", "new_option": "stale", "bad_option": "stale"}
	run := func(t *testing.T, c *recorder726, prior map[string]string, values map[string]cty.Value) (*InstanceState, MikrotikItem) {
		t.Helper()
		state, diags := apply726(t, r, prior, values, c)
		if diags.HasError() {
			t.Fatal(diags)
		}
		if len(c.writes) != 1 {
			t.Fatalf("executions = %d, want 1", len(c.writes))
		}
		return state, c.writes[0]
	}
	rejected := func(t *testing.T, c *recorder726, values map[string]cty.Value, words ...string) {
		t.Helper()
		for _, before := range []map[string]string{nil, prior} {
			c.writes = nil
			state, diags := apply726(t, r, before, values, c)
			requireRejected726(t, diags, words...)
			if len(c.writes) != 0 {
				t.Fatalf("rejected command was executed: %v", c.writes)
			}
			if before != nil && state.Attributes["target"] != "old" {
				t.Fatalf("rejected update saved the planned value: %v", state.Attributes)
			}
		}
	}

	t.Run("explicit false and verified generic argument", func(t *testing.T) {
		_, body := run(t, device726(), nil, map[string]cty.Value{"new_flag": cty.False, "arguments": args("extra", "1", ".id", "*2")})
		if want := (MikrotikItem{"new-flag": "no", "extra": "1", ".id": "*2"}); !maps.Equal(body, want) {
			t.Fatalf("body = %v", body)
		}
	})
	t.Run("omitted prior state is not sent", func(t *testing.T) {
		_, body := run(t, device726(), prior, map[string]cty.Value{"target": str("new")})
		if want := (MikrotikItem{"target": "new"}); !maps.Equal(body, want) {
			t.Fatalf("body = %v", body)
		}
	})
	t.Run("unset is not sent", func(t *testing.T) {
		if _, body := run(t, device726(), nil, map[string]cty.Value{}); len(body) != 0 {
			t.Fatalf("body = %v", body)
		}
	})
	t.Run("typed and generic duplicate", func(t *testing.T) {
		rejected(t, device726(), map[string]cty.Value{"target": str("a"), "arguments": args("target", "b")}, "configured twice", "target")
		rejected(t, device726(), map[string]cty.Value{"new_flag": cty.False, "arguments": args("new-flag", "yes")}, "configured twice", "new-flag")
	})
	t.Run("unsupported typed option", func(t *testing.T) {
		rejected(t, device726(), map[string]cty.Value{"bad_option": str("x")}, "bad-option", build726)
	})
	t.Run("generic argument cannot bypass the check", func(t *testing.T) {
		rejected(t, device726(), map[string]cty.Value{"arguments": args("hidden", "x")}, "hidden", build726)
		rejected(t, device726(), map[string]cty.Value{"arguments": args("bad-option", "x")}, "bad-option", build726)
	})
	t.Run("unknown build", func(t *testing.T) {
		c := device726()
		c.build = ""
		rejected(t, c, map[string]cty.Value{"new_flag": cty.False}, "new-flag", "unknown")
		rejected(t, c, map[string]cty.Value{"arguments": args("extra", "1")}, "extra", "unknown")
		if _, body := run(t, c, nil, map[string]cty.Value{"target": str("a"), "arguments": args(".id", "*2")}); len(body) != 2 {
			t.Fatalf("legacy arguments lost: %v", body)
		}
	})
	t.Run("observation of another operation", func(t *testing.T) {
		useCatalog726(t, path, fixtureMenu726([]string{"new-option"}, nil, "set"))
		rejected(t, device726(), map[string]cty.Value{"new_option": str("x")}, "new-option")
	})
	t.Run("filtered reply", func(t *testing.T) {
		c := device726()
		c.rows = []MikrotikItem{{"status": "done", "private-key": "arbitrary-secret"}}
		state, _ := run(t, c, nil, map[string]cty.Value{"target": str("a")})
		if state.Attributes["status"] != "done" || state.Attributes["result_json"] != `[{"status":"done"}]` {
			t.Fatalf("state = %v", state.Attributes)
		}
		for k, v := range state.Attributes {
			if strings.Contains(v, "arbitrary-secret") {
				t.Fatalf("filtered reply stored in %s", k)
			}
		}
	})
	t.Run("removed input and command", func(t *testing.T) {
		old := newCatalogAction("/task/terminate", nil)
		c := device726()
		_, diags := apply726(t, old, nil, map[string]cty.Value{"arguments": args("id", "1")}, c)
		requireRejected726(t, diags, "id", build726)
		send := newCatalogAction("/iot/lora/send", nil)
		_, diags = apply726(t, send, nil, map[string]cty.Value{}, c)
		requireRejected726(t, diags, "/iot/lora/send", build726)
		if len(c.writes) != 0 {
			t.Fatalf("executed: %v", c.writes)
		}
		c.build = "7.25.3 (stable)"
		if _, diags := apply726(t, send, nil, map[string]cty.Value{}, c); diags.HasError() || len(c.writes) != 1 {
			t.Fatal("legacy command blocked", diags)
		}
	})
	t.Run("real catalog", func(t *testing.T) {
		useRecords726(t, routerOS726Reference)
		pem := newCatalogAction("/certificate/import", []api725Field{{Wire: "pem", Kind: "string"}})
		c := device726()
		_, diags := apply726(t, pem, nil, map[string]cty.Value{"pem": str("x")}, c)
		requireRejected726(t, diags, "pem", build726)
		if len(c.writes) != 0 {
			t.Fatal("unverified argument executed")
		}
		// Selector-free actions carry no App selector rule.
		free := newCatalogAction("/app/settings/remove-certificate", nil)
		if err := checkResourceDeclaration(free); err != nil {
			t.Fatal(err)
		}
		if _, diags := apply726(t, free, nil, map[string]cty.Value{}, c); diags.HasError() || len(c.writes) != 1 {
			t.Fatal(diags)
		}
	})
	t.Run("existing Fetch is not gated", func(t *testing.T) {
		useRecords726(t, routerOS726Reference)
		c := device726()
		_, diags := apply726(t, ResourceToolFetch(), nil, map[string]cty.Value{"url": str("https://example.test/"), "arguments": args("tls-version", "only-1.3")}, c)
		if diags.HasError() || len(c.writes) != 1 || c.writes[0]["tls-version"] != "only-1.3" {
			t.Fatal(diags, c.writes)
		}
	})

	t.Run("REST fixture", func(t *testing.T) {
		var mu sync.Mutex
		var executed []MikrotikItem
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path == "/rest/system/resource" {
				_, _ = w.Write([]byte(`{"board-name":"fixture-board"}`))
				return
			}
			if req.Method != http.MethodPost || req.URL.Path != "/rest/fixture/run" {
				t.Errorf("request = %s %s", req.Method, req.URL.Path)
			}
			var body MikrotikItem
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			mu.Lock()
			executed = append(executed, body)
			mu.Unlock()
			_, _ = w.Write([]byte(`[{"status":"done","private-key":"arbitrary-secret"}]`))
		}))
		defer srv.Close()
		c := &RestClient{ctx: context.Background(), HostURL: srv.URL, Transport: TransportREST, Build: build726, Client: srv.Client(), extra: &ExtraParams{}}
		_, diags := apply726(t, r, nil, map[string]cty.Value{"bad_option": str("x")}, c)
		requireRejected726(t, diags, "bad-option")
		if len(executed) != 0 {
			t.Fatalf("executed = %v", executed)
		}
		state, diags := apply726(t, r, nil, map[string]cty.Value{"new_flag": cty.False}, c)
		if diags.HasError() {
			t.Fatal(diags)
		}
		if len(executed) != 1 || !maps.Equal(executed[0], MikrotikItem{"new-flag": "no"}) || state.Attributes["result_json"] != `[{"status":"done"}]` {
			t.Fatalf("executed = %v, state = %v", executed, state.Attributes)
		}
	})
	t.Run("native API framing", func(t *testing.T) {
		c, commands := apiFixture726(t)
		_, diags := apply726(t, r, nil, map[string]cty.Value{"arguments": args("hidden", "x")}, c)
		requireRejected726(t, diags, "hidden")
		if got := commands(); len(got) != 0 {
			t.Fatalf("commands = %v", got)
		}
		if _, diags := apply726(t, r, nil, map[string]cty.Value{"new_flag": cty.False}, c); diags.HasError() {
			t.Fatal(diags)
		}
		if want := []string{"/system/resource/print", "/fixture/run =new-flag=no"}; !slices.Equal(commands(), want) {
			t.Fatalf("commands = %v", commands())
		}
	})
}
