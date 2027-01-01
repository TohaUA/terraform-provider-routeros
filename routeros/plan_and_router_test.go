package routeros

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// What the router gets has to be what the plan shows.

func changeRows(core *unsetCore, values MikrotikItem) {
	core.router.mu.Lock()
	defer core.router.mu.Unlock()
	for _, row := range core.router.rows {
		maps.Copy(row, values)
	}
}

func TestIPv6AddressChangeIsPlanned(t *testing.T) {
	yes, pool := map[string]cty.Value{"eui_64": cty.True}, map[string]cty.Value{"from_pool": cty.StringVal("p")}
	no := map[string]cty.Value{"eui_64": cty.False}
	for _, tc := range []struct {
		name                 string
		arguments            map[string]cty.Value
		reported, configured string
		same                 bool
	}{
		{"the text starts the same", nil, "2001:db8::12/64", "2001:db8::1/64", false},
		{"the text ends the same", nil, "2001:db8::1/64", "::1/64", false},
		{"only the prefix", nil, "2001:db8::12/64", "2001:db8::/64", false},
		{"only the prefix, eui_64 off", no, "2001:db8::12/64", "2001:db8::/64", false},
		{"another length", nil, "2001:db8::1/64", "2001:db8::1/48", false},
		{"another spelling", nil, "2001:db8::1/64", "2001:DB8:0::1/64", true},
		{"completed with EUI-64", yes, "fc00:3::5c30:77ff:fe61:33ac/64", "fc00:3::/64", true},
		{"EUI-64, another prefix", yes, "fc00:3::5c30:77ff:fe61:33ac/64", "fc00:4::/64", false},
		{"EUI-64, a prefix that starts the same", yes, "fc00:3:0:12:5c30:77ff:fe61:33ac/64", "fc00:3:0:1::/64", false},
		{"EUI-64, all groups of the prefix", yes, "fc00:3:0:1:5c30:77ff:fe61:33ac/64", "fc00:3:0:1::/64", true},
		{"completed from the pool", pool, "fc00:3::1/64", "::1/64", true},
		{"pool, the text ends the same", pool, "fc00:3::1:1/64", "::1/64", false},
		{"pool, another last part", pool, "fc00:3::12/64", "::2/64", false},
		{"completed from the pool after 80 bits", pool, "2001:db8:1:2:5::1/80", "::1/80", true},
		{"pool, another last part after 80 bits", pool, "2001:db8:1:2:5::12/80", "::1/80", false},
		{"pool, another length", pool, "fc00:3::1/64", "::1/80", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			forEachUnsetTransport(t, "routeros_ipv6_address", func(t *testing.T, core *unsetCore) {
				config := func(address string) unsetConfig {
					c := unsetConfig{"interface": cty.StringVal("ether1"), "advertise": cty.False, "address": cty.StringVal(address)}
					maps.Copy(c, tc.arguments)
					return c
				}
				core.apply(config(tc.reported))
				if tc.same {
					core.wantNoChange(config(tc.configured))
					return
				}
				core.apply(config(tc.configured))
				if got := core.router.row()["address"]; got != tc.configured {
					t.Errorf("the router has %s, want %s", got, tc.configured)
				}
			})
		})
	}
}

func TestUserGroupIgnoresItsPolicies(t *testing.T) {
	forEachUnsetTransport(t, "routeros_system_user_group", func(t *testing.T, core *unsetCore) {
		config := func(comment string) unsetConfig {
			return unsetConfig{"name": cty.StringVal("a"), "policy": cty.SetVal([]cty.Value{cty.StringVal("api")}), "comment": cty.StringVal(comment)}
		}
		core.apply(config("first"))
		changeRows(core, MikrotikItem{"policy": "api,read,!ftp"})
		core.ignoreChanges = []string{"policy"}
		core.apply(config("second"))
		args, _ := core.router.lastSet(t)
		if policy := "," + args["policy"] + ","; strings.Contains(policy, ",!read,") || args["comment"] != "second" {
			t.Errorf("the update sent %v", args)
		}
		core.wantNoChange(config("second"))

		core.ignoreChanges = nil
		core.apply(config("second"))
		if args, _ := core.router.lastSet(t); args["policy"] != "api,!read" {
			t.Errorf("without ignore_changes the update sent %v", args)
		}
	})
}

