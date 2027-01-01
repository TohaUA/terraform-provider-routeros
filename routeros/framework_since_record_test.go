package routeros

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/go-cty/cty/convert"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

type sinceKind string

const (
	isNew     sinceKind = "new"
	isChanged sinceKind = "changed"
	isRemoved sinceKind = "removed"
)

// sinceRecord names what is not as in the record of SDKv2: "resource", "resource attribute" or "resource block.attribute". For
// a new attribute, one line is enough:
//
//	"routeros_ip_pool example": {kind: isNew, reason: "RouterOS 7.27 has it"},
var sinceRecord = map[string]changeSinceRecord{
	"routeros_container_envs ___skip___":       {kind: isNew, reason: "internal"},
	// Terraform 1.17.3 shows "(write-only attribute)" for it in a plan, although it is not Sensitive.
	"routeros_container_envs value_wo":         {kind: isNew, reason: "a secret stays out of the plan and the state", test: "TestContainerEnvSecret"},
	"routeros_container_envs value_wo_version": {kind: isNew, reason: "a secret stays out of the plan and the state", test: "TestContainerEnvSecret"},
	"routeros_container_envs value": {kind: isChanged, reason: "value_wo can take its place", test: "TestContainerEnvUpgrade",
		was: func(s *schema.Schema) { s.Required, s.Optional, s.ExactlyOneOf = true, false, nil }},
	"routeros_interface_wifi_network steering_transition_request_count": {
		kind: isChanged, reason: "RouterOS also has the value unlimited", test: "TestWifiNetworkTransitionCount",
		was: func(s *schema.Schema) { s.Type, s.ValidateFunc = schema.TypeInt, nil },
	},
	"routeros_container tmpfs": {
		kind: isChanged, reason: "a short form is the same as the reported one", test: "TestContainerTmpfsForms", was: suppressedBy(notConfigured),
	},
	"routeros_interface_ethernet_pon olt_max_mtu": {kind: isChanged, reason: "deprecated, because RouterOS 7.26 refuses it",
		was: func(s *schema.Schema) { s.Deprecated = "" }},
	"routeros_interface_ethernet_pon status": {kind: isChanged, reason: "deprecated, because RouterOS 7.26 refuses it",
		was: func(s *schema.Schema) { s.Deprecated = "" }},
	"routeros_interface_ethernet_switch cpu_flow_control": onByDefault,
	"routeros_interface_vxlan_vteps port": {kind: isChanged, reason: "deprecated, because RouterOS does not have it",
		was: func(s *schema.Schema) { s.Deprecated = "" }},
	"routeros_ip_cloud ddns_enabled": {
		kind: isChanged, reason: "the router always has a value, and refuses an empty one", test: "TestIpCloudWithoutDDNS", was: suppressedBy(BoolishStringEqual),
	},
	"routeros_ip_cloud update_time": {
		kind: isChanged, reason: "RouterOS prints yes as true", test: "TestOtherFormIsNoChange", was: suppressedBy(AlwaysPresentNotUserProvided),
	},
	"routeros_ip_dhcp_client_option raw_value": {kind: isChanged, reason: "deprecated, because RouterOS refuses it",
		was: func(s *schema.Schema) { s.Deprecated = "" }},
	"routeros_ip_dhcp_relay delay_threshold": {
		kind: isChanged, reason: "RouterOS prints 0s as none", test: "TestOtherFormIsNoChange", was: suppressedBy(TimeEqual),
	},
	"routeros_ip_dhcp_server allow_dual_stack_queue":       onByDefault,
	"routeros_ip_dhcp_server conflict_detection":           onByDefault,
	"routeros_ip_dhcp_server use_framed_as_classless":      onByDefault,
	"routeros_ip_dhcp_server_lease allow_dual_stack_queue": onByDefault,
	"routeros_ip_dns_forwarders verify_doh_cert":           onByDefault,
	"routeros_ip_firewall_connection_tracking loose_tcp_tracking": {
		kind: isChanged, reason: "RouterOS prints yes as true", test: "TestOtherFormIsNoChange", was: suppressedBy(AlwaysPresentNotUserProvided),
	},
	"routeros_ip_hotspot_user_profile add_mac_cookie": onByDefault,
	"routeros_ip_ipsec_peer address": {
		kind: isChanged, reason: "RouterOS adds /32 or /128", test: "TestOtherFormIsNoChange", was: suppressedBy(nil),
	},
	"routeros_ip_upnp show_dummy_rule": onByDefault,
	"routeros_ipv6_address address": {
		kind: isChanged, reason: "RouterOS takes 64 for an address without a prefix length", test: "TestIPv6AddressWithoutLengthIsA64",
		was: func(s *schema.Schema) {
			suppress := s.DiffSuppressFunc
			s.DiffSuppressFunc = func(k, old, new string, d *schema.ResourceData) bool {
				return suppress(k, old, new, d) && (old == new || strings.Contains(new, "/") || strings.HasSuffix(old, new))
			}
		},
	},
	"routeros_ipv6_address advertise":                  onByDefault,
	"routeros_ipv6_dhcp_client rapid_commit":           onByDefault,
	"routeros_ipv6_dhcp_server allow_dual_stack_queue": onByDefault,
	"routeros_queue_type fq_codel_ecn":                 onByDefault,
	"routeros_routing_id ___unset___": {kind: isNew, reason: "RouterOS refuses an empty ID",
		was: func(s *schema.Schema) { s.Default = "" }},
	"routeros_system_led ___ts___": {kind: isNew, reason: "RouterOS has modem-signal-threshold, and not the misspelled name",
		was: func(s *schema.Schema) { s.Default = "" }},
	"routeros_system_logging_action remember": onByDefault,
	"routeros_system_user_sshkeys comment": {kind: isChanged, reason: "RouterOS cannot change a key",
		was: func(s *schema.Schema) { s.ForceNew = false }},
	"routeros_system_user_sshkeys user": {kind: isChanged, reason: "RouterOS cannot change a key",
		was: func(s *schema.Schema) { s.ForceNew = false }},
	"routeros_wifi_cap ___unset___": {kind: isChanged, reason: "RouterOS ignores an empty slaves-datapath",
		was: func(s *schema.Schema) { *s = *PropSetUnsetFields("mld_datapath") }},
}

