package routeros

import (
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// userManagerPreCheck skips a test that needs the optional user-manager package.
func userManagerPreCheck(t *testing.T) {
	t.Helper()
	testAccPreCheck(t)
	if os.Getenv("ROS_USER_MANAGER_TESTS") != "1" {
		t.Skip("set ROS_USER_MANAGER_TESTS=1 on a disposable router with the user-manager package installed")
	}
}

// RouterOS has no `set` in this menu, so an update can only fail.
func TestUserManagerUserProfileIsReplaced(t *testing.T) {
	for _, framework := range []bool{false, true} {
		for _, argument := range []string{"profile", "user"} {
			t.Run(fmt.Sprintf("%s/framework=%t", argument, framework), func(t *testing.T) {
				l := newLife(t, "routeros_user_manager_user_profile", "REST", framework)
				arguments := map[string]cty.Value{"profile": cty.StringVal("a"), "user": cty.StringVal("a")}
				config := l.config(arguments)
				_, planned, private, err := l.plan(config)
				if err == nil {
					err = l.apply(planned, private, config)
				}
				if err != nil {
					t.Fatal(err)
				}
				if action, _, _, err := l.plan(config); action != "nothing" || err != nil {
					t.Errorf("the second plan: %s, error %v", action, err)
				}
				arguments[argument] = cty.StringVal("b")
				if action, _, _, err := l.plan(l.config(arguments)); action != "replace" || err != nil {
					t.Errorf("a change of %s: %s, error %v", argument, action, err)
				}
			})
		}
	}
}

func TestAccUserManagerUserProfile_replaced(t *testing.T) {
	userManagerPreCheck(t)
	const name = "routeros_user_manager_user_profile"
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			config := func(profile, user string) string {
				return fmt.Sprintf(`%s
resource "routeros_user_manager_profile" "a" {
  name = "tf-acc-a"
}

resource "routeros_user_manager_profile" "b" {
  name = "tf-acc-b"
}

resource "routeros_user_manager_user" "a" {
  name = "tf-acc-a"
}

resource "routeros_user_manager_user" "b" {
  name = "tf-acc-b"
}

resource "routeros_user_manager_user_profile" "test" {
  profile = routeros_user_manager_profile.%s.name
  user    = routeros_user_manager_user.%s.name
}
`, providerConfig, profile, user)
			}
			step := func(profile, user string, action plancheck.ResourceActionType) resource.TestStep {
				return resource.TestStep{
					Config: config(profile, user),
					ConfigPlanChecks: resource.ConfigPlanChecks{
						PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(name+".test", action)},
						PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
					},
					Check: resource.ComposeTestCheckFunc(
						resource.TestCheckResourceAttr(name+".test", "profile", "tf-acc-"+profile),
						resource.TestCheckResourceAttr(name+".test", "user", "tf-acc-"+user),
					),
				}
			}
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testSetTransportEnv(t, transport) },
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/user-manager/user-profile", name),
				Steps: []resource.TestStep{
					step("a", "a", plancheck.ResourceActionCreate),
					step("b", "a", plancheck.ResourceActionReplace),
					step("b", "b", plancheck.ResourceActionReplace),
				},
			})
		})
	}
}