// The router has no value, and the configured one is ignored: there is nothing to send, also no zero.
func TestIgnoredArgumentIsNotSent(t *testing.T) {
	forEachUnsetTransport(t, "routeros_wifi_configuration", func(t *testing.T, core *unsetCore) {
		config := func(comment string) unsetConfig {
			return unsetConfig{"name": cty.StringVal("a"), "comment": cty.StringVal(comment), "max_clients": cty.NumberIntVal(7),
				"hide_ssid": cty.True, "ssid": cty.StringVal("b")}
		}
		core.apply(unsetConfig{"name": cty.StringVal("a")})
		core.ignoreChanges = []string{"max_clients", "hide_ssid", "ssid"}
		core.apply(config("first"))
		args, _ := core.router.lastSet(t)
		for _, name := range []string{"max-clients", "hide-ssid", "ssid"} {
			if value, ok := args[name]; ok {
				t.Errorf("the update sent %s=%q", name, value)
			}
		}
		core.ignoreChanges = nil
		core.apply(config("first"))
		if row := core.router.row(); row["max-clients"] != "7" || row["ssid"] != "b" {
			t.Errorf("the router has %v", row)
		}
	})
}

// The same for an empty value: in the apply it looks like one that the plan has seen, and that the router does not print.
// An argument of protectWifi7Inputs, such as max_clients, has 0 in the state then. That is the ignored value, so it still goes out.
func TestIgnoredEmptyValueIsNotSent(t *testing.T) {
	for _, ignored := range []bool{true, false} {
		t.Run(fmt.Sprintf("ignored=%t", ignored), func(t *testing.T) {
			forEachUnsetTransport(t, "routeros_wifi_configuration", func(t *testing.T, core *unsetCore) {
				core.apply(unsetConfig{"name": cty.StringVal("a")})
				if ignored {
					core.ignoreChanges = []string{"antenna_gain", "hide_ssid"}
				}
				config := unsetConfig{"name": cty.StringVal("a"), "comment": cty.StringVal("b"), "antenna_gain": cty.NumberIntVal(0), "hide_ssid": cty.False}
				core.apply(config)
				args, _ := core.router.lastSet(t)
				if args["comment"] != "b" {
					t.Errorf("the update sent %v", args)
				}
				for _, name := range []string{"antenna-gain", "hide-ssid"} {
					if value, ok := args[name]; ok == ignored {
						t.Errorf("sent: %t, %s=%q", ok, name, value)
					}
				}
				core.wantNoChange(config)
			})
		})
	}
}

// An unknown eui_64 can turn out to be true, which keeps the completed address, or false, which does not.
func TestAddressWithUnknownEUI64(t *testing.T) {
	for _, final := range []cty.Value{cty.False, cty.True, cty.NullVal(cty.Bool)} {
		t.Run(fmt.Sprintf("%#v", final), func(t *testing.T) {
			forEachUnsetTransport(t, "routeros_ipv6_address", func(t *testing.T, core *unsetCore) {
				config := func(eui64 cty.Value) unsetConfig {
					return unsetConfig{"interface": cty.StringVal("ether1"), "advertise": cty.False, "eui_64": eui64, "address": cty.StringVal("fc00:3::/64")}
				}
				core.apply(config(cty.True))
				changeRows(core, MikrotikItem{"address": "fc00:3::5c30:77ff:fe61:33ac/64"})
				core.read()
				first, _ := core.plan(config(cty.UnknownVal(cty.Bool)))
				last, _ := core.plan(config(final))
				for _, refused := range refusedResult("the final plan", first, last) {
					t.Error(refused)
				}
				if _, err := core.tryApply(config(final)); err != nil {
					t.Error(err)
				}
			})
		})
	}
}

func TestMissingNameKeepsTheResource(t *testing.T) {
	for typeName, r := range Provider().ResourcesMap {
		if rowSelectors[resourceMenu(r)] != KeyName {
			continue
		}
		t.Run(typeName, func(t *testing.T) {
			forEachUnsetTransport(t, typeName, func(t *testing.T, core *unsetCore) {
				core.router.rows = map[string]MikrotikItem{"*1": {".id": "*1", "name": "a"}}
				core.apply(unsetConfig{"name": cty.StringVal("a")})
				before := core.state
				sets := core.router.setCount()

				_, err := core.tryApply(unsetConfig{"name": cty.StringVal("missing")})
				if err == nil || !strings.Contains(err.Error(), `"missing"`) {
					t.Errorf("error %v, want one with the name", err)
				}
				if !core.state.RawEquals(before) {
					t.Errorf("the state changed from %#v to %#v", before, core.state)
				}
				if core.router.setCount() != sets {
					t.Error("the router got a set command")
				}
				core.wantNoChange(unsetConfig{"name": cty.StringVal("a")})
			})
		})
	}
}

