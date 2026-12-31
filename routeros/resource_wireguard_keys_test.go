package routeros

import (
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testResourceWireGuardKeys = "routeros_wireguard_keys.keys"

// The keys are random, so TestLivesAreTheSame cannot compare them. Only another number may replace them.
func TestWireGuardKeysStayTheSame(t *testing.T) {
	for _, framework := range []bool{false, true} {
		l := newLife(t, "routeros_wireguard_keys", "REST", framework)
		step := func(number cty.Value, want string) (planned cty.Value) {
			t.Helper()
			config := l.config(map[string]cty.Value{"number": number})
			if err := l.read(); err != nil {
				t.Fatal(err)
			}
			action, planned, private, err := l.plan(config)
			if err != nil {
				t.Fatal(err)
			}
			if action != want {
				t.Errorf("framework %v: the plan is %s, want %s", framework, action, want)
			}
			if action == "create" {
				if err := l.apply(planned, private, config); err != nil {
					t.Fatal(err)
				}
			}
			return planned
		}
		one, two := cty.NumberIntVal(1), cty.NumberIntVal(2)
		if planned := step(cty.NullVal(cty.Number), "create"); planned.GetAttr("keys").IsKnown() {
			t.Errorf("framework %v: the plan knows the keys before they exist", framework)
		}
		if n := l.state.GetAttr("keys").LengthInt(); n != 1 {
			t.Errorf("framework %v: %d key sets, want 1", framework, n)
		}
		step(cty.NullVal(cty.Number), "nothing")
		step(one, "nothing")
		step(two, "replace")
	}
}

func TestAccResourceWireGuardKeys_basic(t *testing.T) {
	// t.Parallel()
	t.Run("WG keys", func(t *testing.T) {
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
			Steps: []resource.TestStep{
				{
					Config: testAccResourceWireGuardKeysConfig(),
					Check: resource.ComposeTestCheckFunc(
						testResourcePrimaryInstanceId(testResourceWireGuardKeys),
						resource.TestCheckResourceAttr(testResourceWireGuardKeys, "number", "3"),
					),
				},
			},
		})

	})
}

func testAccResourceWireGuardKeysConfig() string {
	return `

provider "routeros" {
	insecure = true
}

resource "routeros_wireguard_keys" "keys" {
	number = 3
}
`
}
