package routeros

import (
	"context"
	"fmt"
	"maps"
	"math/rand"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/go-cty/cty/msgpack"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// staleIsFine are read-only attributes that change on their own, so a value from before the update is not wrong: "menu attribute".
var staleIsFine = []string{
	"/interface/bridge/port edge_port", // the spanning tree settles after the port is added, as the next two
	"/interface/bridge/port forwarding",
	"/interface/bridge/port learning",
	"/interface/ethernet running",
	"/interface/vlan running", "/interface/wireguard running",
	"/radius status",
	"/routing/bgp/vpn inactive", "/system/ntp/client status",
	"/certificate expires_after", // counts down
	"/system/ntp/client freq_drift", "/system/ntp/client synced_server", "/system/ntp/client synced_stratum", "/system/ntp/client system_offset",
	"/interface/bonding running",             // it follows the links of the slaves
	"/interface/pppoe-server running",        // an update disconnects the client for a moment
	"/interface/pppoe-server/server invalid", // a server that was just enabled can be invalid for a moment
	"/ip/dns cache_used",
	// The REST reply to a move without EUI-64 has ::/64 for an address from a pool now and then: in 22 of 48567 moves on 7.25.3 and
	// 7.26rc4. Reads shortly after the move of a new address can have it too. An address that was there for longer was the same as
	// before in each read after 28324 moves, so the plan keeps it. TestAccInterfaceIPv6AddressTest_eui64 has the updates that change it.
	"/ipv6/address address",
	// A DHCPv6 client starts to search on its own. RouterOS 7.25.3 reports a new rule as invalid for about a second.
	"/ipv6/dhcp-client status", "/ipv6/firewall/filter invalid", "/ipv6/firewall/mangle invalid",
	// CAPsMAN creates its certificates up to a second after the update. In a probe on 7.25.3 and 7.26rc4 no later change of its
	// settings changed the names.
	"/interface/wifi/capsman generated_ca_certificate",
	"/interface/wifi/capsman generated_certificate",
	"/caps-man/manager generated_ca_certificate",
	"/caps-man/manager generated_certificate",
}

// An update that leaves an old value in a read-only attribute fails the run. See ComputedWhen in tools/framework-parity/README.md.
func TestMain(m *testing.M) {
	var stale sync.Map
	schema.Stale = func(r *schema.Resource, attribute string) {
		if key := resourceMenu(r) + " " + attribute; !slices.Contains(staleIsFine, key) {
			stale.Store(key, true)
		}
	}
	if !slices.Contains([]string{"", "live", "record"}, sdkMode) {
		fmt.Fprintln(os.Stderr, "SDK can be live or record")
		os.Exit(1)
	}
	code := m.Run()
	stale.Range(func(key, _ any) bool {
		fmt.Fprintln(os.Stderr, "STALE", key)
		code = max(code, 1)
		return true
	})
	if sdkMode == "record" && code == 0 {
		if err := saveSDKRecord(); err != nil {
			fmt.Fprintln(os.Stderr, "the record of SDKv2 is not saved:", err)
			code = 1
		}
	}
	os.Exit(code)
}

// life is one object on a router of its own, served by one library. Unlike unsetCore it returns every error.
type life struct {
	t         *testing.T
	server    *routerServer
	router    *unsetRouter
	name      string
	r         *schema.Resource
	announced *tfprotov6.SchemaBlock
	state     cty.Value
	private   []byte
	said      []string // all the errors and warnings of the applies and reads
}

func newLife(t *testing.T, name, transport string, framework bool) *life {
	return newLifeOf(t, NewProvider(), name, transport, framework)
}

// newComparedLife is for the comparisons with SDKv2, see comparedProvider.
func newComparedLife(t *testing.T, name, transport string, framework bool) *life {
	return newLifeOf(t, comparedProvider(), name, transport, framework)
}

func newLifeOf(t *testing.T, p *schema.Provider, name, transport string, framework bool) *life {
	router := &unsetRouter{rows: map[string]MikrotikItem{"*1": {".id": "*1", "name": "7"}}}
	p.SetMeta(router.client(t, transport))
	served := servedNames{}
	if framework {
		served.resources = []string{name}
		p.ResourcesMap[name] = reportsPlanOrRouter(p.ResourcesMap[name])
	}
	server, err := newRouterServer(context.Background(), p, served)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := server.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err == nil {
		err = unsetErrors(resp.Diagnostics)
	}
	if err != nil {
		t.Fatal(err)
	}
	r := p.ResourcesMap[name]
	return &life{
		t: t, server: server, router: router, name: name, r: r, announced: resp.ResourceSchemas[name].Block,
		state: cty.NullVal(r.ImpliedType()),
	}
}

func (l *life) pack(value cty.Value) *tfprotov6.DynamicValue {
	packed, err := msgpack.Marshal(value, l.r.ImpliedType())
	if err != nil {
		l.t.Fatal(err)
	}
	return &tfprotov6.DynamicValue{MsgPack: packed}
}

func (l *life) unpack(packed *tfprotov6.DynamicValue) cty.Value {
	value, err := msgpack.Unmarshal(packed.MsgPack, l.r.ImpliedType())
	if err != nil {
		l.t.Fatal(err)
	}
	return value
}

func (l *life) validate(config cty.Value) error {
	resp, err := l.server.ValidateResourceConfig(context.Background(), &tfprotov6.ValidateResourceConfigRequest{
		TypeName: l.name, Config: l.pack(config),
		ClientCapabilities: &tfprotov6.ValidateResourceConfigClientCapabilities{WriteOnlyAttributesAllowed: true},
	})
	if err != nil {
		return err
	}
	return unsetErrors(resp.Diagnostics)
}

func (l *life) hear(diags []*tfprotov6.Diagnostic) {
	for _, d := range diags {
		l.said = append(l.said, d.Summary+": "+d.Detail)
	}
}

func (l *life) read() error {
	if l.state.IsNull() {
		return nil
	}
	resp, err := l.server.ReadResource(context.Background(), &tfprotov6.ReadResourceRequest{
		TypeName: l.name, CurrentState: l.pack(l.state), Private: l.private,
	})
	if err != nil {
		return err
	}
	l.hear(resp.Diagnostics)
	if err := unsetErrors(resp.Diagnostics); err != nil {
		return err
	}
	l.state, l.private = l.unpack(resp.NewState), resp.Private
	return nil
}

func (l *life) plan(config cty.Value) (action string, planned cty.Value, private []byte, err error) {
	proposed := config.AsValueMap()
	for _, a := range l.announced.Attributes {
		if a.Computed && proposed[a.Name].IsNull() && !l.state.IsNull() {
			proposed[a.Name] = l.state.GetAttr(a.Name)
		}
	}
	resp, err := l.server.PlanResourceChange(context.Background(), &tfprotov6.PlanResourceChangeRequest{
		TypeName: l.name, PriorState: l.pack(l.state), PriorPrivate: l.private, Config: l.pack(config),
		ProposedNewState: l.pack(cty.ObjectVal(proposed)),
	})
	if err != nil {
		return "", cty.NilVal, nil, err
	}
	if err := unsetErrors(resp.Diagnostics); err != nil {
		return "", cty.NilVal, nil, err
	}
	planned = l.unpack(resp.PlannedState)
	if !resp.UnsafeToUseLegacyTypeSystem { //nolint:staticcheck // SDKv2 sets it
		for _, refused := range refusedPlan(l.announced, l.state, config, planned) {
			l.t.Errorf("Terraform refuses the plan of %s: %s", l.name, refused)
		}
	} else if l.server.framework[l.name] {
		for _, lost := range flagged(l.r, l.announced, l.state, config, planned) {
			l.t.Errorf("the plan of %s: %s", l.name, lost)
		}
	}
	switch {
	case l.state.IsNull():
		action = "create"
	case planned.RawEquals(l.state):
		action = "nothing"
	case len(resp.RequiresReplace) != 0:
		action = "replace"
	default:
		action = "update"
	}
	return action, planned, resp.PlannedPrivate, nil
}

func (l *life) apply(planned cty.Value, private []byte, config cty.Value) error {
	resp, err := l.server.ApplyResourceChange(context.Background(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName: l.name, PriorState: l.pack(l.state), PlannedState: l.pack(planned), PlannedPrivate: private, Config: l.pack(config),
	})
	if err != nil {
		return err
	}
	l.state, l.private = l.unpack(resp.NewState), resp.Private
	l.hear(resp.Diagnostics)
	if err := unsetErrors(resp.Diagnostics); err != nil {
		return err
	}
	if !resp.UnsafeToUseLegacyTypeSystem { //nolint:staticcheck // SDKv2 sets it
		for _, refused := range refusedResult("", planned, l.state) {
			l.t.Errorf("Terraform refuses the result of %s: %s", l.name, refused)
		}
	} else if l.server.framework[l.name] {
		l.t.Errorf("the result of %s has UnsafeToUseLegacyTypeSystem, so Terraform does not check it", l.name)
	}
	return nil
}

// config returns a configuration with these arguments and nothing else.
func (l *life) config(arguments map[string]cty.Value) cty.Value {
	config := map[string]cty.Value{}
	for name, t := range l.r.ImpliedType().AttributeTypes() {
		config[name] = cty.NullVal(t)
		if s := l.r.Schema[name]; s != nil && isConfigurableBlock(s) {
			_, _, config[name] = samples(s, t)
		}
	}
	maps.Copy(config, arguments)
	return cty.ObjectVal(config)
}

func randomValue(random *rand.Rand, s *schema.Schema, t cty.Type) cty.Value {
	a, b, zero := samples(s, t)
	block, isBlock := s.Elem.(*schema.Resource)
	switch n := random.Intn(6); {
	case isBlock && n < 3 && !s.Required:
		return zero
	case isBlock:
		attributes := map[string]cty.Value{}
		for name, nested := range block.Schema {
			attributes[name] = cty.NullVal(nested.AttributeType())
		}
		for _, name := range slices.Sorted(maps.Keys(block.Schema)) {
			if nested := block.Schema[name]; !nested.ReadOnly() {
				attributes[name] = randomValue(random, nested, nested.AttributeType())
			}
		}
		if s.Type == schema.TypeSet {
			return cty.SetVal([]cty.Value{cty.ObjectVal(attributes)})
		}
		return cty.ListVal([]cty.Value{cty.ObjectVal(attributes)})
	case n < 2:
		return a
	case n == 2 || s.Required:
		return b
	case n == 3:
		return zero
	}
	return cty.NullVal(t)
}

// randomConfig changes about every fourth argument of prior.
func randomConfig(random *rand.Rand, r *schema.Resource, prior cty.Value) cty.Value {
	types := r.ImpliedType().AttributeTypes()
	config := map[string]cty.Value{}
	for _, name := range slices.Sorted(maps.Keys(types)) {
		s := r.Schema[name]
		switch {
		case s == nil, s.ReadOnly(), strings.HasPrefix(name, "___"):
			config[name] = cty.NullVal(types[name])
		case prior != cty.NilVal && (s.ForceNew && random.Intn(5) != 0 || random.Intn(4) != 0):
			config[name] = prior.GetAttr(name)
		default:
			config[name] = randomValue(random, s, types[name])
		}
	}
	return cty.ObjectVal(config)
}

// These do more than write an entry of a menu, which the router of the tests cannot answer. They have tests of their own.
var notInLifeTest = []string{
	"routeros_app", "routeros_container", "routeros_container_mounts", "routeros_ip_ipsec_key", "routeros_mac_bootstrap", "routeros_wireguard_keys",
}

// The router of the tests refuses every update of these, so only their plans are compared. RouterOS cannot change a
// routeros_user_manager_user_profile, so a change replaces it.
var noUpdateInLifeTest = []string{
	"routeros_interface_ethernet", "routeros_interface_ethernet_pon", "routeros_ip_ssh_known_hosts",
	"routeros_system_certificate_acme", "routeros_user_manager_user_profile",
}

// clearedByFramework are properties that only the Framework clears for an explicit [] in a block without another value. The SDK
// takes such a block for absent, so it sends nothing, and an earlier value stays on the router.
var clearedByFramework = map[string][]string{
	"routeros_routing_bgp_vpn":  {"export.route-targets", "import.route-targets"},
	"routeros_routing_bgp_evpn": {"export.route-targets", "import.route-targets"},
}

var testPort = regexp.MustCompile(`127\.0\.0\.1:\d+`)

// The same life of an object with both libraries: a create, two changes, and a plan without a change. Both have to plan the
// same action, send the same values and leave the same entry on the router. The Framework may plan nothing where an update by
// the SDK leaves the router as it was, or only writes a zero value that the router did not have.
func TestLivesAreTheSame(t *testing.T) {
	testClearProviderEnv(t)
	p := comparedProvider()
	steps, replaced := 0, 0
	for _, name := range comparedResources(p) {
		if isCommand(p.ResourcesMap[name]) || slices.Contains(notInLifeTest, name) {
			continue
		}
		t.Run(name, func(t *testing.T) {
			updates := 0
			start := func(in lifeInput, framework bool) *life {
				l := newComparedLife(t, name, in.Transport, framework)
				if in.Reset {
					l.resetRemoved()
				}
				if _, ok := rowSelectors[resourceMenu(l.r)]; ok {
					l.twoRows()
				}
				return l
			}
			cases := sdkCases(t, "lives", name, func(in lifeInput) (out []lifeStep) {
				l := start(in, false)
				for _, config := range in.Configs {
					step := l.record(argumentsOf(t, l.name, l.r, config))
					if out = append(out, step); step.Error != "" || step.Action == "replace" {
						break
					}
				}
				return out
			}, func(run func(lifeInput) []lifeStep) {
				lifeInputs(recordedDeclaration(t, name, p.ResourcesMap[name]), func(in lifeInput) { run(in) })
			})
			for seed, c := range cases {
				framework := start(c.In, true)
				for step, sdk := range c.Out {
					steps++
					action := sameStep(t, fmt.Sprintf("seed %d, step %d", seed, step), sdk, framework, argumentsOf(t, framework.name, framework.r, c.In.Configs[step]))
					switch action {
					case "update":
						updates++
					case "replace":
						replaced++
					}
					if action == "" || action == "replace" {
						break
					}
				}
			}
			if known := slices.Contains(noUpdateInLifeTest, name); updates == 0 != known && !t.Failed() {
				t.Errorf("%d updates, in noUpdateInLifeTest: %v", updates, known)
			}
		})
	}
	t.Logf("%d steps, %d replacements", steps, replaced)
}

type lifeInput struct {
	Transport string           `json:"transport"`
	Reset     bool             `json:"reset"`
	Configs   []recordedObject `json:"configs"`
}

// lifeStep is what one library did with one configuration.
type lifeStep struct {
	Error   string                  `json:"error,omitempty"`
	Action  string                  `json:"action"`
	Changes string                  `json:"changes,omitempty"`
	Sets    []MikrotikItem          `json:"sets,omitempty"`
	Rows    map[string]MikrotikItem `json:"rows"`
}

func lifeInputs(r *schema.Resource, run func(lifeInput)) {
	for seed := range 4 {
		random := rand.New(rand.NewSource(int64(seed)))
		next := func(prior cty.Value) cty.Value {
			config := randomConfig(random, r, prior)
			if selector, ok := rowSelectors[resourceMenu(r)]; ok {
				return withAttribute(config, selector, cty.StringVal([]string{"a", "b"}[random.Intn(2)]))
			}
			return config
		}
		first := next(cty.NilVal)
		second := next(first)
		third := next(second)
		run(lifeInput{testNames[seed%2], seed/2%2 == 1, []recordedObject{toRecord(first), toRecord(second), toRecord(third), toRecord(third)}})
	}
}

// onlyZerosMore says that a has the entries of b, and more only by properties like disabled=no, which mean that nothing is set.
func onlyZerosMore(a, b map[string]MikrotikItem) bool {
	for id, row := range a {
		for name, value := range row {
			if had, ok := b[id][name]; had != value && (ok || !slices.Contains([]string{"", "no", "false", "0"}, value)) {
				return false
			}
		}
		for name := range b[id] {
			if _, ok := row[name]; !ok {
				return false
			}
		}
	}
	return len(a) == len(b)
}

// record refreshes, plans and applies.
func (l *life) record(config cty.Value) (step lifeStep) {
	l.router.sets = nil
	err := l.read()
	if err == nil {
		var planned cty.Value
		var private []byte
		step.Action, planned, private, err = l.plan(config)
		if err == nil {
			step.Changes = changedNames(l.state, planned)
		}
		if err == nil && (step.Action == "create" || step.Action == "update") {
			err = l.apply(planned, private, config)
		}
	}
	step.Error, step.Sets, step.Rows = errorText(err), l.router.sets, map[string]MikrotikItem{}
	for id, row := range l.router.rows {
		step.Rows[id] = maps.Clone(row)
	}
	return step
}

// sameStep returns the action of both libraries, or nothing if they differ or fail.
func sameStep(t *testing.T, at string, sdk lifeStep, l *life, config cty.Value) string {
	framework := l.record(config)
	for _, property := range clearedByFramework[l.name] {
		drop := func(item, sdk MikrotikItem) {
			if _, ok := sdk[property]; !ok && item[property] == "" {
				delete(item, property)
			}
		}
		for id := range framework.Rows {
			drop(framework.Rows[id], sdk.Rows[id])
			drop(l.router.rows[id], sdk.Rows[id]) // or the next step has it again
		}
		for i := range min(len(framework.Sets), len(sdk.Sets)) {
			drop(framework.Sets[i], sdk.Sets[i])
		}
	}
	framework.Rows, framework.Sets = l.withoutNew(framework.Rows, framework.Sets)
	switch {
	case sdk.Error != framework.Error:
		t.Errorf("%s: error %q, SDK %q", at, framework.Error, sdk.Error)
	case sdk.Error != "":
	case sdk.Action == "update" && framework.Action == "nothing" && onlyZerosMore(sdk.Rows, framework.Rows):
		return "nothing" // the SDK plans null -> false, or an unknown read-only value, and changes nothing that counts on the router
	case sdk.Action != framework.Action:
		t.Errorf("%s: %s %.300s, SDK %s %.300s", at, framework.Action, framework.Changes, sdk.Action, sdk.Changes)
	case !reflect.DeepEqual(sdk.Sets, framework.Sets):
		t.Errorf("%s: sent %v, SDK %v", at, framework.Sets, sdk.Sets)
	case !onlyZerosMore(sdk.Rows, framework.Rows): // the values that were sent are the same
		t.Errorf("%s: the router has %v, SDK %v", at, framework.Rows, sdk.Rows)
	default:
		return framework.Action
	}
	return ""
}

// Terraform plans with the prior value of an element in ignore_changes and applies with the configuration as it is written.
func TestIgnoredMapElementIsNotSent(t *testing.T) {
	for _, transport := range testNames {
		l := newLife(t, "routeros_capsman_configuration", transport, true)
		config := func(frequency, width string) cty.Value {
			return l.config(map[string]cty.Value{"name": cty.StringVal("a"), "channel": stringMap(map[string]string{"frequency": frequency, "width": width})})
		}
		_, planned, private, err := l.plan(config("2412", "20mhz"))
		if err == nil {
			err = l.apply(planned, private, config("2412", "20mhz"))
		}
		if err == nil {
			_, planned, private, err = l.plan(config("2412", "40mhz"))
		}
		if err == nil {
			err = l.apply(planned, private, config("9999", "40mhz"))
		}
		if sent := l.router.sets[len(l.router.sets)-1]; err != nil || sent["channel.frequency"] == "9999" || sent["channel.width"] != "40mhz" {
			t.Errorf("%s: sent %v, error %v", transport, sent, err)
		}
	}
}

// Terraform compares the block with the configuration, although a change of it alone plans nothing. An imported object has none
// in the state.
func TestTimeoutsAreNoChange(t *testing.T) {
	provider, found := NewProvider(), 0
	for _, name := range slices.Sorted(maps.Keys(provider.ResourcesMap)) {
		if !provider.ResourcesMap[name].ImpliedType().HasAttribute("timeouts") {
			continue
		}
		found++
		for _, framework := range []bool{false, true} {
			l := newLife(t, name, "REST", framework)
			arguments, prior := map[string]cty.Value{}, map[string]cty.Value{"id": cty.StringVal("*1")}
			for attribute, s := range l.r.Schema {
				if s.Default != nil && !strings.HasPrefix(attribute, "___") {
					prior[attribute] = defaultOf(s, s.AttributeType())
				}
				if s.Required {
					arguments[attribute], _, _ = samples(s, s.AttributeType())
					prior[attribute] = arguments[attribute]
				}
			}
			timeouts := func(first, others cty.Value) cty.Value {
				values := map[string]cty.Value{}
				for i, operation := range slices.Sorted(maps.Keys(l.r.ImpliedType().AttributeType("timeouts").AttributeTypes())) {
					values[operation] = others
					if i == 0 {
						values[operation] = first
					}
				}
				return cty.ObjectVal(values)
			}
			null, a, b := cty.NullVal(cty.String), cty.StringVal("7m"), cty.StringVal("8m")
			none := cty.NullVal(l.r.ImpliedType().AttributeType("timeouts"))
			for change, tc := range map[string]struct{ before, configured cty.Value }{
				"none":                 {none, none},
				"same":                 {timeouts(a, a), timeouts(a, a)},
				"added, or imported":   {none, timeouts(a, a)},
				"changed":              {timeouts(a, a), timeouts(b, b)},
				"removed":              {timeouts(a, a), none},
				"one added":            {timeouts(null, a), timeouts(a, a)},
				"one changed":          {timeouts(a, a), timeouts(b, a)},
				"one removed":          {timeouts(a, a), timeouts(null, a)},
				"an empty block added": {none, timeouts(null, null)},
			} {
				prior["timeouts"], arguments["timeouts"] = tc.before, tc.configured
				l.state = l.config(prior)
				if action, _, _, err := l.plan(l.config(arguments)); err != nil || action != "nothing" {
					t.Errorf("%s, framework=%t, timeouts %s: %s, %v", name, framework, change, action, err)
				}
			}
		}
	}
	if found == 0 {
		t.Error("no resource has timeouts")
	}
}

func TestNullInListIsRefused(t *testing.T) {
	for _, framework := range []bool{false, true} {
		l := newLife(t, "routeros_system_ntp_client", "REST", framework)
		servers := cty.ListVal([]cty.Value{cty.StringVal("192.0.2.1"), cty.NullVal(cty.String)})
		config := l.config(map[string]cty.Value{"servers": servers})
		err := l.validate(config)
		if err == nil { // the SDK finds it in the plan
			_, _, _, err = l.plan(config)
		}
		if err == nil || !strings.Contains(err.Error(), "Null value found in list") {
			t.Errorf("framework %v: error %v", framework, err)
		}
	}
}

// ignore_changes = [name] puts the prior name into the configuration of the plan.
func TestIgnoredAttributeOfCustomizeDiff(t *testing.T) {
	l := newLife(t, "routeros_container_mounts", "REST", true)
	mount := func(arguments map[string]cty.Value) cty.Value {
		arguments["src"], arguments["dst"] = cty.StringVal("/a"), cty.StringVal("/b")
		return l.config(arguments)
	}
	l.state = mount(map[string]cty.Value{"id": cty.StringVal("*1"), "name": cty.StringVal("a"), "list": cty.StringVal("a")})
	_, planned, _, err := l.plan(mount(map[string]cty.Value{"name": cty.StringVal("a"), "list": cty.StringVal("b")}))
	if err != nil || planned.GetAttr("name").AsString() != "a" || planned.GetAttr("list").AsString() != "b" {
		t.Errorf("planned %#v, error %v", planned, err)
	}
}

// rowOf is an entry with a value for each attribute.
func rowOf(r *schema.Resource, id, name string) MikrotikItem {
	row := MikrotikItem{}
	for attribute, s := range r.Schema {
		if strings.HasPrefix(attribute, "___") || attribute == "id" || attribute == "dynamic" {
			continue
		}
		switch s.Type {
		case schema.TypeBool:
			row[wireName(r.Schema, attribute)] = "true"
		case schema.TypeInt, schema.TypeFloat:
			row[wireName(r.Schema, attribute)] = "7"
		case schema.TypeString:
			row[wireName(r.Schema, attribute)] = "7"
		default:
			row[wireName(r.Schema, attribute)] = "1,2"
		}
	}
	row[".id"], row["name"], row["dynamic"] = id, name, "false"
	return row
}

// resetRemoved sets reset_removed_attributes = true.
func (l *life) resetRemoved() {
	l.server.provider.SetMeta(resetTestClient{Client: l.server.provider.Meta().(Client), extra: &ExtraParams{ResetRemovedAttributes: true}})
}

func (l *life) twoRows() {
	l.router.rows = map[string]MikrotikItem{"*1": rowOf(l.r, "*1", "a"), "*2": rowOf(l.r, "*2", "b")}
}

// A change of a row selector makes what is not configured unknown. The other entry must not get zero values for it.
func TestOtherRowGetsNoZeroValues(t *testing.T) {
	tested := map[string]bool{}
	for name, r := range NewProvider().ResourcesMap {
		selector, ok := rowSelectors[resourceMenu(r)]
		if !ok || !isCompared(name) {
			continue
		}
		for _, transport := range testNames {
			t.Run(name+"/"+transport, func(t *testing.T) {
				life := func(in lifeInput, framework bool) []MikrotikItem {
					l := newComparedLife(t, name, in.Transport, framework)
					l.twoRows()
					for i, recorded := range in.Configs {
						l.router.sets = nil
						config := argumentsOf(t, l.name, l.r, recorded)
						_, planned, private, err := l.plan(config)
						if err == nil {
							err = l.apply(planned, private, config)
						}
						if err != nil {
							t.Fatalf("framework %v, config %d: %v", framework, i, err)
						}
						if err := l.read(); err != nil {
							t.Fatal(err)
						}
					}
					_, sets := l.withoutNew(nil, l.router.sets)
					return sets
				}
				in := lifeInput{Transport: transport}
				for _, row := range []string{"a", "b"} {
					config := map[string]cty.Value{selector: cty.StringVal(row)}
					l := newComparedLife(t, name, transport, true).asRecorded()
					for attribute, s := range l.r.Schema {
						if s.Required && attribute != selector {
							config[attribute], _, _ = samples(s, s.AttributeType())
						}
					}
					in.Configs = append(in.Configs, toRecord(l.config(config)))
				}
				for _, c := range sdkCases(t, "other row "+transport, name, func(in lifeInput) []MikrotikItem { return life(in, false) },
					func(run func(lifeInput) []MikrotikItem) { run(in) }) {
					if sent := life(c.In, true); len(c.Out) == 0 || !reflect.DeepEqual(c.Out, sent) {
						t.Errorf("sent %v, SDK %v", sent, c.Out)
					}
					tested[resourceMenu(r)] = true
				}
			})
		}
	}
	if len(tested) != len(rowSelectors) && !sdkIsPart {
		t.Errorf("tested only %v", tested)
	}
}

func TestVlanMacAddressFollowsTheInterface(t *testing.T) {
	// SDKv2 has the old address after an update over the API.
	for _, c := range []struct {
		transport string
		framework bool
	}{{"REST", false}, {"REST", true}, {"API", true}} {
		l := newLife(t, "routeros_interface_vlan", c.transport, c.framework)
		l.router.hook = func(_ string, arguments map[string]string) (string, bool) {
			if parent := arguments["interface"]; parent != "" {
				for _, row := range l.router.rows {
					row["mac-address"] = "mac of " + parent
				}
				arguments["mac-address"] = "mac of " + parent
			}
			return "", false
		}
		for _, parent := range []string{"ether1", "ether2"} {
			config := l.config(map[string]cty.Value{"name": cty.StringVal("a"), "vlan_id": cty.NumberIntVal(5), "interface": cty.StringVal(parent)})
			_, planned, private, err := l.plan(config)
			if err == nil {
				err = l.apply(planned, private, config)
			}
			if err != nil {
				t.Fatal(err)
			}
			if mac := l.state.GetAttr("mac_address"); !mac.RawEquals(cty.StringVal("mac of " + parent)) {
				t.Errorf("%+v: mac_address is %#v on %s", c, mac, parent)
			}
		}
	}
}

// The other entry does not print everything. What the first one had is no value of it.
func TestOtherRowKeepsNoReportedValue(t *testing.T) {
	for _, transport := range testNames {
		l := newLife(t, "routeros_ip_hotspot_service_port", transport, true)
		l.twoRows()
		delete(l.router.rows["*2"], "ports")
		for _, row := range []string{"a", "b"} {
			config := l.config(map[string]cty.Value{"name": cty.StringVal(row)})
			_, planned, private, err := l.plan(config)
			if err == nil {
				err = l.apply(planned, private, config)
			}
			if err != nil {
				t.Fatal(err)
			}
			if ports := l.state.GetAttr("ports"); ports.IsNull() != (row == "b") {
				t.Errorf("%s: ports of row %s is %#v", transport, row, ports)
			}
		}
	}
}

// A block that an update adds can have a value that only the router knows.
func TestUnknownValueInBlockIsRead(t *testing.T) {
	for _, transport := range testNames {
		l := newLife(t, "routeros_routing_bgp_connection", transport, true)
		l.router.always = MikrotikItem{"local.default-address": "192.0.2.1"}
		block := func(name string, values map[string]cty.Value) cty.Value {
			attributes := map[string]cty.Value{}
			for attribute, s := range l.r.Schema[name].Elem.(*schema.Resource).Schema {
				attributes[attribute] = cty.NullVal(s.AttributeType())
			}
			maps.Copy(attributes, values)
			return cty.ListVal([]cty.Value{cty.ObjectVal(attributes)})
		}
		values := map[string]cty.Value{"name": cty.StringVal("a"), "as": cty.StringVal("1")}
		for _, role := range []string{"", "ebgp"} {
			if role != "" {
				values["local"] = block("local", map[string]cty.Value{"role": cty.StringVal(role)})
			}
			_, planned, private, err := l.plan(l.config(values))
			if err == nil {
				err = l.apply(planned, private, l.config(values))
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		local := l.state.GetAttr("local").AsValueSlice()
		if len(local) != 1 || !local[0].GetAttr("default_address").RawEquals(cty.StringVal("192.0.2.1")) {
			t.Errorf("%s: local is %#v", transport, local)
		}
	}
}

// The reset of a removed attribute comes into the plan after the attributes that depend on it.
func TestResetMakesComputedWhenUnknown(t *testing.T) {
	forEachResetTransport(t, "routeros_interface_vlan", resetRemoved, nil, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
		core.router.hook = func(command string, arguments map[string]string) (string, bool) {
			if mtu := arguments["mtu"]; mtu != "" {
				core.router.always = MikrotikItem{"l2mtu": map[string]string{"1400": "11", "1500": "22"}[mtu]}
			}
			return "", false
		}
		config := unsetConfig{"name": cty.StringVal("a"), "vlan_id": cty.NumberIntVal(5), "interface": cty.StringVal("ether1"), "mtu": cty.StringVal("1400")}
		core.apply(config)
		if got := core.state.GetAttr("l2mtu"); !got.RawEquals(cty.NumberIntVal(11)) {
			t.Fatalf("l2mtu is %#v", got)
		}
		delete(config, "mtu")
		if planned, _ := core.plan(config); planned.GetAttr("l2mtu").IsKnown() {
			t.Errorf("mtu: %#v -> %#v, but the plan promises the old l2mtu", core.state.GetAttr("mtu"), planned.GetAttr("mtu"))
		}
		core.apply(config)
		if got := core.state.GetAttr("l2mtu"); !got.RawEquals(cty.NumberIntVal(22)) {
			t.Errorf("l2mtu is %#v after the reset", got)
		}
	})
}

// A reset cannot select another entry, so it needs no other unknown values.
func TestRowSelectorsAreNeverReset(t *testing.T) {
	for name, r := range NewProvider().ResourcesMap {
		if selector, ok := rowSelectors[resourceMenu(r)]; ok && !r.Schema[selector].Required {
			t.Errorf("%s: %s can be removed", name, selector)
		}
	}
}

// RouterOS prints an empty list of route targets as "". That is no target, and not one without a name.
func TestEmptyListInBlockSettles(t *testing.T) {
	for _, framework := range []bool{false, true} {
		l := newLife(t, "routeros_routing_bgp_vpn", "REST", framework)
		block := func(name string, targets ...cty.Value) cty.Value {
			attributes := map[string]cty.Value{}
			for attribute, s := range l.r.Schema[name].Elem.(*schema.Resource).Schema {
				attributes[attribute] = cty.NullVal(s.AttributeType())
			}
			attributes["route_targets"] = cty.SetValEmpty(cty.String)
			if len(targets) != 0 {
				attributes["route_targets"] = cty.SetVal(targets)
			}
			return cty.ListVal([]cty.Value{cty.ObjectVal(attributes)})
		}
		for _, imported := range []cty.Value{block("import", cty.StringVal("1:2")), block("import"), block("import", cty.StringVal(""))} {
			config := l.config(map[string]cty.Value{
				"name": cty.StringVal("a"), "route_distinguisher": cty.StringVal("1:1"), "export": block("export"), "import": imported,
			})
			_, planned, private, err := l.plan(config)
			if err == nil {
				err = l.apply(planned, private, config)
			}
			if err == nil {
				err = l.read()
			}
			if action, planned, _, planErr := l.plan(config); err != nil || planErr != nil || action != "nothing" {
				t.Errorf("framework %v: the next plan is %s %s, errors %v, %v", framework, action, changedNames(l.state, planned), err, planErr)
			}
		}
	}
}

// The record of what a configuration has set must not get an empty value that ignore_changes hides: its removal would unset
// what somebody else has set.
func TestIgnoredEmptyValueIsNotRecorded(t *testing.T) {
	for _, ignored := range []bool{true, false} {
		for _, framework := range []bool{false, true} {
			t.Run(fmt.Sprintf("ignored=%t/framework=%t", ignored, framework), func(t *testing.T) {
				l := newLife(t, "routeros_tool_netwatch", "REST", framework)
				arguments := map[string]cty.Value{"host": cty.StringVal("192.0.2.1"), "type": cty.StringVal("http-get")}
				if err := l.step(l.config(arguments)); err != nil {
					t.Fatal(err)
				}
				arguments["comment"] = cty.StringVal("a")
				seen := l.config(arguments) // Terraform plans with the value of the state
				arguments["http_codes"] = cty.StringVal("")
				config := l.config(arguments)
				if !ignored {
					seen = config
				}
				_, planned, private, err := l.plan(seen)
				if err == nil {
					err = l.apply(planned, private, config)
				}
				if err != nil {
					t.Fatal(err)
				}
				if got := slices.Contains(recordedKeys(l.private), "http_codes"); got == ignored {
					t.Errorf("recorded: %t, the record is %v", got, recordedKeys(l.private))
				}
			})
		}
	}
}

// The record keeps a removed argument that a change of its ComputedWhen makes unknown, so that a later
// reset_removed_attributes = true resets it.
func TestUnknownArgumentStaysInTheRecord(t *testing.T) {
	for _, transport := range testNames {
		for _, framework := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/framework=%t", transport, framework), func(t *testing.T) {
				l := newLife(t, "routeros_interface_bridge_port", transport, framework)
				hw := *l.r.Schema["hw"]
				hw.ComputedWhen = []string{"disabled"}
				l.r.Schema["hw"] = &hw
				step := func(arguments map[string]cty.Value) {
					t.Helper()
					maps.Copy(arguments, map[string]cty.Value{"bridge": cty.StringVal("b"), "interface": cty.StringVal("e")})
					l.router.sets = nil
					if err := l.step(l.config(arguments)); err != nil {
						t.Fatal(err)
					}
				}
				step(map[string]cty.Value{"hw": cty.False, "disabled": cty.True})
				step(map[string]cty.Value{"disabled": cty.False})
				if !slices.Contains(recordedKeys(l.private), "hw") {
					t.Errorf("the record is %v, want hw in it", recordedKeys(l.private))
				}
				l.resetRemoved()
				step(map[string]cty.Value{"disabled": cty.False})
				if len(l.router.sets) != 1 || l.router.sets[0]["hw"] != "yes" {
					t.Errorf("sent %v, want the default hw=yes", l.router.sets)
				}
				if slices.Contains(recordedKeys(l.private), "hw") {
					t.Errorf("the record is %v after the reset", recordedKeys(l.private))
				}
			})
		}
	}
}

