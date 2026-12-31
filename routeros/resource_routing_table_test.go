package routeros

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

const testRoutingTableAddress = "routeros_routing_table.test_table"

// withoutFib leaves fib out of the reply to an update. No test on a router has shown that REST always has it there.
type withoutFib struct{ Client }

func (c withoutFib) SendRequest(method crudMethod, url *URL, item MikrotikItem, result interface{}) error {
	err := c.Client.SendRequest(method, url, item, result)
	if row, ok := result.(*MikrotikItem); ok && method == crudUpdate {
		delete(*row, "fib")
	}
	return err
}

// RouterOS prints fib without a value, and only for a table that has it. The state keeps the planned value and hides a
// wrong one, so this also looks at what the functions report.
func TestRoutingTableReadsFib(t *testing.T) {
	for _, transport := range testNames {
		for _, fib := range []string{"true", "false"} {
			t.Run(transport+"/"+fib, func(t *testing.T) {
				router := &unsetRouter{rows: map[string]MikrotikItem{}}
				client := withoutFib{router.client(t, transport)}
				declared, reported := ResourceRoutingTable(), ""
				report := func(f schema.UpdateContextFunc) schema.UpdateContextFunc {
					return func(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
						diags := f(ctx, d, m)
						reported = fmt.Sprint(d.Get("fib"))
						return diags
					}
				}
				declared.CreateContext, declared.UpdateContext = report(declared.CreateContext), report(declared.UpdateContext)
				res := flat(declared)
				config := NewResourceConfigRaw(map[string]interface{}{"name": "table", "fib": fib == "true"})
				diff, err := res.Diff(context.Background(), nil, config, client)
				if err != nil {
					t.Fatal(err)
				}
				state, diags := res.Apply(context.Background(), nil, diff, client)
				if diags.HasError() {
					t.Fatal(diags)
				}
				if value, present := router.row()["fib"]; value != "" || present != (fib == "true") {
					t.Errorf("the router has fib %q, present %v", value, present)
				}
				if state.Attributes["fib"] != fib || reported != fib {
					t.Errorf("fib is %s in the state after the create, reported %s, want %s", state.Attributes["fib"], reported, fib)
				}

				reported = ""
				config = NewResourceConfigRaw(map[string]interface{}{"name": "table", "fib": fib == "true", "comment": "new"})
				if diff, err = res.Diff(context.Background(), state, config, client); err != nil {
					t.Fatal(err)
				}
				if state, diags = res.Apply(context.Background(), state, diff, client); diags.HasError() {
					t.Fatal(diags)
				}
				if router.setCount() != 1 || state.Attributes["fib"] != fib || reported != fib {
					t.Errorf("fib is %s in the state after %d updates, reported %s, want %s after one", state.Attributes["fib"], router.setCount(), reported, fib)
				}
			})
		}
	}
}

func TestAccRoutingTableTest_basic(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/routing/table", "routeros_routing_table"),
				Steps: []resource.TestStep{
					{
						Config: testAccRoutingTableConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testRoutingTableAddress),
							resource.TestCheckResourceAttr(testRoutingTableAddress, "name", "to_ISP1"),
						),
					},
					{
						// fib is true by default, and a change of it replaces the table.
						Config: strings.Replace(testAccRoutingTableConfig(), "fib			= false", "", 1),
						Check:  resource.TestCheckResourceAttr(testRoutingTableAddress, "fib", "true"),
					},
				},
			})

		})
	}
}

func testAccRoutingTableConfig() string {
	return providerConfig + `

resource "routeros_routing_table" "test_table" {
	name        = "to_ISP1"
	fib			= false
}
`
}
