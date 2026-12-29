package routeros

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/querycheck"
	"github.com/hashicorp/terraform-plugin-testing/querycheck/queryfilter"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// One object of every collection in the registry. A bridge and an interface list cannot have the same name. The name of the router stays what the other tests leave behind.
const testAccListedObjects = `
resource "routeros_interface_bridge" "test" {
  name = "tfacc-list-bridge"
}

resource "routeros_interface_bridge_port" "test" {
  bridge    = routeros_interface_bridge.test.name
  interface = "ether1"
  disabled  = true
}

resource "routeros_interface_vlan" "test" {
  name      = "tfacc-list-vlan"
  interface = routeros_interface_bridge.test.name
  vlan_id   = 3112
}

resource "routeros_interface_list" "test" {
  name    = "tfacc-list"
  comment = "tfacc comment"
}

resource "routeros_interface_list_member" "test" {
  list      = routeros_interface_list.test.name
  interface = routeros_interface_bridge.test.name
}

resource "routeros_ip_address" "test" {
  address   = "198.51.100.1/24"
  interface = routeros_interface_bridge.test.name
}

resource "routeros_ip_pool" "test" {
  name   = "tfacc-list"
  ranges = ["198.51.100.10-198.51.100.20", "198.51.100.30-198.51.100.40"]
}

resource "routeros_ip_firewall_addr_list" "test" {
  count   = 3
  list    = "tfacc-list"
  address = "192.0.2.${count.index + 1}"
}

resource "routeros_system_identity" "test" {
  name = "MikroTik"
}
`

const testAccListQuery = `
list "routeros_interface_bridge" "test" {
  provider         = routeros
  include_resource = true
  config {
    filter = { name = "tfacc-list-bridge" }
  }
}

list "routeros_interface_bridge_port" "test" {
  provider         = routeros
  include_resource = true
  config {
    filter = { bridge = "tfacc-list-bridge", disabled = "true" }
  }
}

list "routeros_interface_vlan" "test" {
  provider         = routeros
  include_resource = true
  config {
    filter = { vlan_id = "3112" }
  }
}

list "routeros_interface_list" "test" {
  provider         = routeros
  include_resource = true
  config {
    filter = { name = "tfacc-list" }
  }
}

list "routeros_interface_list" "all" {
  provider = routeros
}

list "routeros_interface_list" "builtin" {
  provider = routeros
  config {
    filter = { builtin = "true" }
  }
}

list "routeros_interface_list_member" "test" {
  provider         = routeros
  include_resource = true
  config {
    filter = { list = "tfacc-list" }
  }
}

list "routeros_ip_address" "test" {
  provider         = routeros
  include_resource = true
  config {
    filter = { interface = "tfacc-list-bridge" }
  }
}

list "routeros_ip_pool" "test" {
  provider         = routeros
  include_resource = true
  config {
    filter = { name = "tfacc-list" }
  }
}

list "routeros_ip_firewall_addr_list" "test" {
  provider = routeros
  config {
    filter = { list = "tfacc-list" }
  }
}

list "routeros_ip_firewall_addr_list" "limited" {
  provider = routeros
  limit    = 2
  config {
    filter = { list = "tfacc-list" }
  }
}

list "routeros_snmp" "test" {
  provider         = routeros
  include_resource = true
}

list "routeros_system_identity" "test" {
  provider         = routeros
  include_resource = true
}

list "routeros_system_ntp_client" "test" {
  provider         = routeros
  include_resource = true
}
`

// queryLeavesOutBuiltin checks that the interface lists RouterOS brings along are found with the filter only.
type queryLeavesOutBuiltin struct{}

func (queryLeavesOutBuiltin) CheckQuery(_ context.Context, req querycheck.CheckQueryRequest, resp *querycheck.CheckQueryResponse) {
	names := map[string][]string{}
	for _, found := range req.Query {
		address := strings.TrimPrefix(found.Address, "list.")
		names[address] = append(names[address], found.DisplayName)
	}

	all, builtin := names["routeros_interface_list.all"], names["routeros_interface_list.builtin"]
	if len(builtin) == 0 || !slices.Contains(all, "tfacc-list") || slices.ContainsFunc(all, func(name string) bool { return slices.Contains(builtin, name) }) {
		resp.Error = fmt.Errorf("want some builtin interface lists, and none of them in the list without a filter, got builtin %q, all %q", builtin, all)
	}
}

