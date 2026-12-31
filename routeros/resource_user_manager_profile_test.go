package routeros

import (
	"fmt"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

func TestUserManagerProfileValues(t *testing.T) {
	null, text := cty.NullVal(cty.String), cty.StringVal
	for _, tc := range []struct {
		attribute string
		router    string
		config    cty.Value
		action    string
	}{
		{"validity", "4w2d", text("30d"), "nothing"},
		{"validity", "4w2d", text("720h"), "nothing"},
		{"validity", "4w2d", text("31d"), "update"},
		{"validity", "4w2d", text("unlimited"), "update"},
		{"validity", "4w2d", null, "update"}, // back to the default
		{"validity", "unlimited", null, "nothing"},
		{"validity", "unlimited", text("0s"), "nothing"},
		{"validity", "unlimited", text(""), "nothing"},
		{"validity", "unlimited", text("30d"), "update"},
		{"name_for_users", "a", text(""), "nothing"},
		{"name_for_users", "", text(""), "nothing"},
		{"name_for_users", "Shown", text(""), "update"},
		{"name_for_users", "a", text("Shown"), "update"},
		{"name_for_users", "Shown", null, "nothing"},
	} {
		for _, framework := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%q/%#v/framework=%t", tc.attribute, tc.router, tc.config, framework), func(t *testing.T) {
				l := newLife(t, "routeros_user_manager_profile", "REST", framework)
				l.router.rows = map[string]MikrotikItem{"*1": {
					".id": "*1", "name": "a", "name-for-users": "a", "override-shared-users": "off", "price": "0",
					"starts-when": "assigned", "validity": "unlimited",
				}}
				l.router.rows["*1"][SnakeToKebab(tc.attribute)] = tc.router
				l.state = l.config(map[string]cty.Value{"id": text("*1"), "name": text("a")})
				if err := l.read(); err != nil {
					t.Fatal(err)
				}
				action, _, _, err := l.plan(l.config(map[string]cty.Value{"name": text("a"), tc.attribute: tc.config}))
				if err != nil || action != tc.action {
					t.Errorf("%s, error %v, want %s", action, err, tc.action)
				}
			})
		}
	}
}

func TestAccUserManagerProfile_values(t *testing.T) {
	userManagerPreCheck(t)
	const name = "routeros_user_manager_profile"
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			step := func(profile, arguments string) resource.TestStep {
				return resource.TestStep{
					Config:           fmt.Sprintf("%s\nresource %q \"test\" {\n  name = %q\n%s\n}\n", providerConfig, name, profile, arguments),
					ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				}
			}
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testSetTransportEnv(t, transport) },
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/user-manager/profile", name),
				Steps: []resource.TestStep{
					step("tf-acc-values", "  validity = \"30d\"\n  name_for_users = \"\""),
					step("tf-acc-values", "  validity = \"720h\"\n  name_for_users = \"\"\n  price = 1"),
					step("tf-acc-renamed", "  validity = \"0s\"\n  name_for_users = \"\""),
					step("tf-acc-renamed", "  validity = \"90m\"\n  name_for_users = \"Shown\""),
					step("tf-acc-renamed", "  name_for_users = \"\""),
				},
			})
		})
	}
}
