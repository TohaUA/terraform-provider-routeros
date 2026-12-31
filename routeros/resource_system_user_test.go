package routeros

import (
	"fmt"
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

// RouterOS refuses a new user without the argument, but takes an empty password.
func TestUserWithoutPassword(t *testing.T) {
	forEachUnsetTransport(t, "routeros_system_user", func(t *testing.T, core *unsetCore) {
		var sent []string
		core.router.hook = func(command string, args map[string]string) (string, bool) {
			password, ok := args["password"]
			delete(args, "password")
			if ok {
				sent = append(sent, command+" "+password)
			}
			if command == "add" && !ok {
				return "missing =password=", true
			}
			return "", false
		}
		config := unsetConfig{"name": cty.StringVal("a"), "group": cty.StringVal("read")}
		core.apply(config)
		core.wantNoChange(config)
		config["comment"] = cty.StringVal("changed")
		core.apply(config)
		if want := []string{"add "}; !slices.Equal(sent, want) {
			t.Errorf("sent the passwords %q, want %q", sent, want)
		}
	})
}

func TestUserWithoutPasswordIsAWarning(t *testing.T) {
	for _, tc := range []struct {
		name     string
		password cty.Value
		warns    bool
	}{
		{"none", cty.NullVal(cty.String), true},
		{"empty", cty.StringVal(""), false},
		{"a password", cty.StringVal("secret"), false},
	} {
		l := newLife(t, "routeros_system_user", "REST")
		config := l.config(map[string]cty.Value{"name": cty.StringVal("a"), "group": cty.StringVal("read"), "password": tc.password})
		_, planned, private, err := l.plan(config)
		if err == nil {
			err = l.apply(planned, private, config)
		}
		if warns := strings.Contains(strings.Join(l.said, " "), "has no password"); err != nil || warns != tc.warns {
			t.Errorf("%s: warning %t, error %v", tc.name, warns, err)
		}
	}
}

func TestAccUserTest_withoutPassword(t *testing.T) {
	config := func(comment string) string {
		return `
resource "routeros_system_user" "open" {
  name     = "tf-acc-no-password"
  group    = "read"
  address  = "192.0.2.1/32"
  disabled = true
  comment  = "` + comment + `"
}
`
	}
	testLiveSteps(t, "/user", "routeros_system_user",
		resource.TestStep{Config: config("first"), Check: testResourcePrimaryInstanceId("routeros_system_user.open")},
		resource.TestStep{Config: config("second"), Check: resource.TestCheckResourceAttr("routeros_system_user.open", "comment", "second")},
	)
}
