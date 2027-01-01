package routeros

import (
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// RouterOS prints these values in another form than the configured one. The reported forms are those of 7.25.3 and 7.26rc4.
func TestOtherFormIsNoChange(t *testing.T) {
	for _, tc := range []struct {
		resource, attribute, configured, reported string
		same                                      bool
	}{
		{"routeros_ip_firewall_connection_tracking", "loose_tcp_tracking", "yes", "true", true},
		{"routeros_ip_firewall_connection_tracking", "loose_tcp_tracking", "no", "false", true},
		{"routeros_ip_firewall_connection_tracking", "loose_tcp_tracking", "yes", "false", false},
		{"routeros_ip_cloud", "update_time", "yes", "true", true},
		{"routeros_ip_cloud", "update_time", "no", "false", true},
		{"routeros_ip_cloud", "update_time", "no", "true", false},
		{"routeros_ip_cloud", "ddns_enabled", "true", "yes", true},
		{"routeros_ip_cloud", "ddns_enabled", "yes", "auto", false},
		{"routeros_ip_ipsec_peer", "address", "192.0.2.1", "192.0.2.1/32", true},
		{"routeros_ip_ipsec_peer", "address", "2001:db8::1", "2001:db8::1/128", true},
		{"routeros_ip_ipsec_peer", "address", "2001:DB8:0::2/128", "2001:db8::2/128", true},
		{"routeros_ip_ipsec_peer", "address", "192.0.2.1", "192.0.2.2/32", false},
		{"routeros_ip_ipsec_peer", "address", "fe80::1%ether1", "fe80::1/128", false},
		{"routeros_ip_ipsec_peer", "address", "192.0.2.0/24", "192.0.2.0/25", false},
		{"routeros_ip_ipsec_peer", "address", "vpn.example.com", "192.0.2.1/32", false},
		{"routeros_ip_ipsec_peer", "address", "vpn.example.com", "vpn.example.org", false},
		{"routeros_ip_dhcp_relay", "delay_threshold", "0s", "none", true},
		{"routeros_ip_dhcp_relay", "delay_threshold", "0", "none", true},
		{"routeros_ip_dhcp_relay", "delay_threshold", "500ms", "none", true},
		{"routeros_ip_dhcp_relay", "delay_threshold", "90s", "1m30s", true},
		{"routeros_ip_dhcp_relay", "delay_threshold", "1s", "none", false},
		{"routeros_ip_dhcp_relay", "delay_threshold", "none", "1s", false},
	} {
		for _, transport := range testNames {
			l := newLife(t, tc.resource, transport)
			config := l.config(requiredWith(l, tc.attribute, cty.StringVal(tc.configured)))
			if err := l.step(config); err != nil {
				t.Fatal(err)
			}
			l.router.rows[entryOf(l)][SnakeToKebab(tc.attribute)] = tc.reported
			if err := l.read(); err != nil {
				t.Fatal(err)
			}
			_, planned, _, err := l.plan(config)
			if err != nil {
				t.Fatal(err)
			}
			want := cty.StringVal(tc.configured)
			if tc.same {
				want = cty.StringVal(tc.reported)
			}
			if got := planned.GetAttr(tc.attribute); !got.RawEquals(want) {
				t.Errorf("%s %s = %q over %s, the router reports %q: the plan has %#v", tc.resource, tc.attribute, tc.configured, transport, tc.reported, got)
			}
		}
	}
}

// requiredWith returns values for the required arguments, and this one.
func requiredWith(l *life, attribute string, value cty.Value) map[string]cty.Value {
	arguments := map[string]cty.Value{}
	for name, s := range l.r.Schema {
		if s.Required {
			arguments[name], _, _ = samples(s, s.AttributeType())
		}
	}
	arguments[attribute] = value
	return arguments
}

// The router has these switched on by default, and sooner or later prints that. Without the argument the next plan must not switch
// them off: not for a new object, not after a removal, and not after a reset.
func TestSwitchThatIsOnByDefaultStaysOn(t *testing.T) {
	for name, attributes := range map[string][]string{
		"routeros_interface_ethernet_switch": {"cpu_flow_control"},
		"routeros_ip_dhcp_server":            {"allow_dual_stack_queue", "conflict_detection", "use_framed_as_classless"},
		"routeros_ip_dhcp_server_lease":      {"allow_dual_stack_queue"},
		"routeros_ip_dns_forwarders":         {"verify_doh_cert"},
		"routeros_ip_hotspot_user_profile":   {"add_mac_cookie"},
		"routeros_ip_upnp":                   {"show_dummy_rule"},
		"routeros_ipv6_address":              {"advertise"}, // with a /64
		"routeros_ipv6_dhcp_client":          {"rapid_commit"},
		"routeros_ipv6_dhcp_server":          {"allow_dual_stack_queue"},
		"routeros_queue_type":                {"fq_codel_ecn"},
		"routeros_system_logging_action":     {"remember"},
	} {
		for _, attribute := range attributes {
			for _, transport := range testNames {
				for _, reset := range []bool{false, true} {
					l := newLife(t, name, transport)
					if reset {
						l.resetRemoved()
					}
					// steps applies each value of the attribute, and returns what the router has in the end.
					steps := func(values ...cty.Value) string {
						t.Helper()
						l.startEmpty()
						for _, value := range values {
							config := l.failedConfig(requiredWith(l, attribute, value))
							if err := l.step(config); err != nil {
								t.Fatalf("%s over %s: %v", name, transport, err)
							}
							if err := l.read(); err != nil {
								t.Fatal(err)
							}
							if action, planned, _, err := l.plan(config); err != nil || !planned.GetAttr(attribute).RawEquals(l.state.GetAttr(attribute)) {
								t.Errorf("%s %s = %#v over %s, reset %t: the next plan is %s, from %#v to %#v, error %v", name, attribute, value,
									transport, reset, action, l.state.GetAttr(attribute), planned.GetAttr(attribute), err)
							}
						}
						return l.router.rows[entryOf(l)][SnakeToKebab(attribute)]
					}
					none := cty.NullVal(cty.Bool)

					if got := steps(cty.True, none, none); got != "true" {
						t.Errorf("%s %s over %s, reset %t: after the removal of true the router has %q", name, attribute, transport, reset, got)
					}
					want := map[bool]string{false: "false", true: "true"}[reset && attribute != "advertise"] // it has no documented default
					if got := steps(cty.False, none, none); got != want {
						t.Errorf("%s %s over %s, reset %t: after the removal of false the router has %q, want %q", name, attribute, transport, reset, got, want)
					}
					l.router.always = MikrotikItem{SnakeToKebab(attribute): "true"}
					if got := steps(none, none); got != "" {
						t.Errorf("%s %s over %s, reset %t: nobody configured it, and the router has %q", name, attribute, transport, reset, got)
					}
				}
			}
		}
	}
}

// entryOf returns the ID of the entry of a life, also for a menu without entries.
func entryOf(l *life) string {
	if id := l.state.GetAttr("id").AsString(); l.router.rows[id] != nil {
		return id
	}
	return "*1"
}

// entriesAfter applies each configuration, and returns the entry on the router after it. The next plan has to be empty.
func entriesAfter(t *testing.T, l *life, configs ...map[string]cty.Value) (entries []MikrotikItem) {
	t.Helper()
	for _, arguments := range configs {
		config := l.config(arguments)
		if err := l.step(config); err != nil {
			t.Fatal(err)
		}
		if err := l.read(); err != nil {
			t.Fatal(err)
		}
		if action, _, _, err := l.plan(config); err != nil || action != "nothing" {
			t.Errorf("%#v: the next plan is %s, error %v", arguments, action, err)
		}
		entries = append(entries, maps.Clone(l.router.rows[entryOf(l)]))
	}
	return entries
}

// RouterOS switches add-mac-cookie on when it gets a mac-cookie-timeout, and does not print the timeout while it is off.
func TestHotspotMacCookieStaysOff(t *testing.T) {
	name, on, off, days := cty.StringVal("p"), cty.True, cty.False, cty.StringVal("2d")
	for _, transport := range testNames {
		for what, tc := range map[string]struct {
			configs []map[string]cty.Value
			want    []string
		}{
			"switched off":   {[]map[string]cty.Value{{"add_mac_cookie": on}, {"add_mac_cookie": off}}, []string{"true", "false"}},
			"with a timeout": {[]map[string]cty.Value{{"add_mac_cookie": off, "mac_cookie_timeout": days}, {"add_mac_cookie": on, "mac_cookie_timeout": days}}, []string{"false", "true"}},
			"removed, and another change": {
				[]map[string]cty.Value{{"add_mac_cookie": on, "mac_cookie_timeout": days}, {"add_mac_cookie": off, "mac_cookie_timeout": days}, {"rate_limit": cty.StringVal("1M")}},
				[]string{"true", "false", "false"},
			},
			"a timeout alone": {[]map[string]cty.Value{{"mac_cookie_timeout": days}}, []string{"true"}},
			"a new timeout":   {[]map[string]cty.Value{{"add_mac_cookie": off}, {"mac_cookie_timeout": days}}, []string{"false", "true"}},
		} {
			l := newLife(t, "routeros_ip_hotspot_user_profile", transport)
			timeouts := map[string]string{}
			l.router.hook = func(command string, args map[string]string) (string, bool) {
				if command == "add" || command == "set" {
					if timeout, ok := args["mac-cookie-timeout"]; ok {
						args["add-mac-cookie"], timeouts["last"] = "yes", timeout
					}
				}
				return "", false
			}
			for i := range tc.configs {
				tc.configs[i]["name"] = name
			}
			for i, entry := range entriesAfter(t, l, tc.configs...) {
				if entry["add-mac-cookie"] != tc.want[i] {
					t.Errorf("%s over %s, step %d: the router has %v", what, transport, i, entry)
				}
			}
			if last := tc.configs[len(tc.configs)-1]; last["mac_cookie_timeout"] != cty.NilVal && timeouts["last"] != "2d" {
				t.Errorf("%s over %s: the last timeout is %v", what, transport, timeouts)
			}
		}
	}
}

// The reset of the timeout would switch the cookie on again.
func TestHotspotMacCookieStaysOffAfterAReset(t *testing.T) {
	name, days := cty.StringVal("p"), cty.StringVal("2d")
	for _, transport := range testNames {
		for _, before := range []cty.Value{cty.True, cty.False} {
			l := newLife(t, "routeros_ip_hotspot_user_profile", transport)
			l.resetRemoved()
			l.router.hook = func(_ string, args map[string]string) (string, bool) {
				if _, ok := args["mac-cookie-timeout"]; ok {
					args["add-mac-cookie"] = "yes"
				}
				return "", false
			}
			entries := entriesAfter(t, l, map[string]cty.Value{"name": name, "add_mac_cookie": before, "mac_cookie_timeout": days},
				map[string]cty.Value{"name": name, "add_mac_cookie": cty.False})
			if got := entries[1]["add-mac-cookie"]; got != "false" {
				t.Errorf("over %s, from %#v: the router has %q", transport, before, got)
			}

			// Nobody configures the cookie, it is off on the router, and the timeout is removed.
			entriesAfter(t, l, map[string]cty.Value{"name": name, "mac_cookie_timeout": days})
			l.router.rows[entryOf(l)]["add-mac-cookie"] = "false"
			if err := l.read(); err != nil {
				t.Fatal(err)
			}
			if got := entriesAfter(t, l, map[string]cty.Value{"name": name})[0]["add-mac-cookie"]; got != "false" {
				t.Errorf("over %s: after the removal of the timeout the router has %q", transport, got)
			}
		}
	}
}

// RouterOS advertises a new /64 on its own, and refuses another prefix length as long as it does.
func TestIPv6AddressLeavesThe64(t *testing.T) {
	for _, transport := range testNames {
		l := newLife(t, "routeros_ipv6_address", transport)
		l.router.hook = func(command string, args map[string]string) (string, bool) {
			is64, advertise := strings.HasSuffix(args["address"], "/64"), args["advertise"]
			if command == "add" && advertise == "" {
				args["advertise"] = map[bool]string{false: "no", true: "yes"}[is64]
			}
			if command == "set" && advertise == "" {
				advertise = l.router.rows[entryOf(l)]["advertise"]
			}
			if command == "set" && !is64 && advertise != "no" && advertise != "false" {
				return "failure: cannot advertise address with prefix length not equal to 64 (use advertise=no)", true
			}
			return "", false
		}
		address := func(s string) map[string]cty.Value {
			return map[string]cty.Value{"interface": cty.StringVal("bridge"), "address": cty.StringVal(s)}
		}
		entries := entriesAfter(t, l, address("2001:db8::1/64"), address("2001:db8::2/64"), address("2001:db8::2/48"), address("2001:db8::2/64"))
		for i, want := range []string{"true", "true", "false", "false"} {
			if entries[i]["advertise"] != want {
				t.Errorf("over %s, step %d: the router has %v, want advertise = %s", transport, i, entries[i], want)
			}
		}
	}
}

// RouterOS 7.25.3 and 7.26rc4 take 64 for an address without a prefix length, and advertise it.
func TestIPv6AddressWithoutLengthIsA64(t *testing.T) {
	for _, transport := range testNames {
		for _, tc := range []struct{ pool, configured, reported, other string }{
			{"", "2001:db8::1", "2001:db8::1/64", "2001:db8::12"},
			{"", "2001:db8::12", "2001:db8::12/64", "2001:db8::1"},
			{"", "2001:db8::1", "2001:db8::1/64", "2001:db8::1/48"},
			{"", "2001:db8::1", "2001:db8::1/64", "::1"},
			{"p", "::1", "2001:db8::1/64", "::12"},
			{"p", "::12", "2001:db8::12/64", "::2"},
			{"p", "::3:0:0:1", "2001:db8:0:1:3::1/64", "::1"},
			{"", "2001:DB8::1", "2001:db8::1/64", "2001:DB8::2"},
		} {
			l := newLife(t, "routeros_ipv6_address", transport)
			config := func(address string) cty.Value {
				arguments := map[string]cty.Value{"interface": cty.StringVal("bridge"), "address": cty.StringVal(address)}
				if tc.pool != "" {
					arguments["from_pool"] = cty.StringVal(tc.pool)
				}
				return l.config(arguments)
			}
			if err := l.step(config(tc.configured)); err != nil {
				t.Fatal(err)
			}
			maps.Copy(l.router.rows[entryOf(l)], MikrotikItem{"address": tc.reported, "advertise": "true"})
			if err := l.read(); err != nil {
				t.Fatal(err)
			}
			if action, planned, _, err := l.plan(config(tc.configured)); err != nil || action != "nothing" {
				t.Errorf("%+v over %s: the plan is %s with %#v, error %v", tc, transport, action, planned.GetAttr("address"), err)
			}
			if action, _, _, err := l.plan(config(tc.other)); err != nil || action == "nothing" {
				t.Errorf("%+v over %s: the plan of the other address is %s, error %v", tc, transport, action, err)
			}
			if tc.pool != "" { // RouterOS must get the last part again, and not the address from the old pool
				other := l.config(map[string]cty.Value{"interface": cty.StringVal("bridge"), "address": cty.StringVal(tc.configured), "from_pool": cty.StringVal("q")})
				if err := l.step(other); err != nil {
					t.Fatal(err)
				}
				if got := l.router.rows[entryOf(l)]["address"]; got != tc.configured {
					t.Errorf("%+v over %s: the update of the pool sends the address %q", tc, transport, got)
				}
			}
		}
	}
}

func TestIPv6AddressWithoutLengthStaysAdvertised(t *testing.T) {
	for _, transport := range testNames {
		l := newLife(t, "routeros_ipv6_address", transport)
		config := l.config(map[string]cty.Value{"interface": cty.StringVal("bridge"), "address": cty.StringVal("2001:db8::1")})
		if err := l.step(config); err != nil {
			t.Fatal(err)
		}
		maps.Copy(l.router.rows[entryOf(l)], MikrotikItem{"address": "2001:db8::1/64", "advertise": "true"})
		if err := l.read(); err != nil {
			t.Fatal(err)
		}
		if _, planned, _, err := l.plan(config); err != nil || !planned.GetAttr("advertise").RawEquals(cty.True) {
			t.Errorf("over %s: advertise is %#v in the plan, error %v", transport, planned.GetAttr("advertise"), err)
		}
	}
}

// Every update without ddns_enabled sent an empty value, which RouterOS refuses.
func TestIpCloudWithoutDDNS(t *testing.T) {
	for _, transport := range testNames {
		l := newLife(t, "routeros_ip_cloud", transport)
		l.router.always = MikrotikItem{"ddns-enabled": "auto"}
		entriesAfter(t, l, map[string]cty.Value{"ddns_update_interval": cty.StringVal("10m")}, map[string]cty.Value{"ddns_update_interval": cty.StringVal("20m")})
		for _, set := range l.router.sets {
			if value, ok := set["ddns-enabled"]; ok && value != "auto" {
				t.Errorf("sent ddns-enabled=%q over %s", value, transport)
			}
		}
	}
}

// accStep is the arguments of a resource, and what the router has after the apply. The plan after it has to be empty.
type accStep struct {
	arguments string
	want      MikrotikItem
	not       string // a property that must not be false
}

func testAccSteps(t *testing.T, provider, typeName, menu, filter string, steps ...accStep) {
	t.Helper()
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			var filters []string
			if filter != "" {
				filters = []string{filter}
			}
			var test []resource.TestStep
			for _, step := range steps {
				// With the same IPv6 address, RouterOS refused the create over REST after the run over the API: already have such address.
				own := strings.NewReplacer("TRANSPORT", map[string]string{"API": "77", "REST": "78"}[transport])
				step.arguments, step.want = own.Replace(step.arguments), maps.Clone(step.want)
				for name, value := range step.want {
					step.want[name] = own.Replace(value)
				}
				test = append(test, resource.TestStep{
					Config: provider + "\nresource \"" + typeName + "\" \"test\" {\n" + step.arguments + "\n}\n",
					Check: func(state *terraform.State) error {
						if err := testAccMenuHas(menu, filters, step.want)(state); err != nil || step.not == "" {
							return err
						}
						if testAccMenuHas(menu, filters, MikrotikItem{step.not: "false"})(state) == nil {
							return fmt.Errorf("%s has %s = false", menu, step.not)
						}
						return nil
					},
				})
			}
			var destroyed resource.TestCheckFunc
			if filter != "" {
				destroyed = testCheckResourceDestroy(menu, typeName)
			}
			resource.Test(t, resource.TestCase{
				CheckDestroy: destroyed,
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, transport)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps:                    test,
			})
		})
	}
}

