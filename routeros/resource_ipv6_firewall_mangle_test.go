package routeros

import (
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

const testIPv6FirewallMangle = "routeros_ipv6_firewall_mangle.data"

func TestAccIPv6FirewallMangleTest_basic(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/ipv6/firewall/mangle", "routeros_ipv6_firewall_mangle"),
				Steps: []resource.TestStep{
					{
						Config: testAccIPv6FirewallMangleConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testIPv6FirewallMangle),
							resource.TestCheckResourceAttr(testIPv6FirewallMangle, "chain", "prerouting"),
							resource.TestCheckResourceAttr(testIPv6FirewallMangle, "action", "mark-connection"),
							resource.TestCheckResourceAttr(testIPv6FirewallMangle, "new_connection_mark", "test-mark"),
						),
					},
				},
			})

		})
	}
}

func testAccIPv6FirewallMangleConfig() string {
	return providerConfig + `

resource "routeros_ipv6_firewall_mangle" "data" {
	chain = "prerouting"	
	action = "mark-connection"
	new_connection_mark = "test-mark"
	comment = "new-mangle-rule"
}

`
}

const testMangleMenu = "/ipv6/firewall/mangle"

// RouterOS 7.25.3 and 7.26rc4 write a prefix in their own form, and ignore its unset.
func prefixRouter() *unsetRouter {
	router := &unsetRouter{}
	router.hook = func(_ string, args map[string]string) (string, bool) {
		for _, name := range []string{"src-prefix", "dst-prefix"} {
			delete(args, "!"+name)
			if value, ok := args[name]; ok {
				prefix, err := parseIPv6Prefix(value)
				if err != nil {
					return "value of " + name + " expects IPv6 prefix", true
				}
				args[name] = prefix.String()
			}
		}
		return "", false
	}
	return router
}

func TestIPv6FirewallManglePrefixes(t *testing.T) {
	testTransports(t, func(t *testing.T, transport string) {
		core := newUnsetCore(t, transport, "routeros_ipv6_firewall_mangle", prefixRouter())
		rule := func(action, src, dst string) unsetConfig {
			config := unsetConfig{"chain": cty.StringVal("postrouting"), "action": cty.StringVal(action)}
			for name, value := range map[string]string{"src_prefix": src, "dst_prefix": dst} {
				if value != "" {
					config[name] = cty.StringVal(value)
				}
			}
			return config
		}
		want := func(src, dst string) {
			t.Helper()
			if row := core.router.row(); row["src-prefix"] != src || row["dst-prefix"] != dst {
				t.Errorf("the router has %v, want the prefixes %q and %q", row, src, dst)
			}
		}

		core.apply(rule("snpt", "FD00:1:0::5/48", "2001:db8::1"))
		want("fd00:1::/48", "2001:db8::1/128")
		core.wantNoChange(rule("snpt", "FD00:1:0::5/48", "2001:db8::1"))
		core.wantNoChange(rule("snpt", "fd00:1::/48", "2001:db8::1/128"))

		core.apply(rule("snpt", "fd00:2::/48", "2001:db8:2::/48"))
		want("fd00:2::/48", "2001:db8:2::/48")

		core.wantNoChange(rule("snpt", "", ""))
		core.apply(rule("accept", "", ""))
		want("fd00:2::/48", "2001:db8:2::/48")
		core.wantNoChange(rule("accept", "", ""))
	})
}

// v2.24.0 did not read the prefixes, so its state does not have those of a rule that somebody made on the router.
func TestIPv6FirewallManglePrefixesUnknownToTheConfiguration(t *testing.T) {
	testTransports(t, func(t *testing.T, transport string) {
		core := newUnsetCore(t, transport, "routeros_ipv6_firewall_mangle", prefixRouter())
		config := unsetConfig{"chain": cty.StringVal("postrouting"), "action": cty.StringVal("snpt")}
		core.apply(config)
		core.router.hand(MikrotikItem{"src-prefix": "fd00:1::/48", "dst-prefix": "2001:db8:1::/48"})
		core.wantNoChange(config)
	})
}

func TestParseIPv6Prefix(t *testing.T) {
	for value, want := range map[string]string{
		"2001:DB8:1::1/48": "2001:db8:1::/48", "::/0": "::/0", "2001:db8::1": "2001:db8::1/128",
		"": "", "10.0.0.0/8": "", "10.0.0.1": "", "2001:db8::/129": "", "fe80::1%ether1": "", "none": "",
	} {
		got, err := parseIPv6Prefix(value)
		if want == "" && err == nil || want != "" && (err != nil || got.String() != want) {
			t.Errorf("%q: got %v and the error %v, want %q", value, got, err, want)
		}
	}
}

func TestAccIPv6FirewallManglePrefixes(t *testing.T) {
	const name, comment = "routeros_ipv6_firewall_mangle.test", "tf-acc-npt"
	config := func(arguments string) string {
		return providerConfig + "resource \"routeros_ipv6_firewall_mangle\" \"test\" {\n  comment = \"" + comment + "\"\n" + arguments + "}\n"
	}
	step := func(arguments string, action plancheck.ResourceActionType, src, dst string) resource.TestStep {
		return resource.TestStep{
			Config: config(arguments),
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, action)},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
			Check: testAccMenuHas(testMangleMenu, []string{"comment=" + comment}, MikrotikItem{"src-prefix": src, "dst-prefix": dst}),
		}
	}
	const snpt, dnpt = "  chain = \"postrouting\"\n  action = \"snpt\"\n", "  chain = \"prerouting\"\n  action = \"dnpt\"\n"
	testAccResetCase(t, func(string) []resource.TestStep {
		return []resource.TestStep{
			step(snpt+"  src_prefix = \"FD00:1::5/48\"\n  dst_prefix = \"2001:db8:1::/48\"\n", plancheck.ResourceActionCreate, "fd00:1::/48", "2001:db8:1::/48"),
			step(dnpt+"  src_prefix = \"2001:db8:2::/64\"\n  dst_prefix = \"fd00:2::1/128\"\n", plancheck.ResourceActionUpdate, "2001:db8:2::/64", "fd00:2::1/128"),
			// RouterOS reports a new or changed rule as invalid for about a second.
			{ResourceName: name, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"invalid"}},
			step(dnpt, plancheck.ResourceActionNoop, "2001:db8:2::/64", "fd00:2::1/128"),
			step("  chain = \"prerouting\"\n  action = \"accept\"\n", plancheck.ResourceActionUpdate, "2001:db8:2::/64", "fd00:2::1/128"),
		}
	}, testCheckResourceDestroy(testMangleMenu, "routeros_ipv6_firewall_mangle"))
}