// A DiffSuppressFunc can say that an empty value is not the same as none. Then an update has to save the empty value, as with
// SDKv2, but on its own it is no change.
func TestEmptyValueThatDiffersFromNoneIsSaved(t *testing.T) {
	for _, transport := range testNames {
		for _, framework := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/framework=%t", transport, framework), func(t *testing.T) {
				l := newLife(t, "routeros_interface_bridge_port", transport, framework)
				comment := *l.r.Schema["comment"]
				comment.DiffSuppressFunc = func(_, _, _ string, _ *schema.ResourceData) bool { return false }
				l.r.Schema["comment"] = &comment
				// Like the contents of a file, it is read only if the state has it.
				read := l.r.ReadContext
				l.r.ReadContext = func(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
					diags := read(ctx, d, m)
					if rawConfigAttr(d.GetRawState(), "comment").IsNull() {
						diags = append(diags, diag.FromErr(d.Set("comment", nil))...)
					}
					return diags
				}
				arguments := map[string]cty.Value{"bridge": cty.StringVal("b"), "interface": cty.StringVal("e"), "disabled": cty.True}
				if err := l.step(l.config(arguments)); err != nil {
					t.Fatal(err)
				}
				state := l.state.AsValueMap()
				state["comment"] = cty.NullVal(cty.String) // as after an import
				l.state = cty.ObjectVal(state)

				arguments["comment"] = cty.StringVal("")
				if action, _, _, err := l.plan(l.config(arguments)); err != nil || action != "nothing" {
					t.Errorf("the empty value alone: %s, %v", action, err)
				}
				arguments["disabled"] = cty.False
				_, planned, private, err := l.plan(l.config(arguments))
				if err == nil {
					err = l.apply(planned, private, l.config(arguments))
				}
				if err != nil {
					t.Fatal(err)
				}
				if got := l.state.GetAttr("comment"); !got.RawEquals(cty.StringVal("")) {
					t.Errorf("comment = %#v after the update, want an empty text", got)
				}
			})
		}
	}
}