func TestAccOtherFormIsNoChange(t *testing.T) {
	t.Run("loose_tcp_tracking", func(t *testing.T) {
		testAccSteps(t, providerConfig, "routeros_ip_firewall_connection_tracking", "/ip/firewall/connection/tracking", "",
			accStep{`loose_tcp_tracking = "no"`, MikrotikItem{"loose-tcp-tracking": "false"}, ""},
			accStep{`loose_tcp_tracking = "yes"`, MikrotikItem{"loose-tcp-tracking": "true"}, ""})
	})
	t.Run("ip_cloud", func(t *testing.T) {
		testAccSteps(t, providerConfig, "routeros_ip_cloud", "/ip/cloud", "",
			accStep{"update_time = \"no\"\nddns_enabled = \"auto\"", MikrotikItem{"update-time": "false", "ddns-enabled": "auto"}, ""},
			accStep{`update_time = "yes"`, MikrotikItem{"update-time": "true"}, ""},
			accStep{"update_time = \"yes\"\nddns_update_interval = \"10m\"", MikrotikItem{"ddns-update-interval": "10m"}, ""},
			accStep{"", MikrotikItem{"ddns-enabled": "auto", "update-time": "true", "ddns-update-interval": "none"}, ""})
	})
	t.Run("ipsec_peer", func(t *testing.T) {
		testAccSteps(t, providerConfig, "routeros_ip_ipsec_peer", "/ip/ipsec/peer", "name=other-form",
			accStep{"name = \"other-form\"\naddress = \"192.0.2.1\"", MikrotikItem{"address": "192.0.2.1/32"}, ""},
			accStep{"name = \"other-form\"\naddress = \"2001:DB8:0::2\"", MikrotikItem{"address": "2001:db8::2/128"}, ""},
			accStep{"name = \"other-form\"\naddress = \"192.0.2.0/24\"", MikrotikItem{"address": "192.0.2.0/24"}, ""})
	})
	t.Run("dhcp_relay", func(t *testing.T) {
		const relay = "name = \"other-form\"\ninterface = \"bridge\"\ndhcp_server = \"192.0.2.1\"\ndelay_threshold = "
		testAccSteps(t, providerConfig, "routeros_ip_dhcp_relay", "/ip/dhcp-relay", "name=other-form",
			accStep{relay + `"0s"`, MikrotikItem{"delay-threshold": "none"}, ""},
			accStep{relay + `"10s"`, MikrotikItem{"delay-threshold": "10s"}, ""},
			accStep{relay + `"0s"`, MikrotikItem{"delay-threshold": "none"}, ""})
	})
}