var onByDefault = changeSinceRecord{
	kind: isChanged, reason: "it is on by default, and a plan without the argument switched it off", test: "TestSwitchThatIsOnByDefaultStaysOn",
	was: suppressedBy(nil),
}

func suppressedBy(suppress schema.SchemaDiffSuppressFunc) func(*schema.Schema) {
	return func(s *schema.Schema) { s.DiffSuppressFunc = suppress }
}

type changeSinceRecord struct {
	kind    sinceKind
	reason  string
	release string // of a removed one: the release that no longer has it

	// Two values for the tests, if the resource refuses the usual ones, such as "7" and "8". Only in the entry of an attribute.
	samples []cty.Value
	// The test that checks a new or changed one, if TestNewSinceRecord cannot.
	test string
	// was makes the declaration that SDKv2 had, from the present one, or from an empty one if it is removed.
	was func(s *schema.Schema)
}

const sinceRecordPlace = "sinceRecord in routeros/framework_since_record_test.go"

// changeOf returns the entry of an attribute, or that of its whole block or resource, if that is new or removed.
func changeOf(name, attribute string) (changeSinceRecord, bool) {
	if change, ok := sinceRecord[name+" "+attribute]; ok {
		return change, true
	}
	block, _, _ := strings.Cut(attribute, ".")
	if change, ok := sinceRecord[name+" "+block]; ok && change.kind != isChanged {
		return change, true
	}
	change, ok := sinceRecord[name]
	return change, ok
}

