package routeros

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testUserAddress = "routeros_system_user.test"

func TestAccUserTest_basic(t *testing.T) {
	// t.Parallel()
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/user", "routeros_system_user"),
				Steps: []resource.TestStep{
					{
						Config: testAccUserConfig("secret", 1),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testUserAddress),
							resource.TestCheckResourceAttr(testUserAddress, "name", "test-user-1"),
							resource.TestCheckResourceAttr(testUserAddress, "password_wo_version", "1"),
							resource.TestCheckNoResourceAttr(testUserAddress, "password"),
						),
					},
					{
						Config: testAccUserConfig("secret2", 2),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testUserAddress),
							resource.TestCheckResourceAttr(testUserAddress, "password_wo_version", "2"),
							resource.TestCheckNoResourceAttr(testUserAddress, "password"),
						),
					},
				},
			})

		})
	}
}

func testAccUserConfig(password string, version int) string {
	return providerConfig + fmt.Sprintf(`

resource "routeros_system_user" "test" {
	name                = "test-user-1"
	address             = "0.0.0.0/0"
	group               = "read"
	password            = %q
	password_wo_version = %d
	comment             = "Test User"
}
`, password, version)
}

// A forgotten password must not give a user whom everybody can use.
func TestUserWithoutPassword(t *testing.T) {
	forEachUnsetTransport(t, "routeros_system_user", func(t *testing.T, core *unsetCore) {
		var sent []string
		core.router.hook = func(command string, args map[string]string) (string, bool) {
			if password, ok := args["password"]; ok || command == "add" {
				sent = append(sent, fmt.Sprintf("%s %t %q", command, ok, password))
			}
			delete(args, "password") // RouterOS does not print it
			return "", false
		}
		config := func(comment string) unsetConfig {
			return unsetConfig{"name": cty.StringVal("a"), "group": cty.StringVal("read"), "comment": cty.StringVal(comment)}
		}
		resp, err := core.server.PlanResourceChange(context.Background(), core.planRequest(config("first")))
		if err == nil {
			err = unsetErrors(resp.Diagnostics)
		}
		if err == nil || !strings.Contains(err.Error(), `the new user "a" has no password`) || !strings.Contains(err.Error(), "password_wo_version") {
			t.Errorf("error %v", err)
		}
		if len(sent) != 0 || len(core.router.rows) != 0 {
			t.Fatalf("the router got %q and has %v", sent, core.router.rows)
		}

		empty := config("first")
		empty["password"] = cty.StringVal("")
		core.apply(empty)
		core.wantNoChange(empty)

		// An existing user needs no password in the configuration.
		core.wantNoChange(config("first"))
		core.apply(config("second"))
		if got := core.router.row()["comment"]; got != "second" {
			t.Errorf("the comment is %q", got)
		}
		if want := []string{`add true ""`}; !slices.Equal(sent, want) {
			t.Errorf("sent the passwords %q, want %q", sent, want)
		}
	})
}

func TestUserPasswordInThePlan(t *testing.T) {
	user := func(name, password cty.Value) (*life, cty.Value) {
		l := newLife(t, "routeros_system_user", "REST")
		return l, l.config(map[string]cty.Value{"name": name, "group": cty.StringVal("read"), "password": password})
	}
	name, none, unknown := cty.StringVal("a"), cty.NullVal(cty.String), cty.UnknownVal(cty.String)
	for _, tc := range []struct {
		title          string
		name, password cty.Value
		want           string
	}{
		{"none", name, none, `the new user "a" has no password`},
		{"none, and the name is not known", unknown, none, "a new user has no password"},
		{"empty", name, cty.StringVal(""), ""},
		{"not known", name, unknown, ""},
	} {
		l, config := user(tc.name, tc.password)
		if _, _, _, err := l.plan(config); (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %v, want %q", tc.title, err, tc.want)
		}
	}

	// It turns out to be null only in the apply.
	l, config := user(name, unknown)
	_, planned, private, err := l.plan(config)
	if err != nil {
		t.Fatal(err)
	}
	l.router.hook = func(command string, args map[string]string) (string, bool) {
		if command == "add" {
			t.Errorf("sent %v", args)
		}
		return "", false
	}
	_, config = user(name, none)
	if err := l.apply(planned, private, config); err == nil || !strings.Contains(err.Error(), "has no password") {
		t.Errorf("error %v", err)
	}
}

func TestAccUserTest_withoutPassword(t *testing.T) {
	const menu, name, address = "/user", "routeros_system_user", "routeros_system_user.open"
	config := func(comment, rest string) string {
		return `
resource "` + name + `" "open" {
  name     = "tf-acc-no-password"
  group    = "read"
  address  = "192.0.2.1/32"
  disabled = true
  comment  = "` + comment + `"
  ` + rest + `
}
`
	}
	absent := func() {
		rows, err := ReadItemsFiltered([]string{"name=tf-acc-no-password"}, menu, testAccProvider.Meta().(Client))
		if err != nil || len(*rows) != 0 {
			t.Errorf("after the refusal the router has %v, error %v", rows, err)
		}
	}
	testLiveSteps(t, menu, name,
		resource.TestStep{Config: config("first", ""), ExpectError: regexp.MustCompile(`the new user\s+"tf-acc-no-password"\s+has\s+no\s+password`)},
		resource.TestStep{PreConfig: absent, Config: config("first", `password = ""`), Check: testResourcePrimaryInstanceId(address)},
		resource.TestStep{Config: config("second", ""), Check: resource.TestCheckResourceAttr(address, "comment", "second")},
		resource.TestStep{ResourceName: address, ImportState: true, ImportStateId: "name=tf-acc-no-password", ImportStateVerify: true},
	)
}
