package routeros

import (
	"fmt"
	"testing"

	"github.com/hashicorp/go-cty/cty"
)

// A removed argument is reset although a change of its ComputedWhen makes it unknown in the same plan.
func TestResetOfAnUnknownArgument(t *testing.T) {
	for _, transport := range testNames {
		for _, framework := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/framework=%t", transport, framework), func(t *testing.T) {
				l := newLife(t, "routeros_interface_bridge_port", transport, framework)
				l.resetRemoved()
				arguments := map[string]cty.Value{"bridge": cty.StringVal("b"), "interface": cty.StringVal("e"), "hw": cty.False, "disabled": cty.True}
				for _, disabled := range []cty.Value{cty.True, cty.False} {
					arguments["disabled"] = disabled
					l.router.sets = nil
					config := l.config(arguments)
					_, planned, private, err := l.plan(config)
					if err == nil {
						err = l.apply(planned, private, config)
					}
					if err != nil {
						t.Fatal(err)
					}
					delete(arguments, "hw")
				}
				if len(l.router.sets) != 1 || l.router.sets[0]["hw"] != "yes" {
					t.Errorf("sent %v, want the default hw=yes", l.router.sets)
				}
			})
		}
	}
}
