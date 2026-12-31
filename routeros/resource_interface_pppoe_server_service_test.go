package routeros

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

const (
	pppoeServerServiceMenu = "/interface/pppoe-server/server"
	pppoeServerServiceType = "routeros_interface_pppoe_server_service"
	testPPPoEServerService = pppoeServerServiceType + ".test"
)

// What RouterOS 7.25.3 and 7.26rc4 print for a new server. An `accept-empty-service` of yes is not printed.
var pppoeServerServiceDefaults = MikrotikItem{
	"accept-untagged": "true", "authentication": "pap,chap,mschap1,mschap2", "default-profile": "default", "disabled": "true",
	"invalid": "false", "keepalive-timeout": "10", "max-mru": "auto", "max-mtu": "auto", "max-sessions": "unlimited",
	"mrru": "disabled", "one-session-per-host": "false", "pado-delay": "0", "pppoe-over-vlan-range": "", "service-name": "",
}

// The values and the answers are those of RouterOS 7.25.3 and 7.26rc4.
func TestPPPoEServerServiceValues(t *testing.T) {
	s := ResourceInterfacePPPoEServerService().Schema
	for name, tc := range map[string]struct {
		valid, invalid []interface{}
	}{
		"keepalive_timeout": {[]interface{}{"disabled", "0", "1", "10", "65536", "2147483647"}, []interface{}{"2147483648", "10s", "1m", "00:01:00", "-1", "", "010"}},
		"max_mru":           {[]interface{}{"auto", "512", "1492", "16384"}, []interface{}{"0", "511", "16385", "disabled", ""}},
		"max_mtu":           {[]interface{}{"auto", "512", "1492", "16384"}, []interface{}{"0", "511", "16385", "disabled", ""}},
		"max_sessions":      {[]interface{}{"unlimited", "0", "5", "4294967295"}, []interface{}{"4294967296", "-1", ""}},
		"mrru":              {[]interface{}{"disabled", "1500", "1600", "16384"}, []interface{}{"0", "1499", "16385", "auto", ""}},
		"pado_delay":        {[]interface{}{0, 10000}, []interface{}{-1, 10001}},
		"pppoe_over_vlan_range": {
			[]interface{}{"", "100", "1-4094", "5-5", "100-115,120,122,128-130", "120,100-115", "100-110,105-120", "100,100", "100-115, 120"},
			[]interface{}{"0", "4095", "1-4095", "10-5", "100-", "-100", "100 ", "1 -5", "120 ,130", "1-2-3", "abc", "1,abc"},
		},
	} {
		for want, values := range map[bool][]interface{}{true: tc.valid, false: tc.invalid} {
			for _, value := range values {
				if _, errs := s[name].ValidateFunc(value, name); (len(errs) == 0) != want {
					t.Errorf("%s = %#v: errors %v, want it to be valid: %v", name, value, errs, want)
				}
			}
		}
	}
}

// A configured value and what RouterOS 7.25.3 and 7.26rc4 print for it.
func TestNormalizeVLANRanges(t *testing.T) {
	for value, want := range map[string]string{
		"": "", "100": "100", "100-115,120": "100-115,120", "120,100-115": "120,100-115", "100-110,105-120": "100-110,105-120",
		"100,100": "100,100", "5-5": "5", "5-05": "5", "01": "1", "010": "8", "0x10-0x20": "16-32", "+5": "5", " 100": "100",
		"100,  7": "100,7", "1- 5": "1-5", "100,,200": "100,200", ",100": "100", "100,": "100", ",": "",
	} {
		if got, err := normalizeVLANRanges(value); err != nil || got != want {
			t.Errorf("%q becomes %q (error %v), want %q", value, got, err, want)
		}
	}
}

func pppoeServerService(more unsetConfig) unsetConfig {
	config := unsetConfig{"interface": cty.StringVal("ether2")}
	for name, value := range more {
		config[name] = value
	}
	return config
}

func forEachPPPoEServerService(t *testing.T, test func(t *testing.T, core *unsetCore)) {
	t.Helper()
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			test(t, newUnsetCore(t, transport, pppoeServerServiceType, &unsetRouter{always: pppoeServerServiceDefaults}))
		})
	}
}