func TestAccSwitchThatIsOnByDefaultStaysOn(t *testing.T) {
	reset := strings.Replace(testAccResetProvider, "reset_settings_on_destroy = true", "", 1)
	for _, tc := range []struct{ typeName, menu, filter, attribute, required string }{
		{"routeros_ip_dhcp_server", "/ip/dhcp-server", "name=on", "conflict_detection", "name = \"on\"\ninterface = \"ether4\""},
		{"routeros_ip_dhcp_server_lease", "/ip/dhcp-server/lease", "address=192.168.88.77", "allow_dual_stack_queue", "address = \"192.168.88.77\"\nmac_address = \"AA:BB:CC:DD:EE:77\""},
		{"routeros_ip_dns_forwarders", "/ip/dns/forwarders", "name=on", "verify_doh_cert", "name = \"on\"\ndns_servers = [\"192.0.2.1\"]"},
		{"routeros_ip_hotspot_user_profile", "/ip/hotspot/user/profile", "name=on", "add_mac_cookie", `name = "on"`},
		{"routeros_ip_upnp", "/ip/upnp", "", "show_dummy_rule", "enabled = false"},
		{"routeros_ipv6_dhcp_client", "/ipv6/dhcp-client", "comment=on", "rapid_commit", "comment = \"on\"\ninterface = \"ether4\"\nrequest = [\"address\"]\ndisabled = true"},
		{"routeros_ipv6_dhcp_server", "/ipv6/dhcp-server", "name=on", "allow_dual_stack_queue", "name = \"on\"\ninterface = \"ether4\"\naddress_pool = \"static-only\"\ndisabled = true"},
		{"routeros_queue_type", "/queue/type", "name=on", "fq_codel_ecn", "name = \"on\"\nkind = \"fq-codel\""},
		{"routeros_system_logging_action", "/system/logging/action", "name=on", "remember", "name = \"on\"\ntarget = \"echo\""},
	} {
		t.Run(tc.typeName, func(t *testing.T) {
			with := func(value string) string { return tc.required + "\n" + tc.attribute + " = " + value }
			on := func(arguments string) accStep { return accStep{arguments, nil, SnakeToKebab(tc.attribute)} }
			off := func(arguments string) accStep {
				return accStep{arguments, MikrotikItem{SnakeToKebab(tc.attribute): "false"}, ""}
			}
			t.Run("reset", func(t *testing.T) {
				testAccSteps(t, reset, tc.typeName, tc.menu, tc.filter,
					off(with("false")), on(tc.required), on(tc.required), on(with("true")), on(tc.required))
			})
			t.Run("no reset", func(t *testing.T) {
				testAccSteps(t, providerConfig, tc.typeName, tc.menu, tc.filter,
					on(with("true")), on(tc.required), off(with("false")), off(tc.required))
			})
		})
	}
}