func TestUserAddressWithoutLength(t *testing.T) {
	for _, tc := range []struct {
		configured, reported string
		same                 bool
	}{
		{"192.0.2.1", "192.0.2.1/32", true},
		{"2001:db8::1", "2001:db8::1/128", true},
		{"192.0.2.1,198.51.100.0/24", "192.0.2.1/32,198.51.100.0/24", true},
		{"192.0.2.1", "192.0.2.2/32", false},
		{"192.0.2.1", "192.0.2.1/24", false},
		{"192.0.2.1", "192.0.2.1/32,198.51.100.0/24", false},
	} {
		forEachUnsetTransport(t, "routeros_system_user", func(t *testing.T, core *unsetCore) {
			config := unsetConfig{"name": cty.StringVal("a"), "group": cty.StringVal("read"), "password": cty.StringVal(""), "address": cty.StringVal(tc.configured)}
			core.apply(config)
			changeRows(core, MikrotikItem{"address": tc.reported})
			if tc.same {
				core.wantNoChange(config)
			} else {
				core.apply(config)
			}
		})
	}
}

func wantLive(name, got, want string) error {
	if got != want {
		return fmt.Errorf("RouterOS has %s=%q, want %q", name, got, want)
	}
	return nil
}

func TestAccIPv6AddressSimilarText(t *testing.T) {
	address := func(s string) string {
		return "comment = \"similar\"\ninterface = \"bridge\"\nadvertise = false\naddress = \"2001:db8:TRANSPORT:" + s + "/64\""
	}
	testAccSteps(t, providerConfig, "routeros_ipv6_address", "/ipv6/address", "comment=similar",
		accStep{address("7::12"), MikrotikItem{"address": "2001:db8:TRANSPORT:7::12/64"}, ""},
		accStep{address("7::1"), MikrotikItem{"address": "2001:db8:TRANSPORT:7::1/64"}, ""})
}

func TestAccUserTest_addressWithoutLength(t *testing.T) {
	const menu, name = "/user", "routeros_system_user"
	var steps []resource.TestStep
	for _, tc := range [][2]string{
		{"192.0.2.1", "192.0.2.1/32"},
		{"2001:db8::1", "2001:db8::1/128"},
		{"192.0.2.1,198.51.100.0/24", "192.0.2.1/32,198.51.100.0/24"},
	} {
		address, want := tc[0], tc[1]
		steps = append(steps, resource.TestStep{
			Config: `
resource "` + name + `" "bare" {
  name     = "tf-acc-bare"
  group    = "read"
  disabled = true
  password = ""
  address  = "` + address + `"
}
`,
			Check: testRow(menu, "name=tf-acc-bare", func(row MikrotikItem) error {
				t.Logf("RouterOS reports %q as %q", address, row["address"])
				return wantLive("address", row["address"], want)
			}),
		})
	}
	testLiveSteps(t, menu, name, steps...)
}

func TestAccUserGroupTest_ignoresPolicies(t *testing.T) {
	const menu, name = "/user/group", "routeros_system_user_group"
	config := func(comment string) string {
		return `
resource "` + name + `" "ignored" {
  name    = "tf-acc-ignored"
  policy  = ["api"]
  comment = "` + comment + `"
  lifecycle {
    ignore_changes = [policy]
  }
}
`
	}
	addRead := func() {
		client := testAccProvider.Meta().(Client)
		rows, err := ReadItemsFiltered([]string{"name=tf-acc-ignored"}, menu, client)
		if err != nil || len(*rows) != 1 {
			t.Fatalf("the router has %v, error %v", rows, err)
		}
		if _, err := UpdateItem(&ItemId{Id, (*rows)[0].GetID(Id)}, menu, MikrotikItem{"policy": "api,read"}, client); err != nil {
			t.Fatal(err)
		}
	}
	testLiveSteps(t, menu, name,
		resource.TestStep{Config: config("first")},
		resource.TestStep{PreConfig: addRead, Config: config("second"), Check: testRow(menu, "name=tf-acc-ignored", func(row MikrotikItem) error {
			policy := "," + row["policy"] + ","
			if !strings.Contains(policy, ",read,") {
				return wantLive("policy", row["policy"], "api,read")
			}
			return wantLive("comment", row["comment"], "second")
		})},
	)
}