// RouterOS cannot unset a property of this menu, so a removal has to send the default.
func TestPPPoEServerServiceRemovedArguments(t *testing.T) {
	forEachPPPoEServerService(t, func(t *testing.T, core *unsetCore) {
		full := pppoeServerService(unsetConfig{
			"accept_empty_service": cty.False, "accept_untagged": cty.False, "default_profile": cty.StringVal("default-encryption"),
			"disabled": cty.False, "keepalive_timeout": cty.StringVal("30"), "max_mru": cty.StringVal("1492"),
			"max_mtu": cty.StringVal("1492"), "max_sessions": cty.StringVal("5"), "mrru": cty.StringVal("1600"),
			"one_session_per_host": cty.True, "pado_delay": cty.NumberIntVal(5), "pppoe_over_vlan_range": cty.StringVal("100-115,120"),
			"service_name": cty.StringVal("isp"), "comment": cty.StringVal("comment"),
			"authentication": cty.SetVal([]cty.Value{cty.StringVal("mschap2")}),
		})
		core.apply(full)
		core.wantNoChange(full)

		core.apply(pppoeServerService(nil))
		want := MikrotikItem{
			"accept-empty-service": "yes", "accept-untagged": "yes", "default-profile": "default", "disabled": "yes",
			"keepalive-timeout": "10", "max-mru": "auto", "max-mtu": "auto", "max-sessions": "unlimited", "mrru": "disabled",
			"one-session-per-host": "no", "pado-delay": "0", "pppoe-over-vlan-range": "", "service-name": "", "comment": "",
			// A removal must not open the server to weaker methods.
			"authentication": "mschap2",
		}
		args, unset := core.router.lastSet(t)
		for name, value := range want {
			if got, ok := args[name]; !ok || got != value {
				t.Errorf("the update sent %s=%q (%v), want %q", name, got, ok, value)
			}
		}
		if len(unset) != 0 {
			t.Errorf("the update unset %v", unset)
		}
		core.wantNoChange(pppoeServerService(nil))
	})
}

// RouterOS prints accept-empty-service only while it is no.
func TestPPPoEServerServiceAcceptEmptyServiceDrift(t *testing.T) {
	forEachPPPoEServerService(t, func(t *testing.T, core *unsetCore) {
		config := pppoeServerService(unsetConfig{"accept_empty_service": cty.False})
		core.apply(config)
		core.router.hand(MikrotikItem{"!accept-empty-service": ""}) // set accept-empty-service=yes
		core.read()
		if got := core.state.GetAttr("accept_empty_service"); !got.RawEquals(cty.True) {
			t.Errorf("accept_empty_service = %#v, want true", got)
		}
		core.apply(config)
		if args, _ := core.router.lastSet(t); args["accept-empty-service"] != "no" {
			t.Errorf("the update sent accept-empty-service=%q", args["accept-empty-service"])
		}
	})
}

// RouterOS prints these values in another form.
func TestPPPoEServerServiceSameValues(t *testing.T) {
	forEachPPPoEServerService(t, func(t *testing.T, core *unsetCore) {
		config := pppoeServerService(unsetConfig{
			"keepalive_timeout": cty.StringVal("0"), "max_sessions": cty.StringVal("0"), "pppoe_over_vlan_range": cty.StringVal("100-115, 7-7"),
		})
		core.apply(config)
		core.router.hand(MikrotikItem{"keepalive-timeout": "disabled", "max-sessions": "unlimited", "pppoe-over-vlan-range": "100-115,7"})
		core.wantNoChange(config)

		core.router.hand(MikrotikItem{"pppoe-over-vlan-range": "100-115,8"})
		core.apply(config)
	})
}

// The arguments of the server stay in the resource of the client interfaces, where RouterOS refuses them.
func TestInterfacePppoeServerDeprecations(t *testing.T) {
	r := ResourceInterfacePppoeServer()
	for _, name := range []string{
		"authentication", "default_profile", "keepalive_timeout", "max_mru", "max_mtu", "max_sessions", "mrru",
		"one_session_per_host", "pppoe_over_vlan_range", "service_name",
	} {
		if !strings.Contains(r.Schema[name].Deprecated, pppoeServerServiceType) {
			t.Errorf("%s: the deprecation %q does not name the new resource", name, r.Schema[name].Deprecated)
		}
		if ResourceInterfacePPPoEServerService().Schema[name] == nil {
			t.Errorf("%s has no %s", pppoeServerServiceType, name)
		}
	}
	if r.Schema["interface"].Deprecated == "" {
		t.Error("interface is not deprecated")
	}
}