func TestAccHotspotMacCookieStaysOff(t *testing.T) {
	const name, on, off, timeout = `name = "off"`, "\nadd_mac_cookie = true", "\nadd_mac_cookie = false", "\nmac_cookie_timeout = \"2d\""
	testAccSteps(t, providerConfig, "routeros_ip_hotspot_user_profile", "/ip/hotspot/user/profile", "name=off",
		accStep{name + off + timeout, MikrotikItem{"add-mac-cookie": "false"}, ""},
		accStep{name + on + timeout, MikrotikItem{"add-mac-cookie": "true", "mac-cookie-timeout": "2d"}, ""},
		accStep{name + off + timeout, MikrotikItem{"add-mac-cookie": "false"}, ""},
		accStep{name + "\nrate_limit = \"1M\"", MikrotikItem{"add-mac-cookie": "false", "rate-limit": "1M"}, ""},
		accStep{name + "\nmac_cookie_timeout = \"5d\"", MikrotikItem{"add-mac-cookie": "true", "mac-cookie-timeout": "5d"}, ""})
	t.Run("reset", func(t *testing.T) {
		testAccSteps(t, strings.Replace(testAccResetProvider, "reset_settings_on_destroy = true", "", 1), "routeros_ip_hotspot_user_profile",
			"/ip/hotspot/user/profile", "name=off",
			accStep{name + on + timeout, MikrotikItem{"add-mac-cookie": "true", "mac-cookie-timeout": "2d"}, ""},
			accStep{name + off, MikrotikItem{"add-mac-cookie": "false"}, ""})
	})
}

