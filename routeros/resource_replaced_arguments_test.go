package routeros

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
)

// replacedArgument is an argument under a name that RouterOS does not have.
type replacedArgument struct {
	resource, name, wire string
	value                cty.Value
	sent                 string
	base                 unsetConfig // the other arguments that the resource needs
	successor            string      // what the deprecation message has to name
}

func replacedArguments() []replacedArgument {
	str, yes := cty.StringVal, cty.True
	rule := unsetConfig{"chain": str("example"), "action": str("accept")}
	template := bgpTemplateConfig(unsetConfig{"default_originate": str("never")})
	ospf := unsetConfig{"area": str("example")}
	probe := unsetConfig{"name": str("example"), "host": str("192.0.2.1")}
	named := unsetConfig{"name": str("example")}

	return []replacedArgument{
		{"routeros_ipv6_firewall_mangle", "ttl", "ttl", str("equal:64"), "equal:64", rule, "hop_limit"},
		{"routeros_ipv6_firewall_mangle", "new_ttl", "new-ttl", str("set:64"), "set:64", rule, `new_hop_limit with action = "change-hop-limit"`},
		{"routeros_ipv6_firewall_nat", "ttl", "ttl", str("equal:64"), "equal:64", rule, "hop_limit"},
		{"routeros_ipv6_firewall_nat", "randomise_ports", "randomise-ports", yes, "yes", rule, ""},
		{"routeros_routing_bgp_template", "as_override", "as-override", yes, "yes", template, "as_override in the output block"},
		{"routeros_routing_bgp_template", "remove_private_as", "remove-private-as", yes, "yes", template, "remove_private_as in the output block"},
		{"routeros_routing_ospf_interface_template", "vlink_neighbor_id", "vlink-neighbor-id", str("192.0.2.1"), "192.0.2.1", ospf, "/routing/ospf/interface"},
		{"routeros_routing_ospf_interface_template", "vlink_transit_area", "vlink-transit-area", str("transit"), "transit", ospf, "/routing/ospf/interface"},
		{"routeros_tool_netwatch", "http_code_min", "http-code-min", cty.NumberIntVal(200), "200", probe, "http_codes"},
		{"routeros_tool_netwatch", "http_code_max", "http-code-max", cty.NumberIntVal(299), "299", probe, "http_codes"},
		{"routeros_ip_dhcp_client", "use_reconfigure", "use-reconfigure", yes, "yes", unsetConfig{"interface": str("ether1")}, "allow_reconfigure"},
		{"routeros_ipv6_neighbor_discovery", "dns_servers", "dns-servers", str("2001:db8::1"), "2001:db8::1", unsetConfig{"interface": str("ether1")}, "dns"},
		{"routeros_capsman_channel", "width", "width", str("20mhz"), "20mhz", named, "control_channel_width"},
		{"routeros_ip_firewall_filter", "routing_table", "routing-table", str("main"), "main", rule, ""},
		{"routeros_ip_hotspot_profile", "https_redirect", "https-redirect", yes, "yes", named, ""},
		{"routeros_ip_settings", "route_cache", "route-cache", yes, "yes", unsetConfig{"max_neighbor_entries": cty.NumberIntVal(4096)}, ""},
		{"routeros_ip_dhcp_client_option", "raw_value", "raw-value", str("61"), "61", unsetConfig{"name": str("example"), "code": cty.NumberIntVal(60)}, "value"},
		{"routeros_interface_vxlan_vteps", "port", "port", cty.NumberIntVal(8472), "8472", unsetConfig{"interface": str("vxlan1")}, "port of routeros_interface_vxlan"},
		{"routeros_wifi_interworking", "asra", "asra", yes, "yes", named, ""},
	}
}

// bgpTemplateConfig has values in the output block.
func bgpTemplateConfig(values unsetConfig) unsetConfig {
	types := ResourceRoutingBgpTemplate().ImpliedType()
	attrs := map[string]cty.Value{}
	for name, attrType := range types.AttributeType("output").ElementType().AttributeTypes() {
		attrs[name] = cty.NullVal(attrType)
	}
	maps.Copy(attrs, values)
	return unsetConfig{
		"name": cty.StringVal("example"), "as": cty.StringVal("65000"),
		"input":  cty.ListValEmpty(types.AttributeType("input").ElementType()), // Terraform passes a missing block like this
		"output": cty.ListVal([]cty.Value{cty.ObjectVal(attrs)}),
	}
}

func (a replacedArgument) with(more unsetConfig) unsetConfig {
	config := maps.Clone(a.base)
	maps.Copy(config, more)
	return config
}