// While a client is connected, RouterOS reports its interface. It cannot be set, so there must be no plan to remove it.
func TestInterfacePppoeServerReportsInterface(t *testing.T) {
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			core := newUnsetCore(t, transport, "routeros_interface_pppoe_server", &unsetRouter{})
			config := unsetConfig{"name": cty.StringVal("pppoe-in1"), "user": cty.StringVal("user"), "service": cty.StringVal("")}
			core.apply(config)
			core.wantNoChange(config)
			core.router.hand(MikrotikItem{"interface": "ether2"})
			core.wantNoChange(config)
			if got := core.state.GetAttr("interface"); !got.RawEquals(cty.StringVal("ether2")) {
				t.Errorf("interface = %#v, want ether2", got)
			}

			core.router.hand(MikrotikItem{"!interface": ""}) // the client is gone
			config["comment"] = cty.StringVal("comment")
			core.apply(config)
			if args, _ := core.router.lastSet(t); args["interface"] != "" {
				t.Errorf("the update sent interface=%q", args["interface"])
			}
		})
	}
}

// The row is that of RouterOS 7.25.3 and 7.26rc4 while a client is connected. Only vid is from the manual: no logged row has it.
func TestInterfacePppoeServerReadsASessionWithoutWarnings(t *testing.T) {
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			core := newUnsetCore(t, transport, "routeros_interface_pppoe_server", &unsetRouter{})
			core.apply(unsetConfig{"name": cty.StringVal("pppoe-in1"), "user": cty.StringVal("user"), "service": cty.StringVal("isp")})
			core.router.hand(MikrotikItem{
				"encoding": "", "interface": "ether2", "mru": "1492", "mtu": "1492", "remote-address": "00:00:5E:00:53:01",
				"running": "true", "uptime": "12s", "vid": "100",
			})
			resp, err := core.server.ReadResource(context.Background(), &tfprotov6.ReadResourceRequest{
				TypeName: core.typeName, CurrentState: core.pack(core.state), Private: core.private,
			})
			if err != nil {
				t.Fatal(err)
			}
			for _, d := range resp.Diagnostics {
				t.Errorf("%s: %s", d.Severity, d.Summary)
			}
			if got := core.unpack(resp.NewState).GetAttr("interface"); !got.RawEquals(cty.StringVal("ether2")) {
				t.Errorf("interface = %#v, want ether2", got)
			}
		})
	}
}

func testAccPPPoEServerServiceConfig(attributes string) string {
	return providerConfig + fmt.Sprintf(`
resource "routeros_interface_vlan" "test" {
  name      = "tf-acc-pppoe"
  interface = "ether1"
  vlan_id   = 3192
}
resource "routeros_interface_pppoe_server_service" "test" {
  interface = routeros_interface_vlan.test.name
%s
}
`, attributes)
}