func TestAccIPv6AddressLeavesThe64(t *testing.T) {
	address := func(s string) string {
		return "comment = \"leaves\"\ninterface = \"bridge\"\naddress = \"2001:db8:TRANSPORT:" + s + "\""
	}
	testAccSteps(t, providerConfig, "routeros_ipv6_address", "/ipv6/address", "comment=leaves",
		accStep{address(":1/64"), MikrotikItem{"advertise": "true"}, ""},
		accStep{address(":3"), MikrotikItem{"advertise": "true"}, ""},
		accStep{address(":2/64"), MikrotikItem{"advertise": "true"}, ""},
		accStep{address(":2/48"), MikrotikItem{"advertise": "false"}, ""})
}

// The address has only the last part, and the router takes the rest from the pool and 64 for the length.
func TestAccIPv6AddressFromAPoolWithoutLength(t *testing.T) {
	pools := providerConfig
	for name, prefix := range map[string]string{"one": "2001:db8:33::/48", "two": "2001:db8:34::/48"} {
		pools += fmt.Sprintf("\nresource \"routeros_ipv6_pool\" %q {\n  name = \"bare-%s\"\n  prefix = %q\n  prefix_length = 64\n}\n", name, name, prefix)
	}
	address := func(s, pool string) string {
		return "comment = \"bare\"\ninterface = \"bridge\"\naddress = \"" + s + "\"\nfrom_pool = routeros_ipv6_pool." + pool + ".name"
	}
	testAccSteps(t, pools, "routeros_ipv6_address", "/ipv6/address", "comment=bare",
		accStep{address("::3:0:0:1", "one"), MikrotikItem{"from-pool": "bare-one", "advertise": "true"}, ""},
		accStep{address("::1", "one"), MikrotikItem{"from-pool": "bare-one"}, ""},
		accStep{address("::1", "two"), MikrotikItem{"from-pool": "bare-two"}, ""})
}