// comparedProvider has the resources as SDKv2 had them, apart from what is new.
func comparedProvider() *schema.Provider {
	p := NewProvider()
	for _, key := range slices.Sorted(maps.Keys(sinceRecord)) { // a block comes before what is in it
		name, attribute, _ := strings.Cut(key, " ")
		if r, change := p.ResourcesMap[name], sinceRecord[key]; r != nil && change.was != nil {
			attributes := r.Schema
			if block, nested, ok := strings.Cut(attribute, "."); ok {
				attributes, attribute = r.Schema[block].Elem.(*schema.Resource).Schema, nested
			}
			before := schema.Schema{}
			if s := attributes[attribute]; s != nil {
				before = *s
			}
			change.was(&before)
			attributes[attribute] = &before
		}
	}
	// The record has new users without a password, which are refused now. TestUserWithoutPassword has that.
	user := p.ResourcesMap["routeros_system_user"]
	user.CustomizeDiff, user.CreateContext = nil, DefaultCreate(user.Schema)
	return p
}

// asRecorded returns the life only to make the inputs of a comparison. It does not know what is newer than the record, so the
// inputs stay the recorded ones.
func (l *life) asRecorded() *life {
	return &life{t: l.t, name: l.name, r: recordedDeclaration(l.t, l.name, l.r)}
}

func recordedDeclaration(t *testing.T, name string, r *schema.Resource) *schema.Resource {
	t.Helper()
	fresh := newAttributes(t, name, r)
	if len(fresh) == 0 {
		return r
	}
	var without func(prefix string, r *schema.Resource) *schema.Resource
	without = func(prefix string, r *schema.Resource) *schema.Resource {
		old := *r
		old.Schema = map[string]*schema.Schema{}
		for attribute, s := range r.Schema {
			if slices.Contains(fresh, prefix+attribute) {
				continue
			}
			known := *s
			for _, others := range []*[]string{&known.ComputedWhen, &known.ConflictsWith, &known.RequiredWith, &known.ExactlyOneOf, &known.AtLeastOneOf} {
				*others = slices.DeleteFunc(slices.Clone(*others), func(other string) bool {
					return slices.Contains(fresh, strings.ReplaceAll(other, ".0.", "."))
				})
			}
			if block, ok := s.Elem.(*schema.Resource); ok {
				known.Elem = without(prefix+attribute+".", block)
			}
			old.Schema[attribute] = &known
		}
		return &old
	}
	return without("", r)
}

func find(r *schema.Resource, attribute string) *schema.Schema {
	block, nested, ok := strings.Cut(attribute, ".")
	s := r.Schema[block]
	if ok && s != nil {
		if elem, isBlock := s.Elem.(*schema.Resource); isBlock {
			return elem.Schema[nested]
		}
		return nil
	}
	return s
}

func TestSinceRecordIsTrue(t *testing.T) {
	record, err := sdkRecord()
	if err != nil {
		t.Fatal(err)
	}
	resources := NewProvider().ResourcesMap
	for key, change := range sinceRecord {
		name, attribute, isAttribute := strings.Cut(key, " ")
		served, recorded := resources[name] != nil, record[name] != nil
		if isAttribute {
			served = served && find(resources[name], attribute) != nil
			recorded = recorded && slices.Contains(record[name].Attributes, attribute)
		}
		// A new resource can have entries for its attributes too, for example with samples.
		switch {
		case change.reason == "":
			t.Errorf("%s in sinceRecord has no reason", key)
		case change.kind == isNew && (!served || recorded):
			t.Errorf("%s is new in sinceRecord: the provider has it: %t, SDKv2 had it: %t", key, served, recorded)
		case change.kind == isChanged && (!served || !recorded || !isAttribute || change.was == nil):
			t.Errorf("%s is changed in sinceRecord, so both have to have it (provider %t, SDKv2 %t), and it needs was", key, served, recorded)
		case change.kind == isRemoved && (served || !recorded || change.release == "" || isAttribute && change.was == nil):
			t.Errorf("%s is removed in sinceRecord, so only SDKv2 has it (provider %t, SDKv2 %t), and it needs release, and was for an attribute", key, served, recorded)
		case !slices.Contains([]sinceKind{isNew, isChanged, isRemoved}, change.kind):
			t.Errorf("%s in sinceRecord has the kind %q", key, change.kind)
		case len(change.samples) != 0 && (len(change.samples) != 2 || !isAttribute):
			t.Errorf("%s in sinceRecord needs two samples or none, and only an attribute has them", key)
		case change.test != "" && !hasTest(t, change.test):
			t.Errorf("%s in sinceRecord names the test %s, which does not exist", key, change.test)
		}
	}
}