// The framework also checks after each step that the plan is empty.
func TestAccInterfacePPPoEServerService_basic(t *testing.T) {
	filter := []string{"interface=tf-acc-pppoe"}
	updates := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(testPPPoEServerService, plancheck.ResourceActionUpdate),
	}}
	full := `
  service_name          = "isp"
  comment               = "comment"
  disabled              = false
  accept_empty_service  = false
  accept_untagged       = false
  authentication        = ["mschap2", "chap"]
  default_profile       = "default-encryption"
  keepalive_timeout     = "30"
  max_mru               = "1492"
  max_mtu               = "1480"
  max_sessions          = "5"
  mrru                  = "1600"
  one_session_per_host  = true
  pado_delay            = 5
  pppoe_over_vlan_range = "120,100-115"
`
	fullRow := MikrotikItem{
		"service-name": "isp", "comment": "comment", "disabled": "false", "accept-empty-service": "false", "accept-untagged": "false",
		"authentication": "chap,mschap2", "default-profile": "default-encryption", "keepalive-timeout": "30", "max-mru": "1492",
		"max-mtu": "1480", "max-sessions": "5", "mrru": "1600", "one-session-per-host": "true", "pado-delay": "5",
		"pppoe-over-vlan-range": "120,100-115",
	}
	removedRow := maps.Clone(pppoeServerServiceDefaults)
	removedRow["authentication"] = "chap,mschap2"
	removedRow["accept-empty-service"] = "" // RouterOS prints it only while it is no

	testAccResetCase(t, func(string) []resource.TestStep {
		return []resource.TestStep{
			{
				Config: testAccPPPoEServerServiceConfig(""),
				Check: resource.ComposeTestCheckFunc(
					testResourcePrimaryInstanceId(testPPPoEServerService),
					testAccMenuHas(pppoeServerServiceMenu, filter, pppoeServerServiceDefaults),
					resource.TestCheckResourceAttr(testPPPoEServerService, "disabled", "true"),
					resource.TestCheckResourceAttr(testPPPoEServerService, "accept_empty_service", "true"),
					resource.TestCheckResourceAttr(testPPPoEServerService, "authentication.#", "4"),
				),
			},
			{Config: testAccPPPoEServerServiceConfig("")}, // reads what the router prints for the absent arguments
			{ResourceName: testPPPoEServerService, ImportState: true, ImportStateVerify: true},
			{
				Config:           testAccPPPoEServerServiceConfig(full),
				ConfigPlanChecks: updates,
				Check:            testAccMenuHas(pppoeServerServiceMenu, filter, fullRow),
			},
			// A server that was just enabled can be invalid for a moment.
			{ResourceName: testPPPoEServerService, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"invalid"}},
			{
				ResourceName: testPPPoEServerService, ImportState: true, ImportStateId: "interface=tf-acc-pppoe",
				ImportStateVerify: true, ImportStateVerifyIgnore: []string{"invalid"},
			},
			{
				// Somebody sets accept-empty-service=yes, which RouterOS does not print.
				PreConfig: func() {
					client := testAccProvider.Meta().(Client)
					rows, err := ReadItemsFiltered(filter, pppoeServerServiceMenu, client)
					if err != nil || len(*rows) != 1 {
						t.Fatalf("rows %v, error %v", rows, err)
					}
					id := &ItemId{Id, (*rows)[0][".id"]}
					if _, err = UpdateItem(id, pppoeServerServiceMenu, MikrotikItem{"accept-empty-service": "yes"}, client); err != nil {
						t.Fatal(err)
					}
				},
				Config:           testAccPPPoEServerServiceConfig(full),
				ConfigPlanChecks: updates,
				Check:            testAccMenuHas(pppoeServerServiceMenu, filter, fullRow),
			},
			{
				Config:           testAccPPPoEServerServiceConfig(""),
				ConfigPlanChecks: updates,
				Check:            testAccMenuHas(pppoeServerServiceMenu, filter, removedRow),
			},
			{
				Config: testAccPPPoEServerServiceConfig(`
  keepalive_timeout     = "0"
  max_sessions          = "0"
  pppoe_over_vlan_range = "100-115, 7-7"
`),
				ConfigPlanChecks: updates,
				Check: testAccMenuHas(pppoeServerServiceMenu, filter, MikrotikItem{
					"keepalive-timeout": "disabled", "max-sessions": "unlimited", "pppoe-over-vlan-range": "100-115,7",
				}),
			},
		}
	}, testCheckResourceDestroy(pppoeServerServiceMenu, pppoeServerServiceType))
}

// A new server with every argument, so that `add` gets all of them.
func TestAccInterfacePPPoEServerService_create(t *testing.T) {
	testAccResetCase(t, func(string) []resource.TestStep {
		return []resource.TestStep{{
			Config: testAccPPPoEServerServiceConfig(`
  service_name          = "isp"
  comment               = "comment"
  disabled              = false
  accept_empty_service  = false
  accept_untagged       = false
  authentication        = ["mschap2"]
  default_profile       = "default-encryption"
  keepalive_timeout     = "disabled"
  max_mru               = "512"
  max_mtu               = "16384"
  max_sessions          = "4294967295"
  mrru                  = "16384"
  one_session_per_host  = true
  pado_delay            = 10000
  pppoe_over_vlan_range = "1-4094"
`),
			Check: testAccMenuHas(pppoeServerServiceMenu, []string{"interface=tf-acc-pppoe"}, MikrotikItem{
				"service-name": "isp", "disabled": "false", "accept-empty-service": "false", "accept-untagged": "false",
				"authentication": "mschap2", "keepalive-timeout": "disabled", "max-mru": "512", "max-mtu": "16384",
				"max-sessions": "4294967295", "mrru": "16384", "pado-delay": "10000", "pppoe-over-vlan-range": "1-4094",
			}),
		}}
	}, testCheckResourceDestroy(pppoeServerServiceMenu, pppoeServerServiceType))
}

