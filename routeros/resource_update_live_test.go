package routeros

import (
	"fmt"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// refuses makes the router refuse the command if it has one of the arguments, as RouterOS does.
func (r *unsetRouter) refuses(command string, arguments ...string) {
	r.hook = func(got string, args map[string]string) (string, bool) {
		for _, argument := range arguments {
			if _, ok := args[argument]; ok && got == command {
				return "unknown parameter " + argument, true
			}
		}
		return "", false
	}
}

// testLiveSteps runs the steps over each transport. A Config needs no provider block.
func testLiveSteps(t *testing.T, menu, typeName string, steps ...resource.TestStep) {
	t.Helper()
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			own := slices.Clone(steps)
			for i := range own {
				if own[i].Config != "" {
					own[i].Config = providerConfig + own[i].Config
				}
			}
			test := resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, transport)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps:                    own,
			}
			if menu != "" {
				test.CheckDestroy = testCheckResourceDestroy(menu, typeName)
			}
			resource.Test(t, test)
		})
	}
}

// testRow gives the only entry with this property to check.
func testRow(menu, filter string, check func(row MikrotikItem) error) resource.TestCheckFunc {
	return func(*terraform.State) error {
		rows, err := ReadItemsFiltered([]string{filter}, menu, testAccProvider.Meta().(Client))
		if err != nil {
			return err
		}
		if len(*rows) != 1 {
			return fmt.Errorf("%s has %d entries with %s", menu, len(*rows), filter)
		}
		return check((*rows)[0])
	}
}
