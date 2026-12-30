package routeros

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const (
	testAccMLD        = "tf-acc-mld"
	testAccMLDRadio1  = "tf-acc-mld-radio1"
	testAccMLDRadio2  = "tf-acc-mld-radio2"
	testAccMLDVirtual = "tf-acc-mld-virtual"
	testAccMLDBridge  = "tf-acc-mld-bridge"
)

// testAccMLDStage is one state of the configuration. The radios are always in it.
type testAccMLDStage struct {
	adoptRadios, adoptMLD bool // with import blocks
	mld                   bool
	enabled               bool
	members               bool // radio1 and the virtual interface belong to the MLD
	radio2                bool // so does radio2
	port                  bool // the MLD is a bridge port
	group, ssid           string
	pvid                  int
}

func (s testAccMLDStage) config() string {
	member := func(on bool) string {
		if on {
			return "mld_interface = routeros_wifi.mld.name"
		}
		return ""
	}
	config := providerConfig
	if s.adoptRadios {
		config += fmt.Sprintf(`
import {
  to = routeros_wifi.radio1
  id = "name=%s"
}
import {
  to = routeros_wifi.radio2
  id = "name=%s"
}
`, testAccMLDRadio1, testAccMLDRadio2)
	}
	if s.adoptMLD {
		config += fmt.Sprintf(`
import {
  to = routeros_wifi.mld
  id = "name=%s"
}
`, testAccMLD)
	}
	config += fmt.Sprintf(`
resource "routeros_wifi" "radio1" {
  name          = %q
  disabled      = %t
  configuration = { mode = "ap", ssid = %q }
  %s
}
resource "routeros_wifi" "radio2" {
  name          = %q
  disabled      = %t
  configuration = { mode = "ap", ssid = %q }
  %s
}
resource "routeros_wifi" "virtual" {
  name             = %q
  master_interface = routeros_wifi.radio1.name
  mac_address      = "02:00:00:00:98:04"
  disabled         = %t
  configuration    = { mode = "ap", ssid = %q }
  %s
}
resource "routeros_interface_bridge" "bridge" {
  name = %q
}
`, testAccMLDRadio1, !s.enabled, s.ssid, member(s.members),
		testAccMLDRadio2, !s.enabled, s.ssid, member(s.radio2),
		testAccMLDVirtual, !s.enabled, s.ssid, member(s.members), testAccMLDBridge)
	if s.mld {
		config += fmt.Sprintf(`
resource "routeros_wifi" "mld" {
  name          = %q
  mld_name      = %q
  mac_address   = "02:00:00:00:98:01"
  disabled      = %t
  configuration = { mode = "ap", ssid = %q }
}
`, testAccMLD, s.group, !s.enabled, s.ssid)
	}
	if s.port {
		config += fmt.Sprintf(`
resource "routeros_interface_bridge_port" "mld" {
  bridge    = routeros_interface_bridge.bridge.name
  interface = routeros_wifi.mld.name
  pvid      = %d
}
`, s.pvid)
	}
	return config
}

// testAccMLDAdd adds an interface as somebody else than Terraform does.
func testAccMLDAdd(t *testing.T, client Client, item MikrotikItem) {
	t.Helper()
	if _, err := CreateItem(context.Background(), item, "/interface/wifi", client); err != nil {
		t.Fatalf("failed to add %v: %v", item, err)
	}
}

// testAccMLDAddRadios adds interfaces with an invented radio-mac. RouterOS accepts them without a radio, so they stand in
// for the interfaces of the radios, which Terraform cannot create.
func testAccMLDAddRadios(t *testing.T, client Client) {
	t.Helper()
	testAccMLDAdd(t, client, MikrotikItem{"name": testAccMLDRadio1, "radio-mac": "02:00:00:00:98:02", "disabled": "true"})
	testAccMLDAdd(t, client, MikrotikItem{"name": testAccMLDRadio2, "radio-mac": "02:00:00:00:98:03", "disabled": "true"})
}

// testAccMLDRemove removes the named objects from a menu. Those that do not exist are no error.
func testAccMLDRemove(t *testing.T, client Client, menu, property string, names ...string) {
	t.Helper()
	for _, name := range names {
		rows, err := ReadItemsFiltered([]string{property + "=" + name}, menu, client)
		if err != nil {
			t.Errorf("failed to look up %s %q: %v", menu, name, err)
			continue
		}
		for _, row := range *rows {
			if err := DeleteItem(&ItemId{Type: Id, Value: row.GetID(Id)}, menu, client); err != nil {
				t.Errorf("failed to remove %s %q: %v", menu, name, err)
			}
		}
	}
}