func TestAccInterfacePppoeServerRefusesServerArguments(t *testing.T) {
	testAccResetCase(t, func(string) []resource.TestStep {
		var steps []resource.TestStep
		for argument, value := range map[string]string{
			"authentication": `["pap"]`, "default_profile": `"default"`, "interface": `"ether1"`, "keepalive_timeout": `"10"`,
			"max_mru": "1492", "max_mtu": "1492", "max_sessions": "1", "mrru": `"1600"`, "one_session_per_host": "true",
			"pppoe_over_vlan_range": "100", "service_name": `"isp"`,
		} {
			steps = append(steps, resource.TestStep{
				Config: providerConfig + fmt.Sprintf(`
resource "routeros_interface_pppoe_server" "test" {
  name    = "tf-acc-pppoe-in"
  user    = ""
  service = ""
  %s = %s
}
`, argument, value),
				ExpectError: regexp.MustCompile(`unknown\s+parameter\s+` + SnakeToKebab(argument)),
			})
		}
		return steps
	}, nil)
}

// A client of the router itself connects to the server. While it is connected, RouterOS reports `interface` for the static
// interface of the user, and an update of that interface must not send it back.
func TestAccInterfacePPPoEServerService_session(t *testing.T) {
	const static = "routeros_interface_pppoe_server.test"
	config := func(comment string) string {
		return providerConfig + fmt.Sprintf(`
resource "routeros_interface_macvlan" "server" {
  name      = "tf-acc-pppoe-a"
  interface = "ether1"
  mode      = "bridge"
}
resource "routeros_interface_macvlan" "client" {
  name      = "tf-acc-pppoe-b"
  interface = "ether1"
  mode      = "bridge"
}
resource "routeros_ppp_secret" "test" {
  name                = "tf-acc-pppoe"
  password            = "tf-acc-pppoe"
  password_wo_version = 1
}
resource "routeros_interface_pppoe_server_service" "test" {
  interface      = routeros_interface_macvlan.server.name
  service_name   = "tf-acc"
  authentication = ["mschap2"]
  disabled       = false
}
resource "routeros_interface_pppoe_server" "test" {
  name    = "tf-acc-pppoe-in"
  user    = routeros_ppp_secret.test.name
  service = routeros_interface_pppoe_server_service.test.service_name
  comment = %q
}
resource "routeros_interface_pppoe_client" "test" {
  name                = "tf-acc-pppoe-out"
  interface           = routeros_interface_macvlan.client.name
  user                = routeros_interface_pppoe_server.test.user
  password            = "tf-acc-pppoe"
  password_wo_version = 1
  disabled            = false
}
`, comment)
	}
	filter := []string{"name=tf-acc-pppoe-in"}
	// It returns the first row it read, and waits until the client is connected.
	connected := func() (first MikrotikItem) {
		var rows *[]MikrotikItem
		var err error
		for range 30 {
			rows, err = ReadItemsFiltered(filter, "/interface/pppoe-server", testAccProvider.Meta().(Client))
			if err == nil && len(*rows) == 1 {
				if first == nil {
					first = (*rows)[0]
				}
				if (*rows)[0]["interface"] == "tf-acc-pppoe-a" {
					return first
				}
			}
			time.Sleep(time.Second)
		}
		t.Fatalf("the client did not connect: %v, error %v", rows, err)
		return nil
	}

	testAccResetCase(t, func(string) []resource.TestStep {
		return []resource.TestStep{
			{Config: config("before")},
			{PreConfig: func() { connected() }, Config: config("before"), PlanOnly: true},
			{
				PreConfig: func() { connected() },
				Config:    config("after"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(static, plancheck.ResourceActionUpdate),
					plancheck.ExpectKnownValue(static, tfjsonpath.New("interface"), knownvalue.StringExact("tf-acc-pppoe-a")),
				}},
				Check: resource.ComposeTestCheckFunc(
					testAccMenuHas("/interface/pppoe-server", filter, MikrotikItem{"comment": "after"}),
					func(*terraform.State) error {
						t.Logf("the row right after the update: %v", connected())
						return nil
					},
				),
			},
		}
	}, testCheckResourceDestroy(pppoeServerServiceMenu, pppoeServerServiceType))
}