func TestAccHotspotServicePortMissingName(t *testing.T) {
	const name = "routeros_ip_hotspot_service_port"
	config := func(port string) string {
		return `
resource "` + name + `" "named" {
  name = "` + port + `"
}
`
	}
	testLiveSteps(t, "", name,
		resource.TestStep{Config: config("ftp")},
		resource.TestStep{Config: config("missing"), ExpectError: regexp.MustCompile(`"missing"`)},
		resource.TestStep{Config: config("ftp"), PlanOnly: true},
	)
}

// An account without the `sensitive` policy reads a mask. With ignore_changes that is in the state, and it must not go back.
func TestIgnoredSecretIsNotSent(t *testing.T) {
	forEachUnsetTransport(t, "routeros_capsman_security", func(t *testing.T, core *unsetCore) {
		config := func(comment string) unsetConfig {
			return unsetConfig{"name": cty.StringVal("a"), "passphrase": cty.StringVal("a real secret"), "comment": cty.StringVal(comment)}
		}
		core.apply(config("first"))
		changeRows(core, MikrotikItem{"passphrase": "*****"})
		core.ignoreChanges = []string{"passphrase"}
		core.apply(config("second"))
		if args, _ := core.router.lastSet(t); args["comment"] != "second" || args["passphrase"] != "" {
			t.Errorf("the update sent %v", args)
		}
		core.ignoreChanges = nil
		core.apply(config("second"))
		if got := core.router.row()["passphrase"]; got != "a real secret" {
			t.Errorf("without ignore_changes the router has %q", got)
		}
	})
}

func TestIgnoredBlockIsNotSent(t *testing.T) {
	forEachUnsetTransport(t, "routeros_routing_bgp_connection", func(t *testing.T, core *unsetCore) {
		block := func(name string, values map[string]cty.Value) cty.Value {
			attributes := map[string]cty.Value{}
			for attribute, attributeType := range core.block.AttributeType(name).ElementType().AttributeTypes() {
				attributes[attribute] = cty.NullVal(attributeType)
			}
			maps.Copy(attributes, values)
			return cty.ListVal([]cty.Value{cty.ObjectVal(attributes)})
		}
		config := func(comment string, output map[string]cty.Value) unsetConfig {
			return unsetConfig{"name": cty.StringVal("a"), "as": cty.StringVal("1"), "comment": cty.StringVal(comment),
				"local":  block("local", map[string]cty.Value{"role": cty.StringVal("ebgp")}),
				"remote": block("remote", map[string]cty.Value{"address": cty.StringVal("192.0.2.1")}),
				"output": block("output", output)}
		}
		chain := cty.StringVal("x")
		more := map[string]cty.Value{"filter_chain": chain, "default_prepend": cty.NumberIntVal(3), "keep_sent_attributes": cty.True,
			"network": cty.StringVal("n"), "affinity": cty.StringVal("alone")}
		core.apply(config("first", map[string]cty.Value{"filter_chain": chain}))
		core.ignoreChanges = []string{"output"}
		core.apply(config("second", more))
		args, _ := core.router.lastSet(t)
		for _, name := range []string{"output.default-prepend", "output.keep-sent-attributes", "output.network", "output.affinity"} {
			if value, ok := args[name]; ok {
				t.Errorf("the update sent %s=%q", name, value)
			}
		}
		core.ignoreChanges = nil
		core.apply(config("second", more))
		if row := core.router.row(); row["output.default-prepend"] != "3" || row["output.affinity"] != "alone" {
			t.Errorf("without ignore_changes the router has %v", row)
		}
	})
}

// A command has no value on the router, so it needs the one in the state.
func TestCommandSendsItsIgnoredSecret(t *testing.T) {
	forEachUnsetTransport(t, "routeros_tool_fetch", func(t *testing.T, core *unsetCore) {
		var sent []string
		core.router.hook = func(command string, args map[string]string) (string, bool) {
			if command == "fetch" {
				sent = append(sent, args["password"])
				return "", true
			}
			return "", false
		}
		config := func(password, trigger string) unsetConfig {
			return unsetConfig{"url": cty.StringVal("https://192.0.2.1"), "user": cty.StringVal("u"), "password": cty.StringVal(password),
				"triggers": stringMap(map[string]string{"run": trigger})}
		}
		core.apply(config("old", "1"))
		core.ignoreChanges = []string{"password"}
		core.apply(config("new", "2"))
		if want := []string{"old", "old"}; !slices.Equal(sent, want) {
			t.Errorf("the commands had the passwords %q, want %q", sent, want)
		}
	})
}