func testAccMLDRemoveAll(t *testing.T, client Client) {
	t.Helper()
	testAccMLDRemove(t, client, "/interface/bridge/port", "bridge", testAccMLDBridge)
	testAccMLDRemove(t, client, "/interface/bridge", "name", testAccMLDBridge)
	testAccMLDRemove(t, client, "/interface/wifi", "name", testAccMLDVirtual, testAccMLDRadio1, testAccMLDRadio2, testAccMLD)
}

func testAccMLDGone(*terraform.State) error {
	client, err := testAccActionClient()
	if err != nil {
		return err
	}
	rows, err := ReadItemsFiltered([]string{"name=" + testAccMLD}, "/interface/wifi", client)
	if err == nil && len(*rows) != 0 {
		err = fmt.Errorf("the MLD is still on the router: %v", *rows)
	}
	return err
}

// testAccMLDPort checks the bridge port on the router. An empty pvid means that there must be no port.
func testAccMLDPort(pvid string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		client, err := testAccActionClient()
		if err != nil {
			return err
		}
		rows, err := ReadItemsFiltered([]string{"bridge=" + testAccMLDBridge}, "/interface/bridge/port", client)
		switch {
		case err != nil:
			return err
		case pvid == "" && len(*rows) == 0:
			return nil
		case len(*rows) != 1 || (*rows)[0]["interface"] != testAccMLD || (*rows)[0]["pvid"] != pvid:
			return fmt.Errorf("ports of %s = %v, want %s with pvid %q", testAccMLDBridge, *rows, testAccMLD, pvid)
		}
		return nil
	}
}

func testAccMLDActions(actions map[string]plancheck.ResourceActionType) resource.ConfigPlanChecks {
	var checks []plancheck.PlanCheck
	for address, action := range actions {
		checks = append(checks, plancheck.ExpectResourceAction(address, action))
	}
	return resource.ConfigPlanChecks{PreApply: checks}
}

