package routeros

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// The Framework serves output as an attribute. A configuration writes it as a block, as before.
func TestBGPOutputKeepsTheBlockSyntax(t *testing.T) {
	const (
		static  = "output {\n    affinity = \"alone\"\n    network  = \"nets\"\n  }"
		dynamic = "dynamic \"output\" {\n    for_each = [\"other\"]\n    content {\n      network = output.value\n    }\n  }"
		none    = "dynamic \"output\" {\n    for_each = []\n    content {\n      network = output.value\n    }\n  }"
	)
	for name, required := range map[string]string{
		"routeros_routing_bgp_template":   "as = \"1\"",
		"routeros_routing_bgp_connection": "as = \"1\"\n  local {\n    role = \"ebgp\"\n  }",
	} {
		for _, framework := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/framework=%v", name, framework), func(t *testing.T) {
				router := &unsetRouter{rows: map[string]MikrotikItem{}, always: MikrotikItem{"output.default-prepend": "0", "output.filter-chain": ""}}
				p, client := NewProvider(), router.client(t, "REST")
				p.ConfigureContextFunc = func(context.Context, *schema.ResourceData) (any, diag.Diagnostics) { return client, nil }
				served := servedNames{}
				if framework {
					served.resources = []string{name}
				}
				config := func(output, value string) string {
					return fmt.Sprintf(`
provider "routeros" {
  hosturl  = "https://127.0.0.1"
  username = "a"
  password = "b"
}
resource %q "t" {
  name = "a"
  %s
  %s
}
output "value" {
  value = %s
}
`, name, required, output, strings.ReplaceAll(value, "OUTPUT", name+".t.output"))
				}
				network := func(want string) resource.TestCheckFunc {
					return resource.ComposeTestCheckFunc(resource.TestCheckOutput("value", want), func(*terraform.State) error {
						if got := router.row()["output.network"]; got != want {
							return fmt.Errorf("the router has the network %q, want %q", got, want)
						}
						return nil
					})
				}
				empty := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}
				resource.UnitTest(t, resource.TestCase{
					ProtoV6ProviderFactories: map[string]func() (tfprotov6.ProviderServer, error){
						"routeros": func() (tfprotov6.ProviderServer, error) { return newMuxServer(context.Background(), p, served) },
					},
					Steps: []resource.TestStep{
						{Config: config(static, "OUTPUT[0].network"), Check: network("nets")},
						{Config: config(static, "OUTPUT[0].network"), ConfigPlanChecks: empty},
						{Config: config(dynamic, "one(OUTPUT[*].network)"), Check: network("other")},
						{Config: config(dynamic, "OUTPUT.0.network"), Check: network("other")},
						{Config: config(static+"\n  "+static, "length(OUTPUT)"), ExpectError: regexp.MustCompile(`(?i)too many (output blocks|list items)`)},
						{Config: config("output {\n    nothing = 1\n  }", "length(OUTPUT)"), ExpectError: regexp.MustCompile(`(?i)unsupported argument`)},
						// A Computed block that the configuration does not have keeps what the router has.
						{Config: config(none, "OUTPUT[0].network"), ConfigPlanChecks: empty, Check: network("other")},
						{Config: config("", "OUTPUT[0].network"), ConfigPlanChecks: empty, Check: network("other")},
					},
				})
			})
		}
	}
}