func hasTest(t *testing.T, name string) bool {
	files, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(files, func(file string) bool {
		text, err := os.ReadFile(file) //nolint:gosec // a test of this package
		if err != nil {
			t.Fatal(err)
		}
		return strings.Contains(string(text), "\nfunc "+name+"(")
	})
}

// These are not new. They show that the checks for new attributes work while sinceRecord is empty.
var checkedLikeNew = []string{
	"routeros_ip_pool comment", "routeros_ip_pool next_pool", "routeros_interface_vlan vlan_id", "routeros_interface_vlan running",
	"routeros_interface_bridge_port hw", "routeros_routing_bgp_vpn export.filter_chain", "routeros_ppp_secret password", "routeros_ppp_secret password_wo_version",
	"routeros_wifi_configuration channel",
}

// SDKv2 never had a new attribute, so there is nothing to compare it with. It has to be consistent: it reaches the router, a second
// plan is empty, and so on.
func TestNewSinceRecord(t *testing.T) {
	testClearProviderEnv(t)
	resources := NewProvider().ResourcesMap
	check := map[string]changeSinceRecord{}
	for _, key := range checkedLikeNew {
		name, attribute, _ := strings.Cut(key, " ")
		if change, _ := changeOf(name, attribute); change.kind == isRemoved {
			continue
		}
		if resources[name] == nil || find(resources[name], attribute) == nil {
			t.Fatalf("there is no %s", key)
		}
		check[key] = changeSinceRecord{}
	}
	for key, change := range sinceRecord {
		name, attribute, isAttribute := strings.Cut(key, " ")
		switch r := resources[name]; {
		case r == nil || change.kind == isRemoved || change.test != "":
		default:
			for _, path := range attributePaths(r.Schema, "") {
				inBlock := change.kind == isNew && strings.HasPrefix(path, attribute+".")
				if isAttribute && path != attribute && !inBlock {
					continue
				}
				attribute := path
				if own, ok := sinceRecord[name+" "+attribute]; attribute != "id" && !strings.HasPrefix(attribute, "___") && (!ok || own.test == "") {
					check[name+" "+attribute] = own
				}
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(check)) {
		name, attribute, _ := strings.Cut(key, " ")
		for _, transport := range testNames {
			for _, reset := range []bool{false, true} {
				if err := checkNew(t, name, attribute, transport, reset, check[key].samples); err != nil {
					t.Errorf("%s over %s, reset_removed_attributes %t: %v\nIf the provider is right, for example because the attribute needs "+
						"another one, write a test for it and name it in %s:\n\t%q: {kind: isNew, reason: \"...\", test: \"Test...\"},",
						key, transport, reset, err, sinceRecordPlace, key)
				}
			}
		}
	}
	t.Logf("checked %d attributes, %d of them of old resources to test this test", len(check), len(checkedLikeNew))
}

func checkNew(t *testing.T, name, attribute, transport string, reset bool, chosen []cty.Value) error {
	l := newLife(t, name, transport)
	if reset {
		l.resetRemoved()
	}
	s, block := find(l.r, attribute), ""
	if s == nil { // a block in a block
		return fmt.Errorf("this test cannot check it")
	}
	if before, _, ok := strings.Cut(attribute, "."); ok {
		block = before
	}
	if isCommand(l.r) || slices.Contains(notInLifeTest, name) || slices.Contains(noUpdateInLifeTest, name) || block != "" && s.ReadOnly() {
		return fmt.Errorf("this test cannot check it")
	}
	if s.ReadOnly() {
		return l.checkReadOnly(attribute)
	}

	if s.WriteOnly && !s.Sensitive {
		return fmt.Errorf("it is write-only, so it has to be Sensitive too, or it is printed")
	}
	a, b, _ := samples(s, s.AttributeType())
	switch {
	case s.Sensitive && s.Type == schema.TypeString:
		a, b = cty.StringVal("first-secret"), cty.StringVal("other-secret")
	case s.Sensitive && s.AttributeType() == cty.List(cty.String):
		a, b = cty.ListVal([]cty.Value{cty.StringVal("first-secret")}), cty.ListVal([]cty.Value{cty.StringVal("other-secret")})
	case s.Sensitive && s.AttributeType() == cty.Set(cty.String):
		a, b = textSet("first-secret"), textSet("other-secret")
	case s.Sensitive && s.AttributeType() == cty.Map(cty.String):
		a, b = stringMap(map[string]string{"k": "first-secret"}), stringMap(map[string]string{"k": "other-secret"})
	case s.Sensitive && s.AttributeType() == cty.Number:
		a, b = cty.NumberIntVal(7654), cty.NumberIntVal(8765)
	}
	if elem, ok := s.Elem.(*schema.Resource); ok {
		a, b = blockSamples(name, attribute, s, elem)
	}
	if len(chosen) == 2 {
		a, b = chosen[0], chosen[1]
	}
	config := func(value cty.Value, version int64) cty.Value { // value can be null
		arguments := map[string]cty.Value{}
		for other, o := range l.r.Schema {
			if o.Required {
				arguments[other], _, _ = samples(o, o.AttributeType())
			}
			if s.WriteOnly && strings.HasSuffix(other, "_wo_version") {
				arguments[other] = cty.NumberIntVal(version)
			}
		}
		if block == "" {
			arguments[attribute] = value
			return l.failedConfig(arguments)
		}
		inside := map[string]cty.Value{}
		for nested, o := range l.r.Schema[block].Elem.(*schema.Resource).Schema {
			if inside[nested] = cty.NullVal(o.AttributeType()); o.Required {
				inside[nested], _, _ = samples(o, o.AttributeType())
			}
		}
		inside[strings.TrimPrefix(attribute, block+".")] = value
		if arguments[block] = cty.ListVal([]cty.Value{cty.ObjectVal(inside)}); l.r.Schema[block].Type == schema.TypeSet {
			arguments[block] = cty.SetVal([]cty.Value{cty.ObjectVal(inside)})
		}
		return l.failedConfig(arguments)
	}
	first, second, without := config(a, 7), config(b, 8), config(cty.NullVal(s.AttributeType()), 9)
	others := l.validate(without) // the usual value of a required argument can be wrong too, which does not matter here
	for _, tried := range []cty.Value{first, second} {
		if err := l.validate(tried); err != nil && (others == nil || strings.Contains(err.Error(), attribute)) {
			return fmt.Errorf("the resource refuses the values of this test: %w. If it takes others, add two of them in %s:\n\t%q: {kind: isNew, "+
				"reason: \"...\", samples: []cty.Value{..., ...}},", err, sinceRecordPlace, name+" "+attribute)
		}
	}
	// settled applies, and returns what the router has then. The next plan has to be empty, also after a read.
	settled := func(what string, config cty.Value) (string, error) {
		err := l.step(config)
		if err == errReplaced { //nolint:errorlint // Terraform makes a new object
			l.startEmpty()
			err = l.step(config)
		}
		if err != nil {
			return "", fmt.Errorf("%s: %w", what, err)
		}
		for _, after := range []string{"", " and a read"} {
			action, planned, _, err := l.plan(config)
			if err != nil {
				return "", fmt.Errorf("the plan after it is %s%s: %w", what, after, err)
			}
			if s.WriteOnly && block == "" && !planned.GetAttr(attribute).IsNull() {
				return "", fmt.Errorf("the plan has the write-only value")
			}
			// Another attribute can have a change of its own, which is not what this test is about.
			if top, _, _ := strings.Cut(attribute, "."); action != "nothing" && !planned.GetAttr(top).RawEquals(l.state.GetAttr(top)) {
				return "", fmt.Errorf("after it is %s%s, the next plan is not empty: %s", what, after, action)
			}
			if err := l.read(); err != nil {
				return "", err
			}
		}
		return l.onRouter(attribute), nil
	}

	unset := l.onRouter(attribute)
	if l.startEmpty(); !s.Required {
		var err error
		if unset, err = settled("not there", without); err != nil {
			return err
		}
	}
	l.startEmpty()
	one, err := settled("set", first)
	if err != nil {
		return err
	}
	isSent := !isWriteOnlyVersionAttr(l.r.Schema, attribute) && !slices.Contains(providerOnly, attribute)
	if s.WriteOnly && block == "" && !l.state.GetAttr(attribute).IsNull() {
		return fmt.Errorf("the state has the write-only value")
	}
	imported := map[string]cty.Value{"id": l.state.GetAttr("id")}
	two, err := settled("changed", second)
	if err != nil {
		return err
	}
	if isSent && one == unset && two == unset {
		return fmt.Errorf("it does not reach the router")
	}
	if s.WriteOnly && two == one && !slices.ContainsFunc(slices.Collect(maps.Keys(l.r.Schema)), func(other string) bool { return isWriteOnlyVersionAttr(l.r.Schema, other) }) {
		return fmt.Errorf("a change does not reach the router: a write-only attribute needs another one with its version, see PropWriteOnlyVersion")
	}
	if isSent && two == one {
		return fmt.Errorf("a change does not reach the router")
	}
	if !s.Required {
		removed, had := b, two
		if s.Type == schema.TypeBool && s.Default != true { // false can mean the same as not there
			if removed, had = a, one; one != two {
				if _, err := settled("set again", first); err != nil {
					return err
				}
			}
		}
		left, err := settled("removed", without)
		if err != nil {
			return err
		}
		canReset := s.Default != nil && !defaultOf(s, s.AttributeType()).RawEquals(removed)
		if s.Default == nil && reset && block == "" && s.Type != schema.TypeMap && !s.WriteOnly {
			reset, ok := resetOf(l.r, attribute, removed)
			canReset = ok && !reset.planned.RawEquals(removed) && !neverResets(resourceMenu(l.r), wireName(l.r.Schema, attribute))
		}
		if isPlain := s.DiffSuppressFunc == nil && !s.Computed && !s.WriteOnly && s.Default == nil; isSent && left == had && (canReset || isPlain) {
			return fmt.Errorf("a removal leaves it on the router")
		}
	}

	if !s.WriteOnly {
		l.startEmpty()
		if err := l.step(first); err != nil {
			return err
		}
		l.state, l.private = l.config(imported), nil
		if _, err := settled("imported", first); err != nil {
			return err
		}
	}
	if s.Sensitive {
		l.startEmpty()
		hook := l.router.hook
		l.router.hook = func(command string, _ map[string]string) (string, bool) {
			return "refused by the test", command == "add" || command == "set"
		}
		err := l.step(first)
		if l.router.hook = hook; err == nil {
			return fmt.Errorf("a create that the router refuses has no error")
		}
	}
	for failure, fail := range failures {
		l.startEmpty()
		if err := l.failedLife(first, second, fail, true); err != nil {
			if err == errReplaced || err == errNoFailure || err == errNotRefused && !isSent { //nolint:errorlint // no update
				continue
			}
			if err == errNotRefused { //nolint:errorlint // it is this one
				return fmt.Errorf("an update that the router refuses has no error")
			}
			return fmt.Errorf("the update is tried again after %s: %w", failure, err)
		}
		if got := l.onRouter(attribute); got != two {
			return fmt.Errorf("the update is tried again after %s, and does not reach the router", failure)
		}
	}
	leaks := func(_ cty.Path, value cty.Value) (bool, error) {
		text, err := convert.Convert(value, cty.String)
		if err == nil && slices.ContainsFunc(l.said, func(said string) bool { return strings.Contains(said, text.AsString()) }) {
			return false, fmt.Errorf("an error or a warning has the secret in it")
		}
		return true, nil
	}
	if s.Sensitive {
		if err := cty.Walk(a, leaks); err != nil {
			return err
		}
		return cty.Walk(b, leaks)
	}
	return nil
}

// blockSamples are samples of a whole block, with the samples of the entries of what is in it.
func blockSamples(name, block string, s *schema.Schema, elem *schema.Resource) (cty.Value, cty.Value) {
	first, second := map[string]cty.Value{}, map[string]cty.Value{}
	for nested, o := range elem.Schema {
		first[nested], second[nested], _ = samples(o, o.AttributeType())
		switch entry := sinceRecord[name+" "+block+"."+nested]; {
		case len(entry.samples) == 2:
			first[nested], second[nested] = entry.samples[0], entry.samples[1]
		case o.ReadOnly() || o.WriteOnly || entry.test != "":
			first[nested], second[nested] = cty.NullVal(o.AttributeType()), cty.NullVal(o.AttributeType())
		}
	}
	if a, b := cty.ObjectVal(first), cty.ObjectVal(second); s.Type != schema.TypeSet {
		return cty.ListVal([]cty.Value{a}), cty.ListVal([]cty.Value{b})
	} else {
		return cty.SetVal([]cty.Value{a}), cty.SetVal([]cty.Value{b})
	}
}

// startEmpty is start with entries that have only a name.
func (l *life) startEmpty() {
	l.start()
	for _, row := range l.router.rows {
		maps.DeleteFunc(row, func(property, _ string) bool {
			return !slices.Contains([]string{".id", KeyName, "default-name", "interface-type"}, property)
		})
	}
}

// onRouter returns what the router has for an attribute. It can be a secret, so do not print it.
func (l *life) onRouter(attribute string) string {
	wire, found := wireName(l.r.Schema, attribute), MikrotikItem{}
	id := "*1"
	if l.state.IsNull() {
		return fmt.Sprint(found)
	}
	if state := l.state.GetAttr("id"); state.IsKnown() && !state.IsNull() && l.router.rows[state.AsString()] != nil {
		id = state.AsString()
	}
	for property, value := range l.router.rows[id] {
		if (property == wire || strings.HasPrefix(property, wire+".")) && value != "" {
			found[property] = value
		}
	}
	return fmt.Sprint(found)
}

func (l *life) checkReadOnly(attribute string) error {
	arguments := map[string]cty.Value{}
	for other, o := range l.r.Schema {
		if o.Required {
			arguments[other], _, _ = samples(o, o.AttributeType())
		}
	}
	config := l.failedConfig(arguments)
	wire := wireName(l.r.Schema, attribute)
	report := func(round int) { l.router.always = MikrotikItem{wire: reportedValues(l.r, round)[wire]} }
	var seen []cty.Value
	l.startEmpty()
	for round := range 2 {
		report(round)
		if err := l.step(config); err != nil {
			return err
		}
		if err := l.read(); err != nil {
			return err
		}
		seen = append(seen, l.state.GetAttr(attribute))
	}
	canDiffer := reportedValues(l.r, 0)[wire] != reportedValues(l.r, 1)[wire]
	if seen[0].IsNull() || canDiffer && seen[0].RawEquals(seen[1]) {
		return fmt.Errorf("the state does not have what the router reports")
	}
	for _, trigger := range l.r.Schema[attribute].ComputedWhen {
		l.startEmpty()
		report(0)
		if err := l.step(config); err != nil {
			return err
		}
		by := l.r.Schema[trigger]
		first, second, _ := samples(by, by.AttributeType())
		if arguments[trigger] = first; by.Required {
			arguments[trigger] = second
		}
		changed := l.failedConfig(arguments)
		delete(arguments, trigger)
		if by.Required {
			arguments[trigger] = first
		}
		_, planned, private, err := l.plan(changed)
		if err != nil {
			return err
		}
		if planned.GetAttr(attribute).IsKnown() {
			return fmt.Errorf("a change of %s does not make it unknown", trigger)
		}
		report(1)
		if err := l.apply(planned, private, changed); err != nil {
			return err
		}
		if got := l.state.GetAttr(attribute); !got.RawEquals(seen[1]) {
			return fmt.Errorf("after a change of %s the state does not have what the router reports", trigger)
		}
	}
	return nil
}