// changed is a configuration without the argument that differs from the base in something else.
func (a replacedArgument) changed() unsetConfig {
	if a.resource == "routeros_ip_settings" {
		return unsetConfig{"max_neighbor_entries": cty.NumberIntVal(8192)}
	}
	if a.resource == "routeros_ip_hotspot_profile" {
		return a.with(unsetConfig{"dns_name": cty.StringVal("changed.example")})
	}
	if a.resource == "routeros_ip_dhcp_client_option" {
		return a.with(unsetConfig{"value": cty.StringVal("'changed'")})
	}
	return a.with(unsetConfig{"comment": cty.StringVal("changed")})
}

func forEachReplacedArgument(t *testing.T, test func(t *testing.T, a replacedArgument, core *unsetCore)) {
	t.Helper()
	for _, a := range replacedArguments() {
		t.Run(a.resource+"."+a.name, func(t *testing.T) {
			forEachUnsetTransport(t, a.resource, func(t *testing.T, core *unsetCore) {
				if a.resource == "routeros_ip_settings" {
					core.router.rows["*1"] = MikrotikItem{}
				}
				test(t, a, core)
			})
		})
	}
}

// refuse makes the router answer as RouterOS does for a property that the menu does not have.
func (a replacedArgument) refuse(router *unsetRouter) {
	router.hook = func(command string, args map[string]string) (string, bool) {
		if command != "add" && command != "set" {
			return "", false
		}
		for name := range args {
			if strings.TrimPrefix(name, "!") == a.wire {
				return "unknown parameter " + a.wire, true
			}
		}
		return "", false
	}
}

func TestReplacedArgumentsAreDeprecated(t *testing.T) {
	p, listed := Provider(), map[string]bool{}
	check := func(resource, name, successor string) {
		attribute := p.ResourcesMap[resource].Schema[name]
		if !strings.Contains(attribute.Deprecated, successor) || attribute.Deprecated == "" {
			t.Errorf("%s.%s: the deprecation message %q does not name %q", resource, name, attribute.Deprecated, successor)
		}
	}
	for _, a := range replacedArguments() {
		check(a.resource, a.name, a.successor)
		listed[p.ResourcesMap[a.resource].Schema[MetaResourcePath].Default.(string)+a.name] = true
	}
	for menu, names := range refusedArguments {
		for _, name := range names {
			// TestReplacedOspfKeyIsRefused and TestPonStatusIsRefusedAgain have the others.
			if !listed[menu+name] && name != "authentication_key" && menu != "/interface/ethernet/pon" {
				t.Errorf("%s %s has no test", menu, name)
			}
			delete(listed, menu+name)
		}
	}
	if len(listed) != 0 {
		t.Errorf("not in refusedArguments: %v", listed)
	}
	check("routeros_routing_ospf_interface_template", "authentication_key", "auth_key with auth_key_wo_version")
	check("routeros_routing_ospf_interface_template", "authentication_key_wo_version", "auth_key_wo_version")
}

// The argument still goes to the router, which refuses it: without the matcher, a rule would match more than it says.
func TestReplacedArgumentIsRefused(t *testing.T) {
	forEachReplacedArgument(t, func(t *testing.T, a replacedArgument, core *unsetCore) {
		var sent string
		core.router.hook = func(command string, args map[string]string) (string, bool) {
			if value, ok := args[a.wire]; ok && command != "print" {
				sent = value
				return "unknown parameter " + a.wire, true
			}
			return "", false
		}
		_, err := core.tryApply(a.with(unsetConfig{a.name: a.value}))
		if err == nil || !strings.Contains(err.Error(), "unknown parameter "+a.wire) {
			t.Errorf("error = %v", err)
		}
		if sent != a.sent {
			t.Errorf("sent %s=%q, want %q", a.wire, sent, a.sent)
		}
	})
}

// wantRefusedTwice checks that a refused update leaves nothing of it in the state: a second apply must not succeed.
func (a replacedArgument) wantRefusedTwice(core *unsetCore, config unsetConfig) {
	core.t.Helper()
	for i := range 2 {
		changed, err := core.tryApply(config)
		if !changed || err == nil || !strings.Contains(err.Error(), "unknown parameter "+a.wire) {
			core.t.Fatalf("apply %d: changed = %v, error = %v", i+1, changed, err)
		}
	}
}

func TestReplacedArgumentIsRefusedAgain(t *testing.T) {
	forEachReplacedArgument(t, func(t *testing.T, a replacedArgument, core *unsetCore) {
		core.apply(a.base)
		a.refuse(core.router)
		a.wantRefusedTwice(core, a.with(unsetConfig{a.name: a.value}))
		core.wantNoChange(a.base)
	})
}