// The life of a manual MLD as far as RouterOS goes without a radio: no interface ever runs, and no client connects. After
// every step with a configuration, the test framework requires an empty plan.
func TestAccWifi7MLDLifecycle(t *testing.T) {
	testAccPreCheck(t)
	const wifi = "/interface/wifi"
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			testSetTransportEnv(t, transport)
			client := configureTestAccClient(t)
			testAccMLDRemoveAll(t, client)
			t.Cleanup(func() { testAccMLDRemoveAll(t, configureTestAccClient(t)) })
			testAccMLDAddRadios(t, client)

			member := MikrotikItem{"mld-interface": testAccMLD}
			created := testAccMLDStage{mld: true, group: "tf-acc-mld-a", ssid: "tf-acc-mld-a", pvid: 1}
			adoptedRadios := created
			adoptedRadios.adoptRadios = true
			affiliated := created
			affiliated.members, affiliated.radio2 = true, true
			enabled := affiliated
			enabled.enabled = true
			bridged := enabled
			bridged.port = true
			changed := bridged
			changed.group, changed.ssid, changed.pvid = "tf-acc-mld-b", "tf-acc-mld-b", 98
			reduced := changed
			reduced.radio2 = false
			readopted := changed
			readopted.adoptRadios, readopted.adoptMLD = true, true
			removed := testAccMLDStage{enabled: true, ssid: changed.ssid}

			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testSetTransportEnv(t, transport) },
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy: resource.ComposeTestCheckFunc(
					testCheckResourceDestroy(wifi, "routeros_wifi"),
					testCheckResourceDestroy("/interface/bridge", "routeros_interface_bridge"),
				),
				Steps: []resource.TestStep{
					{ // Create the MLD, adopt the radios.
						Config: adoptedRadios.config(),
						ConfigPlanChecks: testAccMLDActions(map[string]plancheck.ResourceActionType{
							"routeros_wifi.mld":    plancheck.ResourceActionCreate,
							"routeros_wifi.radio1": plancheck.ResourceActionUpdate,
							"routeros_wifi.radio2": plancheck.ResourceActionUpdate,
						}),
						Check: testAccWifiHas(wifi, testAccMLD, MikrotikItem{"mld-name": "tf-acc-mld-a", "disabled": "true"}),
					},
					{
						Config: affiliated.config(),
						Check: resource.ComposeTestCheckFunc(
							testAccWifiHas(wifi, testAccMLDRadio1, member),
							testAccWifiHas(wifi, testAccMLDRadio2, member),
							testAccWifiHas(wifi, testAccMLDVirtual, member),
						),
					},
					{
						Config: enabled.config(),
						Check: resource.ComposeTestCheckFunc(
							testAccWifiHas(wifi, testAccMLD, MikrotikItem{"disabled": "false"}),
							testAccWifiHas(wifi, testAccMLDRadio1, MikrotikItem{"disabled": "false", "mld-interface": testAccMLD}),
						),
					},
					{Config: bridged.config(), Check: testAccMLDPort("1")},
					{ // Change all of it in place.
						Config: changed.config(),
						ConfigPlanChecks: testAccMLDActions(map[string]plancheck.ResourceActionType{
							"routeros_wifi.mld":                  plancheck.ResourceActionUpdate,
							"routeros_wifi.radio1":               plancheck.ResourceActionUpdate,
							"routeros_interface_bridge_port.mld": plancheck.ResourceActionUpdate,
						}),
						Check: resource.ComposeTestCheckFunc(
							testAccWifiHas(wifi, testAccMLD, MikrotikItem{"mld-name": "tf-acc-mld-b", "configuration.ssid": "tf-acc-mld-b"}),
							testAccWifiHas(wifi, testAccMLDRadio1, member),
							testAccMLDPort("98"),
						),
					},
					{ // One radio leaves the MLD.
						Config: reduced.config(),
						Check: resource.ComposeTestCheckFunc(
							testAccWifiHas(wifi, testAccMLDRadio1, member),
							testAccWifiHas(wifi, testAccMLDRadio2, MikrotikItem{"mld-interface": ""}),
						),
					},
					{ // Somebody removes the MLD. RouterOS keeps its members and the bridge port with an id that is gone.
						PreConfig: func() { testAccMLDRemove(t, configureTestAccClient(t), wifi, "name", testAccMLD) },
						Config:    changed.config(),
						ConfigPlanChecks: testAccMLDActions(map[string]plancheck.ResourceActionType{
							"routeros_wifi.mld":                  plancheck.ResourceActionCreate,
							"routeros_wifi.radio1":               plancheck.ResourceActionUpdate,
							"routeros_wifi.virtual":              plancheck.ResourceActionUpdate,
							"routeros_interface_bridge_port.mld": plancheck.ResourceActionUpdate,
						}),
						Check: resource.ComposeTestCheckFunc(
							testAccWifiHas(wifi, testAccMLDRadio1, member),
							testAccWifiHas(wifi, testAccMLDRadio2, member),
							testAccWifiHas(wifi, testAccMLDVirtual, member),
							testAccMLDPort("98"),
						),
					},
					{ // As after a reset: everything is gone, the radios are new, and somebody made the MLD again by hand.
						PreConfig: func() {
							client := configureTestAccClient(t)
							testAccMLDRemoveAll(t, client)
							testAccMLDAddRadios(t, client)
							testAccMLDAdd(t, client, MikrotikItem{"name": testAccMLD, "mld-name": "by-hand", "mac-address": "02:00:00:00:98:01", "disabled": "true"})
						},
						// The state must lose the old objects first: an import block does nothing for an address in the state.
						RefreshState:       true,
						ExpectNonEmptyPlan: true,
					},
					{
						Config: readopted.config(),
						ConfigPlanChecks: testAccMLDActions(map[string]plancheck.ResourceActionType{
							"routeros_wifi.mld":                  plancheck.ResourceActionUpdate,
							"routeros_wifi.radio1":               plancheck.ResourceActionUpdate,
							"routeros_wifi.radio2":               plancheck.ResourceActionUpdate,
							"routeros_wifi.virtual":              plancheck.ResourceActionCreate,
							"routeros_interface_bridge_port.mld": plancheck.ResourceActionCreate,
						}),
						Check: resource.ComposeTestCheckFunc(
							testAccWifiHas(wifi, testAccMLD, MikrotikItem{"mld-name": "tf-acc-mld-b", "disabled": "false"}),
							testAccWifiHas(wifi, testAccMLDRadio1, member),
							testAccWifiHas(wifi, testAccMLDRadio2, member),
							testAccMLDPort("98"),
						),
					},
					{ // The MLD goes, the radios stay.
						Config: removed.config(),
						ConfigPlanChecks: testAccMLDActions(map[string]plancheck.ResourceActionType{
							"routeros_wifi.mld":    plancheck.ResourceActionDestroy,
							"routeros_wifi.radio1": plancheck.ResourceActionUpdate,
						}),
						Check: resource.ComposeTestCheckFunc(
							testAccWifiHas(wifi, testAccMLDRadio1, MikrotikItem{"mld-interface": "", "disabled": "false"}),
							testAccWifiHas(wifi, testAccMLDRadio2, MikrotikItem{"mld-interface": "", "disabled": "false"}),
							testAccWifiHas(wifi, testAccMLDVirtual, MikrotikItem{"mld-interface": ""}),
							testAccMLDGone,
							testAccMLDPort(""),
						),
					},
				},
			})
		})
	}
}
