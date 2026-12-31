package routeros

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

func sortedWords(list string) string {
	words := splitWords(list)
	slices.Sort(words)
	return strings.Join(words, ",")
}

// The rows are what RouterOS 7.26rc4 printed after a write with the old names. A router that was upgraded from 7.25.3 printed
// the same for the groups it had before.
func TestUserGroupAuthsOfRouterOS726(t *testing.T) {
	menu := ResourceUserManagerUserGroup().Schema
	for _, tc := range []struct{ outer, inner, allowed, offered string }{
		{"pap", "", "pap", ""},
		{"chap", "", "chap", ""},
		{"mschap1", "", "mschap1", ""},
		{"mschap2", "", "mschap2", ""},
		{"eap-tls", "", "eap-tls", "tls"},
		{"eap-ttls", "", "", "ttls"},
		{"eap-peap", "", "", "peap"},
		{"eap-mschap2", "", "eap-mschap2", "mschap2"},
		{"", "ttls-pap", "eap-ttls-pap", ""},
		{"", "ttls-chap", "eap-ttls-chap", ""},
		{"", "ttls-mschap1", "eap-ttls-mschap1", ""},
		{"", "ttls-mschap2", "eap-ttls-mschap2", ""},
		{"", "peap-mschap2", "eap-peap-mschap2", ""},
		{"", "", "", ""},
		{"eap-peap", "ttls-pap", "eap-ttls-pap", "peap"},
		{"pap,eap-tls,eap-ttls,eap-peap", "ttls-chap,peap-mschap2", "pap,eap-tls,eap-ttls-chap,eap-peap-mschap2", "tls,ttls,peap"},
	} {
		written := userGroupToNew(MikrotikItem{"name": "a", "outer-auths": tc.outer, "inner-auths": tc.inner})
		if len(written) != 3 || sortedWords(written["allowed-auth-methods"]) != sortedWords(tc.allowed) ||
			sortedWords(written["offered-eap-methods"]) != sortedWords(tc.offered) {
			t.Errorf("%+v: written %v", tc, written)
		}
		read := normalizeUserGroupRead(MikrotikItem{"name": "a", "allowed-auth-methods": tc.allowed, "offered-eap-methods": tc.offered}, menu)
		if len(read) != 3 || sortedWords(read["outer-auths"]) != sortedWords(tc.outer) || sortedWords(read["inner-auths"]) != sortedWords(tc.inner) {
			t.Errorf("%+v: read %v", tc, read)
		}
	}
	// The built-in group default-anonymous of a new 7.26rc4. The old names have nothing for a method that is only offered.
	read := normalizeUserGroupRead(MikrotikItem{"allowed-auth-methods": "", "offered-eap-methods": "tls,ttls,peap,mschap2"}, menu)
	if sortedWords(read["outer-auths"]) != "eap-peap,eap-ttls" || read["inner-auths"] != "" {
		t.Errorf("default-anonymous: %v", read)
	}
}