// The refused command also had the new argument in it, so that one is not on the router either.
func TestReplacedArgumentMovedAfterRefusal(t *testing.T) {
	forEachReplacedArgument(t, func(t *testing.T, a replacedArgument, core *unsetCore) {
		replacement := replacements()[a.name]
		if replacement == nil {
			t.Skip("it has no replacement")
		}
		core.apply(a.base)
		a.refuse(core.router)
		both := a.with(replacement)
		both[a.name] = a.value
		a.wantRefusedTwice(core, both)
		core.apply(a.with(replacement))
		core.wantNoChange(a.with(replacement))
	})
}

// A value that somebody set by hand is not one of the configuration, only because a refused command had another one.
func TestRefusedCommandRecordsNothing(t *testing.T) {
	a := replacedArgument{name: "ttl", wire: "ttl", base: unsetConfig{"chain": cty.StringVal("example"), "action": cty.StringVal("accept")}}
	forEachUnsetTransport(t, "routeros_ipv6_firewall_mangle", func(t *testing.T, core *unsetCore) {
		core.apply(a.base)
		core.router.hand(MikrotikItem{"hop-limit": "equal:5"})
		a.refuse(core.router)
		a.wantRefusedTwice(core, a.with(unsetConfig{"ttl": cty.StringVal("equal:64"), "hop_limit": cty.StringVal("equal:64")}))
		core.wantNoChange(a.base)
	})
}

func TestReplacedOspfKeyIsRefused(t *testing.T) {
	a := replacedArgument{wire: "authentication-key", base: unsetConfig{"area": cty.StringVal("example")}}
	alone := a.with(unsetConfig{"authentication_key": cty.StringVal("old"), "authentication_key_wo_version": cty.NumberIntVal(1)})
	both := maps.Clone(alone)
	maps.Copy(both, unsetConfig{"auth_key": cty.StringVal("new"), "auth_key_wo_version": cty.NumberIntVal(1)})
	for name, config := range map[string]unsetConfig{"alone": alone, "both": both} {
		t.Run(name, func(t *testing.T) {
			forEachUnsetTransport(t, "routeros_routing_ospf_interface_template", func(t *testing.T, core *unsetCore) {
				a.refuse(core.router)
				if _, err := core.tryApply(config); err == nil || !strings.Contains(err.Error(), "unknown parameter authentication-key") {
					t.Errorf("create: error = %v", err)
				}
			})
			forEachUnsetTransport(t, "routeros_routing_ospf_interface_template", func(t *testing.T, core *unsetCore) {
				core.apply(a.base)
				a.refuse(core.router)
				a.wantRefusedTwice(core, config)
			})
		})
	}
}

func TestReplacedOspfKeyRefusedWithOthers(t *testing.T) {
	a := replacedArgument{wire: "authentication-key", base: unsetConfig{"area": cty.StringVal("example")}}
	auth := unsetConfig{"auth": cty.StringVal("md5"), "auth_id": cty.NumberIntVal(5)}
	key := unsetConfig{"authentication_key": cty.StringVal("old"), "authentication_key_wo_version": cty.NumberIntVal(1)}

	t.Run("sent", func(t *testing.T) {
		forEachUnsetTransport(t, "routeros_routing_ospf_interface_template", func(t *testing.T, core *unsetCore) {
			core.apply(a.base)
			a.refuse(core.router)
			config := a.with(auth)
			maps.Copy(config, key)
			a.wantRefusedTwice(core, config)
			core.apply(a.with(auth))
			if row := core.router.row(); row["auth"] != "md5" || row["auth-id"] != "5" {
				t.Errorf("the router has %v", row)
			}
		})
	})

	// Without a new version the key is not sent, so the command can have reached the router: only the reply got lost.
	t.Run("not sent", func(t *testing.T) {
		forEachUnsetTransport(t, "routeros_routing_ospf_interface_template", func(t *testing.T, core *unsetCore) {
			core.apply(a.base)
			attrs := core.state.AsValueMap()
			attrs["authentication_key_wo_version"] = key["authentication_key_wo_version"]
			core.state = cty.ObjectVal(attrs)

			config := a.with(auth)
			maps.Copy(config, key)
			core.router.lost = true
			if _, err := core.tryApply(config); err == nil {
				t.Fatal("no error")
			}
			core.router.lost = false
			if args, _ := core.router.lastSet(t); args[a.wire] != "" {
				t.Error("the key was sent")
			}
			if got := core.state.GetAttr("auth_id"); !got.RawEquals(cty.NumberIntVal(5)) {
				t.Errorf("auth_id = %#v in the state", got)
			}
			if got := recordedKeys(core.private); !slices.Contains(got, sentMark+"auth_id") {
				t.Errorf("recorded %v", got)
			}
			core.wantNoChange(config)
		})
	})
}

