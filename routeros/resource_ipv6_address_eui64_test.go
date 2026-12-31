package routeros

import (
	"fmt"
	"testing"

	"github.com/hashicorp/go-cty/cty"
)

// With EUI-64 the address has the MAC address of the interface, so the router changes it when the interface changes. Other
// resources refer to the address: it stays in the plan of every other update.
func TestIPv6AddressFollowsTheInterfaceWithEUI64(t *testing.T) {
	const old = "2001:db8::1111:22ff:fe33:4455/64"
	for _, c := range []struct {
		name    string
		config  map[string]cty.Value
		changed string
		unknown bool
	}{
		{"moved", map[string]cty.Value{"eui_64": cty.True}, KeyInterface, true},
		{"not_moved", map[string]cty.Value{"eui_64": cty.True}, KeyComment, false},
		{"moved_without_eui_64", map[string]cty.Value{"eui_64": cty.False}, KeyInterface, false},
		{"moved_eui_64_not_configured", nil, KeyInterface, false},
		// Terraform accepts no unknown value for a configured one.
		{"moved_with_a_configured_prefix", map[string]cty.Value{"eui_64": cty.True, "address": cty.StringVal("2001:db8::/64")}, KeyInterface, false},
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

				arguments[c.changed] = cty.StringVal("ether2")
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