// A router knows only the names of its version, and an upgrade of the router to 7.26 is no change.
func TestUserGroupAuthsFollowTheVersion(t *testing.T) {
	const name = "routeros_user_manager_user_group"
	words := func(words ...string) cty.Value {
		var values []cty.Value
		for _, word := range words {
			values = append(values, cty.StringVal(word))
		}
		return cty.SetVal(values)
	}
	for _, transport := range testNames {
		for _, framework := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/framework=%t", transport, framework), func(t *testing.T) {
				l := newLife(t, name, transport, framework)
				l.router.rows = map[string]MikrotikItem{}
				version, unknown := "7.25.3", []string{"allowed-auth-methods", "offered-eap-methods"}
				l.router.hook = func(command string, args map[string]string) (string, bool) {
					if command == "add" || command == "set" {
						for _, name := range unknown {
							if _, ok := args[name]; ok {
								return "unknown parameter " + name, true
							}
						}
					}
					return "", false
				}
				connect := func() {
					switch client := l.server.provider.Meta().(type) {
					case *RestClient:
						client.Version = version
					case *ApiClient:
						client.Version = version
					default:
						t.Fatalf("client %T", client)
					}
				}
				run := func(want string, arguments map[string]cty.Value) {
					t.Helper()
					arguments["name"] = cty.StringVal("a")
					config := l.config(arguments)
					err := l.read()
					var action string
					if err == nil {
						var planned cty.Value
						var private []byte
						if action, planned, private, err = l.plan(config); err == nil && action != "nothing" {
							err = l.apply(planned, private, config)
						}
					}
					if err != nil || action != want {
						t.Fatalf("%s, error %v, want %s", action, err, want)
					}
				}
				row := func() MikrotikItem {
					l.router.mu.Lock()
					defer l.router.mu.Unlock()
					for _, row := range l.router.rows {
						return row
					}
					t.Fatal("no row")
					return nil
				}
				first := func() map[string]cty.Value {
					return map[string]cty.Value{"outer_auths": words("pap", "eap-tls", "eap-ttls"), "inner_auths": words("ttls-pap")}
				}

				connect()
				run("create", first())
				if got := row(); sortedWords(got["outer-auths"]) != "eap-tls,eap-ttls,pap" || got["inner-auths"] != "ttls-pap" {
					t.Fatalf("7.25.3 has %v", got)
				}
				run("nothing", first())

				version, unknown = "7.26", []string{"outer-auths", "inner-auths"}
				old := row()
				delete(old, "outer-auths")
				delete(old, "inner-auths")
				old["allowed-auth-methods"], old["offered-eap-methods"] = "pap,eap-tls,eap-ttls-pap", "tls,ttls"
				connect()
				run("nothing", first())

				run("update", map[string]cty.Value{"outer_auths": words("pap", "eap-peap"), "inner_auths": words("peap-mschap2")})
				if got := row(); sortedWords(got["allowed-auth-methods"]) != "eap-peap-mschap2,pap" || got["offered-eap-methods"] != "peap" {
					t.Errorf("7.26 has %v after the update", got)
				}
				run("nothing", map[string]cty.Value{"outer_auths": words("pap", "eap-peap"), "inner_auths": words("peap-mschap2")})
				run("update", map[string]cty.Value{"outer_auths": words("pap", "eap-peap")})
				if got := row(); got["allowed-auth-methods"] != "pap" || got["offered-eap-methods"] != "peap" {
					t.Errorf("7.26 has %v after the removal of inner_auths", got)
				}
				row()["allowed-auth-methods"] = "chap" // at the console
				run("update", map[string]cty.Value{"outer_auths": words("pap", "eap-peap")})
				if got := row(); got["allowed-auth-methods"] != "pap" {
					t.Errorf("7.26 has %v after the repair", got)
				}
			})
		}
	}
}

func TestAccUserManagerUserGroup_auths(t *testing.T) {
	userManagerPreCheck(t)
	const name = "routeros_user_manager_user_group"
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			step := func(outer, inner string) resource.TestStep {
				return resource.TestStep{
					Config: fmt.Sprintf("%s\nresource %q \"test\" {\n  name = \"tf-acc-auths\"\n  outer_auths = %s\n  inner_auths = %s\n}\n",
						providerConfig, name, outer, inner),
					ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				}
			}
			imported := resource.TestStep{ResourceName: name + ".test", ImportState: true, ImportStateVerify: true}
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testSetTransportEnv(t, transport) },
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy(userGroupMenu, name),
				Steps: []resource.TestStep{
					step(`["pap", "chap", "mschap1", "mschap2", "eap-tls", "eap-ttls", "eap-peap", "eap-mschap2"]`,
						`["ttls-pap", "ttls-chap", "ttls-mschap1", "ttls-mschap2", "peap-mschap2"]`),
					imported,
					step(`["eap-peap", "pap"]`, `["peap-mschap2"]`),
					imported,
					step(`["eap-ttls"]`, `null`),
					imported,
				},
			})
		})
	}
}