// replacements are the configurations that take the place of an argument.
func replacements() map[string]unsetConfig {
	str := cty.StringVal
	return map[string]unsetConfig{
		"ttl":               {"hop_limit": str("equal:64")},
		"new_ttl":           {"action": str("change-hop-limit"), "new_hop_limit": str("set:64")},
		"as_override":       {"output": bgpTemplateConfig(unsetConfig{"as_override": cty.True})["output"]},
		"remove_private_as": {"output": bgpTemplateConfig(unsetConfig{"remove_private_as": cty.True})["output"]},
		"http_code_min":     {"http_codes": str("200-299")},
		"http_code_max":     {"http_codes": str("200-299")},
		"use_reconfigure":   {"allow_reconfigure": cty.True},
		"dns_servers":       {"dns": str("2001:db8::1")},
		"width":             {"control_channel_width": str("20mhz")},
	}
}

func TestReplacedArgumentBesideTheNewOne(t *testing.T) {
	forEachReplacedArgument(t, func(t *testing.T, a replacedArgument, core *unsetCore) {
		config := a.with(replacements()[a.name])
		config[a.name] = a.value
		a.refuse(core.router)
		if _, err := core.tryApply(config); err == nil || !strings.Contains(err.Error(), "unknown parameter "+a.wire) {
			t.Errorf("error = %v", err)
		}
	})
}

func TestReplacedArgumentMoved(t *testing.T) {
	want := map[string]MikrotikItem{
		"ttl":               {"hop-limit": "equal:64"},
		"new_ttl":           {"new-hop-limit": "set:64"},
		"as_override":       {"output.as-override": "true"},
		"remove_private_as": {"output.remove-private-as": "true"},
		"http_code_min":     {"http-codes": "200-299"},
		"http_code_max":     {"http-codes": "200-299"},
		"use_reconfigure":   {"allow-reconfigure": "true"},
		"dns_servers":       {"dns": "2001:db8::1"},
		"width":             {"control-channel-width": "20mhz"},
	}
	forEachReplacedArgument(t, func(t *testing.T, a replacedArgument, core *unsetCore) {
		if want[a.name] == nil {
			t.Skip("it has no replacement")
		}
		a.former(core)
		config := a.with(replacements()[a.name])
		core.apply(config)
		for wire, value := range want[a.name] {
			if got := core.router.row()[wire]; got != value {
				t.Errorf("%s = %q on the router, want %q", wire, got, value)
			}
		}
		core.wantNoChange(config)
	})
}

// former gives the state a value that only a RouterOS version with the argument can have left there.
func (a replacedArgument) former(core *unsetCore) {
	core.t.Helper()
	core.apply(a.base)
	attrs := core.state.AsValueMap()
	attrs[a.name] = a.value
	core.state = cty.ObjectVal(attrs)
	a.refuse(core.router)
}

func TestReplacedArgumentKeepsThePlan(t *testing.T) {
	forEachReplacedArgument(t, func(t *testing.T, a replacedArgument, core *unsetCore) {
		a.former(core)
		core.wantNoChange(a.with(unsetConfig{a.name: a.value}))
	})
}

// Once the argument is gone from the configuration, its old value must not stand in the way of any other change.
func TestReplacedArgumentRemoved(t *testing.T) {
	forEachReplacedArgument(t, func(t *testing.T, a replacedArgument, core *unsetCore) {
		a.former(core)
		core.apply(a.changed())
		core.wantNoChange(a.changed())
	})
}

func TestReplacedOspfKeyRemoved(t *testing.T) {
	a := replacedArgument{
		resource: "routeros_routing_ospf_interface_template", name: "authentication_key_wo_version", wire: "authentication-key",
		value: cty.NumberIntVal(1), base: unsetConfig{"area": cty.StringVal("example")},
	}
	forEachUnsetTransport(t, a.resource, func(t *testing.T, core *unsetCore) {
		a.former(core)
		config := a.with(unsetConfig{"auth_key": cty.StringVal("secret"), "auth_key_wo_version": cty.NumberIntVal(1)})
		core.apply(config)
		if got := core.router.row()["auth-key"]; got != "secret" {
			t.Errorf("auth-key = %q", got)
		}
		core.wantNoChange(config)
	})
}