// testAccListSteps creates the objects, imports each of them by its identity, and finds them with a query.
func testAccListSteps() []resource.TestStep {
	// The ID is the identity of these. The query must return the attribute with the value.
	collections := []struct {
		typeName, displayName, attribute string
		value                            knownvalue.Check
	}{
		{"routeros_interface_bridge", "tfacc-list-bridge", "name", knownvalue.StringExact("tfacc-list-bridge")},
		{"routeros_interface_bridge_port", "tfacc-list-bridge ether1", "disabled", knownvalue.Bool(true)},
		{"routeros_interface_vlan", "tfacc-list-vlan", "vlan_id", knownvalue.Int64Exact(3112)},
		{"routeros_interface_list", "tfacc-list", "comment", knownvalue.StringExact("tfacc comment")},
		{"routeros_interface_list_member", "tfacc-list tfacc-list-bridge", "interface", knownvalue.StringExact("tfacc-list-bridge")},
		{"routeros_ip_address", "198.51.100.1/24 tfacc-list-bridge", "address", knownvalue.StringExact("198.51.100.1/24")},
		{"routeros_ip_pool", "tfacc-list", "ranges", knownvalue.ListSizeExact(2)},
	}
	singletons := map[string]string{
		"routeros_snmp": "/snmp", "routeros_system_identity": "/system/identity", "routeros_system_ntp_client": "/system/ntp/client",
	}

	create := resource.TestStep{
		Config: providerConfig + testAccListedObjects,
		ConfigStateChecks: []statecheck.StateCheck{
			statecheck.ExpectIdentityValue("routeros_system_identity.test", tfjsonpath.New("path"), knownvalue.StringExact("/system/identity")),
		},
	}
	importByIdentity := func(address string) resource.TestStep {
		return resource.TestStep{ResourceName: address, ImportState: true, ImportStateKind: resource.ImportBlockWithResourceIdentity}
	}
	imports := []resource.TestStep{importByIdentity("routeros_system_identity.test")}
	// Terraform keeps the provider block of the first step, so the query must not have one.
	query := resource.TestStep{
		Query:  true,
		Config: testAccListQuery,
		QueryResultChecks: []querycheck.QueryResultCheck{
			queryLeavesOutBuiltin{},
			querycheck.ExpectLength("routeros_ip_firewall_addr_list.test", 3),
			querycheck.ExpectLength("routeros_ip_firewall_addr_list.limited", 2),
			querycheck.ExpectResourceKnownValues("routeros_snmp.test", nil, []querycheck.KnownValueCheck{
				{Path: tfjsonpath.New("id"), KnownValue: knownvalue.StringExact("snmp")},
				{Path: tfjsonpath.New("trap_community"), KnownValue: knownvalue.Null()}, // sensitive
			}),
			querycheck.ExpectResourceKnownValues("routeros_system_identity.test", nil, []querycheck.KnownValueCheck{
				{Path: tfjsonpath.New("name"), KnownValue: knownvalue.StringExact("MikroTik")},
			}),
		},
	}

	for _, c := range collections {
		address := c.typeName + ".test"
		create.ConfigStateChecks = append(create.ConfigStateChecks,
			statecheck.ExpectIdentityValueMatchesState(address, tfjsonpath.New("id")))
		imports = append(imports, importByIdentity(address))
		query.QueryResultChecks = append(query.QueryResultChecks,
			querycheck.ExpectLength(address, 1),
			querycheck.ExpectIdentity(address, map[string]knownvalue.Check{"id": knownvalue.StringRegexp(regexp.MustCompile(`^\*[0-9A-F]+$`))}),
			querycheck.ExpectResourceKnownValues(address, queryfilter.ByDisplayName(knownvalue.StringExact(c.displayName)),
				[]querycheck.KnownValueCheck{{Path: tfjsonpath.New(c.attribute), KnownValue: c.value}}))
	}
	for typeName, menu := range singletons {
		query.QueryResultChecks = append(query.QueryResultChecks,
			querycheck.ExpectLength(typeName+".test", 1),
			querycheck.ExpectIdentity(typeName+".test", map[string]knownvalue.Check{"path": knownvalue.StringExact(menu)}))
	}

	return append(append([]resource.TestStep{create}, imports...), query)
}

func TestAccListResources(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_14_0)},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/interface/list", "routeros_interface_list"),
				Steps:                    testAccListSteps(),
			})
		})
	}
}
