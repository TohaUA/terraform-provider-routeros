package routeros

import (
	"fmt"
	"testing"

	"github.com/hashicorp/go-cty/cty"
)

// With EUI-64 the address has the MAC address of the interface, so the router changes it when EUI-64 is turned on and when the
// interface changes. Other resources refer to the address: it stays in the plan if the router keeps it.
func TestIPv6AddressFollowsTheInterfaceWithEUI64(t *testing.T) {
	const old = "2001:db8::1111:22ff:fe33:4455/64"
	on, off := map[string]cty.Value{"eui_64": cty.True}, map[string]cty.Value{"eui_64": cty.False}
	prefix := map[string]cty.Value{"eui_64": cty.True, "address": cty.StringVal("2001:db8::/64")}
	ether2 := cty.StringVal("ether2")
	for _, c := range []struct {
		name    string
		config  map[string]cty.Value
		change  map[string]cty.Value
		unknown bool
	}{
		{"moved", on, map[string]cty.Value{"interface": ether2}, true},
		{"not_moved", on, map[string]cty.Value{"comment": cty.StringVal("b")}, false},
		{"moved_without_eui_64", off, map[string]cty.Value{"interface": ether2}, false},
		{"moved_eui_64_not_configured", nil, map[string]cty.Value{"interface": ether2}, false},
		{"turned_on", off, on, true},
		{"turned_on_and_moved", off, map[string]cty.Value{"eui_64": cty.True, "interface": ether2}, true},
		{"turned_off", on, off, false},
		{"turned_off_and_moved", on, map[string]cty.Value{"eui_64": cty.False, "interface": ether2}, false},
		{"eui_64_unknown", off, map[string]cty.Value{"eui_64": cty.UnknownVal(cty.Bool)}, true},
		{"interface_unknown", on, map[string]cty.Value{"interface": cty.UnknownVal(cty.String)}, true},
		// Terraform accepts no unknown value for a configured one.
		{"moved_with_a_configured_prefix", prefix, map[string]cty.Value{"interface": ether2}, false},
	} {
		for _, framework := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/framework=%v", c.name, framework), func(t *testing.T) {
				l := newLife(t, "routeros_ipv6_address", "REST", framework)
				arguments := map[string]cty.Value{"interface": cty.StringVal("ether1"), "from_pool": cty.StringVal("pool"), "comment": cty.StringVal("a")}
				for name, value := range c.config {
					arguments[name] = value
				}
				state := l.config(arguments).AsValueMap()
				state["id"], state["address"] = cty.StringVal("*1"), cty.StringVal(old)
				for name, s := range l.r.Schema { // as in a state of v2.24.0
					if s.Default != nil && state[name].IsNull() {
						state[name] = defaultOf(s, l.r.ImpliedType().AttributeType(name))
					}
				}
				l.state = cty.ObjectVal(state)

				for name, value := range c.change {
					arguments[name] = value
				}
				action, planned, _, err := l.plan(l.config(arguments))
				if err != nil {
					t.Fatal(err)
				}
				address := planned.GetAttr("address")
				if action != "update" || address.IsKnown() == c.unknown || !c.unknown && !address.RawEquals(cty.StringVal(old)) {
					t.Errorf("%s with the address %#v, want an unknown one: %v", action, address, c.unknown)
				}
			})
		}
	}
}