// The arguments that take the place of the old ones, with the names and values that RouterOS has.
func TestReplacementArguments(t *testing.T) {
	str := cty.StringVal
	rule := unsetConfig{"chain": str("example"), "action": str("accept")}
	for _, tt := range []struct {
		resource, name, wire, value, other string
		base                               unsetConfig
	}{
		{"routeros_ipv6_firewall_mangle", "hop_limit", "hop-limit", "equal:64", "less-than:5", rule},
		{"routeros_ipv6_firewall_mangle", "new_hop_limit", "new-hop-limit", "set:64", "increment:1",
			unsetConfig{"chain": str("example"), "action": str("change-hop-limit")}},
		{"routeros_ipv6_firewall_mangle", "jump_target", "jump-target", "one", "two",
			unsetConfig{"chain": str("example"), "action": str("jump")}},
		{"routeros_ipv6_firewall_nat", "hop_limit", "hop-limit", "equal:64", "less-than:5", rule},
		{"routeros_tool_netwatch", "http_codes", "http-codes", "200-299", "200-299,404", unsetConfig{"name": str("example"), "host": str("192.0.2.1")}},
	} {
		t.Run(tt.resource+"."+tt.name, func(t *testing.T) {
			forEachUnsetTransport(t, tt.resource, func(t *testing.T, core *unsetCore) {
				a := replacedArgument{base: tt.base}
				config := func(value string) unsetConfig { return a.with(unsetConfig{tt.name: str(value)}) }

				// What somebody set on the router is read, but it is no change for a configuration without the argument.
				core.apply(tt.base)
				core.router.hand(MikrotikItem{tt.wire: tt.other})
				core.wantNoChange(tt.base)
				if got := core.state.GetAttr(tt.name); !got.RawEquals(str(tt.other)) {
					t.Errorf("%s = %#v in the state", tt.name, got)
				}

				core.apply(config(tt.value))
				if got := core.router.row()[tt.wire]; got != tt.value {
					t.Errorf("%s = %q on the router, want %q", tt.wire, got, tt.value)
				}
				core.wantNoChange(config(tt.value))

				core.router.hand(MikrotikItem{tt.wire: tt.other})
				core.apply(config(tt.value)) // drift
				core.apply(config(""))
				if value := core.router.row()[tt.wire]; value != "" {
					t.Errorf("the router still has %s=%q", tt.wire, value)
				}
				core.wantUnset(tt.wire)
				core.wantNoChange(config(""))

				core.apply(config(tt.value))
				core.apply(tt.base)
				core.wantUnset(tt.wire)
				core.wantNoChange(tt.base)
				core.apply(a.with(unsetConfig{"comment": str("changed")}))
				if args, unset := core.router.lastSet(t); args[tt.wire] != "" || len(unset) != 0 {
					t.Errorf("an unrelated update sent %v and unset %v", args, unset)
				}
			})
		})
	}
}

func TestJumpTargetRemovedWithTheAction(t *testing.T) {
	forEachUnsetTransport(t, "routeros_ipv6_firewall_mangle", func(t *testing.T, core *unsetCore) {
		str := cty.StringVal
		core.apply(unsetConfig{"chain": str("example"), "action": str("jump"), "jump_target": str("one")})
		accept := unsetConfig{"chain": str("example"), "action": str("accept")}
		core.apply(accept)
		core.wantUnset("jump-target")
		if got := core.router.row()["action"]; got != "accept" {
			t.Errorf("action = %q", got)
		}
		core.wantNoChange(accept)
	})
}

func TestReplacementBgpTemplateOutput(t *testing.T) {
	for _, name := range []string{"as_override", "remove_private_as"} {
		t.Run(name, func(t *testing.T) {
			forEachUnsetTransport(t, "routeros_routing_bgp_template", func(t *testing.T, core *unsetCore) {
				wire := "output." + SnakeToKebab(name)

				without := bgpTemplateConfig(unsetConfig{"default_originate": cty.StringVal("never")})
				core.apply(without)
				core.router.hand(MikrotikItem{wire: "true"})
				core.wantNoChange(without)

				for _, value := range []bool{false, true} {
					config := bgpTemplateConfig(unsetConfig{"default_originate": cty.StringVal("never"), name: cty.BoolVal(value)})
					core.apply(config)
					if got := core.router.row()[wire]; got != map[bool]string{true: "true", false: "false"}[value] {
						t.Errorf("%s = %q on the router, want %v", wire, got, value)
					}
					core.wantNoChange(config)
				}
			})
		})
	}
}

func TestIPv6MangleActionOfNewHopLimit(t *testing.T) {
	if _, errs := ResourceIPv6FirewallMangle().Schema["action"].ValidateFunc("change-hop-limit", "action"); len(errs) != 0 {
		t.Errorf("new_hop_limit needs this action: %v", errs)
	}
}
