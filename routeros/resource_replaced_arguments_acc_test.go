package routeros

import (
	"fmt"
	"maps"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// RouterOS has to refuse every one of these arguments. If it takes one, the deprecation is wrong. /caps-man/channel is not
// here, because the CHR does not have the menu.
func TestAccReplacedArgumentsAreRefused(t *testing.T) {
	const ospf = `
resource "routeros_routing_ospf_instance" "test" {
  name = "tf-acc-replaced"
}
resource "routeros_routing_ospf_area" "test" {
  name     = "tf-acc-replaced"
  instance = routeros_routing_ospf_instance.test.name
}
`
	for _, tt := range []struct {
		typeName, base string
		arguments      []string
	}{
		{"ipv6_firewall_mangle", `chain = "tf-acc-replaced"
  action = "accept"`, []string{`ttl = "equal:64"`, `new_ttl = "set:64"`, "ttl = \"equal:64\"\n  hop_limit = \"equal:64\""}},
		{"ipv6_firewall_nat", `chain = "tf-acc-replaced"
  action = "accept"`, []string{`ttl = "equal:64"`, `randomise_ports = true`}},
		{"routing_bgp_template", `name = "tf-acc-replaced"
  as = "65000"`, []string{`as_override = true`, `remove_private_as = true`}},
		{"routing_ospf_interface_template", `area = routeros_routing_ospf_area.test.name`, []string{
			`authentication_key = "example"`, `vlink_neighbor_id = "192.0.2.1"`, `vlink_transit_area = "example"`}},
		{"tool_netwatch", `name = "tf-acc-replacement"
  host = "192.0.2.1"
  type = "http-get"`, []string{`http_code_min = 200`, `http_code_max = 299`}},
		{"ip_dhcp_client", `interface = "ether4"
  disabled = true`, []string{`use_reconfigure = true`}},
		{"ipv6_neighbor_discovery", `interface = "ether3"`, []string{`dns_servers = "2001:db8::1"`}},
		{"ip_firewall_filter", `chain = "tf-acc-replaced"
  action = "accept"`, []string{`routing_table = "main"`}},
		{"ip_hotspot_profile", `name = "tf-acc-replaced"`, []string{`https_redirect = true`}},
		{"ip_settings", ``, []string{`route_cache = true`}},
		{"wifi_interworking", `name = "tf-acc-replaced"`, []string{`asra = true`}},
	} {
		t.Run(tt.typeName, func(t *testing.T) {
			testAccResetCase(t, func(string) []resource.TestStep {
				var steps []resource.TestStep
				for _, argument := range tt.arguments {
					name, _, _ := strings.Cut(argument, " ")
					config := providerConfig
					if tt.typeName == "routing_ospf_interface_template" {
						config += ospf
					}
					steps = append(steps, resource.TestStep{
						Config:      config + fmt.Sprintf("resource \"routeros_%s\" \"test\" {\n  %s\n  %s\n}\n", tt.typeName, tt.base, argument),
						ExpectError: regexp.MustCompile(`unknown\s+parameter\s+` + SnakeToKebab(name)),
					})
				}
				return steps
			}, nil)
		})
	}
}

func TestAccReplacementArguments(t *testing.T) {
	const comment = `
  comment = "tf-acc-replacement"`
	filter := []string{"comment=tf-acc-replacement"}
	for _, tt := range []struct {
		typeName, menu string
		configs        []string
		want           []MikrotikItem
	}{
		{"ipv6_firewall_mangle", "/ipv6/firewall/mangle", []string{
			`chain = "tf-acc"
  action = "accept"
  hop_limit = "equal:64"`,
			`chain = "tf-acc"
  action = "change-hop-limit"
  hop_limit = "less-than:5"
  new_hop_limit = "set:64"`,
			`chain = "tf-acc"
  action = "change-hop-limit"
  hop_limit = ""
  new_hop_limit = "increment:1"`,
		}, []MikrotikItem{
			{"hop-limit": "equal:64"},
			{"hop-limit": "less-than:5", "new-hop-limit": "set:64"},
			{"hop-limit": "", "new-hop-limit": "increment:1"},
		}},
		{"ipv6_firewall_mangle", "/ipv6/firewall/mangle", []string{
			`chain = "tf-acc"
  action = "jump"
  jump_target = "tf-acc-one"`,
			`chain = "tf-acc"
  action = "jump"
  jump_target = "tf-acc-two"`,
		}, []MikrotikItem{{"jump-target": "tf-acc-one"}, {"jump-target": "tf-acc-two"}}},
		{"ipv6_firewall_nat", "/ipv6/firewall/nat", []string{
			`chain = "tf-acc"
  action = "accept"
  hop_limit = "equal:64"`,
			`chain = "tf-acc"
  action = "accept"
  hop_limit = ""`,
		}, []MikrotikItem{{"hop-limit": "equal:64"}, {"hop-limit": ""}}},
		{"routing_bgp_template", "/routing/bgp/template", []string{
			`name = "tf-acc"
  as = "65000"
  output {
    as_override = true
    remove_private_as = true
  }`,
			`name = "tf-acc"
  as = "65000"
  output {
    as_override = false
    remove_private_as = false
  }`,
		}, []MikrotikItem{
			{"output.as-override": "true", "output.remove-private-as": "true"},
			{"output.as-override": "false", "output.remove-private-as": "false"},
		}},
		{"tool_netwatch", "/tool/netwatch", []string{
			`name = "tf-acc-replacement"
  host = "192.0.2.1"
  type = "http-get"
  http_codes = "200-299,404"`,
			`name = "tf-acc-replacement"
  host = "192.0.2.1"
  type = "http-get"
  http_codes = "200"`,
			`name = "tf-acc-replacement"
  host = "192.0.2.1"
  type = "http-get"
  http_codes = ""`,
		}, []MikrotikItem{{"http-codes": "200-299,404"}, {"http-codes": "200"}, {"http-codes": ""}}},
	} {
		t.Run(tt.typeName, func(t *testing.T) {
			testAccResetCase(t, func(string) []resource.TestStep {
				var steps []resource.TestStep
				for i, config := range tt.configs {
					steps = append(steps, resource.TestStep{
						Config: providerConfig + fmt.Sprintf("resource \"routeros_%s\" \"test\" {\n  %s%s\n}\n", tt.typeName, config, comment),
						Check:  testAccMenuHas(tt.menu, filter, tt.want[i]),
					})
				}
				return steps
			}, testCheckResourceDestroy(tt.menu, "routeros_"+tt.typeName))
		})
	}
}

// Somebody has set the properties on the router. A configuration without them must not take them away.
func TestAccReplacementArgumentsKeepRouterValues(t *testing.T) {
	config := providerConfig + `
resource "routeros_ipv6_firewall_mangle" "test" {
  chain    = "tf-acc"
  action   = "jump"
  comment  = "tf-acc-replacement"
  disabled = true
}
resource "routeros_tool_netwatch" "test" {
  name    = "tf-acc-replacement"
  host    = "192.0.2.1"
  type    = "http-get"
  comment = "tf-acc-replacement"
}
resource "routeros_routing_bgp_template" "test" {
  name    = "tf-acc"
  as      = "65000"
  comment = "tf-acc-replacement"
  output {
    default_originate = "never"
  }
}
`
	byHand := map[string]MikrotikItem{
		"/ipv6/firewall/mangle": {"hop-limit": "equal:64", "jump-target": "tf-acc-one"},
		"/tool/netwatch":        {"http-codes": "200-299"},
		"/routing/bgp/template": {"output.as-override": "yes"},
	}
	testAccResetCase(t, func(string) []resource.TestStep {
		return []resource.TestStep{
			{
				Config: config,
				Check: func(*terraform.State) error {
					client, err := testAccActionClient()
					if err != nil {
						return err
					}
					for menu, values := range byHand {
						rows, err := ReadItemsFiltered([]string{"comment=tf-acc-replacement"}, menu, client)
						if err != nil {
							return err
						}
						if len(*rows) != 1 {
							return fmt.Errorf("%s has %d rows", menu, len(*rows))
						}
						if _, err := UpdateItem(&ItemId{Id, (*rows)[0].GetID(Id)}, menu, maps.Clone(values), client); err != nil {
							return err
						}
					}
					return nil
				},
			},
			{Config: config, PlanOnly: true},
			{
				Config: strings.ReplaceAll(config, "disabled = true", "disabled = false"),
				Check: resource.ComposeTestCheckFunc(
					testAccMenuHas("/ipv6/firewall/mangle", []string{"comment=tf-acc-replacement"}, byHand["/ipv6/firewall/mangle"]),
					resource.TestCheckResourceAttr("routeros_ipv6_firewall_mangle.test", "hop_limit", "equal:64"),
					resource.TestCheckResourceAttr("routeros_tool_netwatch.test", "http_codes", "200-299"),
					resource.TestCheckResourceAttr("routeros_routing_bgp_template.test", "output.0.as_override", "true"),
				),
			},
		}
	}, nil)
}
