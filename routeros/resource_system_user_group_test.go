package routeros

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testUserGroupAddress = "routeros_system_user_group.test"

func TestAccUserGroupTest_basic(t *testing.T) {
	// t.Parallel()
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/user/group", "routeros_system_user_group"),
				Steps: []resource.TestStep{
					{
						Config: testAccUserGroupConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testUserGroupAddress),
							resource.TestCheckResourceAttr(testUserGroupAddress, "name", "terraform"),
						),
					},
				},
			})

		})
	}
}

func testAccUserGroupConfig() string {
	return providerConfig + `

resource "routeros_system_user_group" "test" {
	name        = "terraform"
	policy      = ["api", "!ftp", "!local", "password", "policy", "read", "!reboot", "!rest-api", "!romon", "sensitive", "!sniff", "!ssh", "!telnet", "!test", "!web", "!winbox", "write"]
}	
`
}

// The policies stay if the configuration no longer has them and something else changes. v2.24.0 took all of them from the group.
func TestUserGroupKeepsItsPolicies(t *testing.T) {
	forEachUnsetTransport(t, "routeros_system_user_group", func(t *testing.T, core *unsetCore) {
		name, policy := cty.StringVal("a"), cty.SetVal([]cty.Value{cty.StringVal("api"), cty.StringVal("read")})
		core.apply(unsetConfig{"name": name, "policy": policy})
		core.wantNoChange(unsetConfig{"name": name})
		core.apply(unsetConfig{"name": name, "comment": cty.StringVal("changed")})
		if args, _ := core.router.lastSet(t); args["policy"] != "" || args["comment"] != "changed" {
			t.Errorf("the update sent %v", args)
		}
		if got := core.router.row()["policy"]; got != "api,read" {
			t.Errorf("the group has the policies %q", got)
		}

		core.apply(unsetConfig{"name": name, "policy": cty.SetVal([]cty.Value{cty.StringVal("api")})})
		if args, _ := core.router.lastSet(t); args["policy"] != "api,!read" {
			t.Errorf("the removal of one policy sent %v", args)
		}
	})
}

func TestAccUserGroupTest_keepsPolicies(t *testing.T) {
	const menu, name, address = "/user/group", "routeros_system_user_group", "routeros_system_user_group.kept"
	policies := func(want ...string) resource.TestCheckFunc {
		return testRow(menu, "name=tf-acc-kept", func(row MikrotikItem) error {
			var got []string
			for _, policy := range strings.Split(row["policy"], ",") {
				if !strings.HasPrefix(policy, "!") {
					got = append(got, policy)
				}
			}
			if slices.Sort(got); !slices.Equal(got, want) {
				return fmt.Errorf("the group has the policies %v, want %v", got, want)
			}
			return nil
		})
	}
	config := func(rest string) string {
		return `
resource "` + name + `" "kept" {
  name = "tf-acc-kept"
  ` + rest + `
}
`
	}
	testLiveSteps(t, menu, name,
		resource.TestStep{Config: config(`policy = ["api", "read"]`), Check: policies("api", "read")},
		resource.TestStep{Config: config(`comment = "changed"`), Check: resource.ComposeTestCheckFunc(
			policies("api", "read"), resource.TestCheckResourceAttr(address, "comment", "changed"))},
		resource.TestStep{Config: config(`policy = ["read"]`), Check: policies("read")},
	)
}
