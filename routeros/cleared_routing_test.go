package routeros

import (
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// clearedRouting has the required arguments of each resource.
var clearedRouting = map[string]unsetConfig{
	"routeros_ip_route":                              {"dst_address": cty.StringVal("198.51.100.0/24"), "gateway": cty.StringVal("bridge")},
	"routeros_ipv6_route":                            {"dst_address": cty.StringVal("2001:db8::/48"), "gateway": cty.StringVal("bridge")},
	"routeros_routing_bfd_configuration":             {},
	"routeros_routing_bgp_connection":                {"name": cty.StringVal("a"), "as": cty.StringVal("65001")},
	"routeros_routing_bgp_evpn":                      {"name": cty.StringVal("a"), "instance": cty.StringVal("a")},
	"routeros_routing_bgp_instance":                  {"name": cty.StringVal("a")},
	"routeros_routing_bgp_template":                  {"name": cty.StringVal("a"), "as": cty.StringVal("65001")},
	"routeros_routing_id":                            {"name": cty.StringVal("a")},
	"routeros_routing_ospf_area":                     {"name": cty.StringVal("a"), "instance": cty.StringVal("a")},
	"routeros_routing_ospf_area_range":               {"area": cty.StringVal("a")},
	"routeros_routing_ospf_instance":                 {"name": cty.StringVal("a")},
	"routeros_routing_ospf_interface_template":       {"area": cty.StringVal("a")},
	"routeros_routing_pimsm_igmp_interface_template": {"instance": cty.StringVal("a")},
	"routeros_routing_pimsm_interface_template":      {"instance": cty.StringVal("a")},
	"routeros_routing_rule":                          {},
}

// clearedRoutingValues are the values that the type of the attribute does not give.
var clearedRoutingValues = map[string]string{
	"address_families": "ipv6", "add_path": "ip", "affinity": "alone", "auth": "md5", "cisco_vpls_nlri_len_fmt": "bits", "default_originate": "always",
	"domain_id": "1:1", "dst_address": "198.51.100.0/24", "hold_time": "1m", "keepalive_time": "20s", "min_rx": "1s", "min_tx": "1s", "nexthop_choice": "force-self",
	"originate_default": "always", "redistribute": "connected", "routing_mark": "main", "src_address": "198.51.100.0/24", "select_dynamic_id": "any",
	"networks": "198.51.100.0/24", "addresses": "198.51.100.0/24", "filter_unknown": "true", "source_addresses": "192.0.2.1",
}

func clearedRoutingValue(name string, attrType cty.Type) cty.Value {
	text, ok := clearedRoutingValues[name]
	if !ok {
		text = "a"
	}
	switch {
	case attrType == cty.Bool:
		return cty.True
	case attrType == cty.Number:
		return cty.NumberIntVal(5)
	case attrType.IsSetType():
		return cty.SetVal([]cty.Value{clearedRoutingValue(name, attrType.ElementType())})
	case attrType.IsListType():
		return cty.ListVal([]cty.Value{clearedRoutingValue(name, attrType.ElementType())})
	default:
		return cty.StringVal(text)
	}
}

func TestClearedRoutingSettingsAreRestored(t *testing.T) {
	for typeName, r := range Provider().ResourcesMap {
		menu := resourceMenu(r)
		if strings.HasPrefix(menu, "/interface/wifi") {
			continue
		}
		for _, name := range clearedWhenMissing[menu] {
			if clearedRouting[typeName] == nil {
				t.Errorf("no configuration for %s", typeName)
				break
			}
			block, element, inBlock := strings.Cut(name, ".")
			attribute := r.Schema[block]
			if attribute == nil {
				t.Errorf("%s has no %s", typeName, name)
				continue
			}
			nested, isBlock := attribute.Elem.(*schema.Resource)
			if isBlock && !inBlock {
				continue // each of its settings has a case
			}
			if inBlock && nested.Schema[element] == nil {
				if typeName != "routeros_routing_bgp_template" || !strings.Contains(element, "communities") {
					t.Errorf("%s has no %s", typeName, name)
				}
				continue // a template has two of them under misspelled names, which RouterOS refuses
			}
			t.Run(typeName+"/"+name, func(t *testing.T) {
				testClearedIsRestored(t, typeName, block, func(core *unsetCore) (base, more unsetConfig) {
					base = maps.Clone(clearedRouting[typeName])
					for _, other := range core.announced().BlockTypes {
						base[other.TypeName] = cty.ListValEmpty(core.block.AttributeType(other.TypeName).ElementType())
					}
					attrType := core.block.AttributeType(block)
					if !inBlock {
						return base, unsetConfig{name: clearedRoutingValue(name, attrType)}
					}
					elements := map[string]cty.Value{}
					for key, elementType := range attrType.ElementType().AttributeTypes() {
						elements[key] = cty.NullVal(elementType)
					}
					elements[element] = clearedRoutingValue(element, elements[element].Type())
					return base, unsetConfig{block: cty.ListVal([]cty.Value{cty.ObjectVal(elements)})}
				})
			})
		}
	}
}

const clearedRoutingLive = `
locals {
  disabled = %v
}
resource "routeros_routing_table" "test" {
  name = "tf-acc-cleared"
}
resource "routeros_ip_route" "test" {
  comment       = "tf-acc-cleared"
  disabled      = local.disabled
  dst_address   = "198.51.100.0/24"
  gateway       = "bridge"
  check_gateway = "ping"
  distance      = 5
  pref_src      = "192.0.2.3"
  scope         = 20
  target_scope  = 15
}
resource "routeros_ip_route" "blackhole" {
  comment     = "tf-acc-cleared-hole"
  disabled    = local.disabled
  dst_address = "198.51.101.0/24"
  gateway     = ""
  blackhole   = true
}
resource "routeros_ipv6_route" "test" {
  comment      = "tf-acc-cleared"
  disabled     = local.disabled
  dst_address  = "2001:db8:77::/48"
  gateway      = "bridge"
  distance     = 5
  target_scope = 15
}
resource "routeros_routing_rule" "test" {
  comment     = "tf-acc-cleared"
  disabled    = local.disabled
  action      = "lookup"
  table       = "main"
  dst_address = "198.51.100.0/24"
  src_address = "198.51.101.0/24"
  interface   = "bridge"
  min_prefix  = 8
}
resource "routeros_routing_id" "test" {
  comment           = "tf-acc-cleared"
  name              = "tf-acc-cleared"
  disabled          = local.disabled
  router_id         = "192.0.2.9"
  select_dynamic_id = "any"
}
resource "routeros_routing_bfd_configuration" "test" {
  comment    = "tf-acc-cleared"
  disabled   = local.disabled
  interfaces = ["bridge"]
  addresses  = ["198.51.100.0/24"]
  min_rx     = "200ms"
  min_tx     = "1s"
  multiplier = 3
}
resource "routeros_routing_bgp_instance" "test" {
  comment            = "tf-acc-cleared"
  name               = "tf-acc-cleared"
  disabled           = local.disabled
  as                 = "65001"
  cluster_id         = "192.0.2.9"
  router_id          = "192.0.2.9"
  ignore_as_path_len = true
}
resource "routeros_routing_bgp_template" "test" {
  comment          = "tf-acc-cleared"
  name             = "tf-acc-cleared"
  disabled         = local.disabled
  as               = "65001"
  address_families = "ip,ipv6"
  hold_time        = "1m"
  multihop         = true
  routing_table    = routeros_routing_table.test.name
  input {
    allow_as                  = 3
    filter_communities        = "1:1"
    limit_process_routes_ipv4 = 1000
  }
  output {
    affinity             = "alone"
    as_override          = true
    default_originate    = "never"
    keep_sent_attributes = true
    redistribute         = "connected,static"
  }
}
resource "routeros_routing_bgp_connection" "test" {
  comment        = "tf-acc-cleared"
  name           = "tf-acc-cleared"
  disabled       = local.disabled
  as             = "65001"
  instance       = routeros_routing_bgp_instance.test.name
  keepalive_time = "20s"
  nexthop_choice = "force-self"
  templates      = [routeros_routing_bgp_template.test.name]
  use_bfd        = false
  local {
    address = "192.0.2.1"
    role    = "ebgp"
  }
  remote {
    address = "192.0.2.2/32"
    as      = "65002"
  }
  input {
    affinity = "alone"
  }
  output {
    default_prepend = 3
    no_early_cut    = false
  }
}
resource "routeros_routing_bgp_evpn" "test" {
  comment  = "tf-acc-cleared"
  name     = "tf-acc-cleared"
  disabled = local.disabled
  instance = routeros_routing_bgp_instance.test.name
  rd       = "1:1"
  vni      = 1010
  export {
    route_targets = ["1:1"]
  }
  import {
    route_targets = ["1:1"]
  }
}
resource "routeros_routing_ospf_instance" "test" {
  comment           = "tf-acc-cleared"
  name              = "tf-acc-cleared"
  disabled          = local.disabled
  router_id         = "192.0.2.9"
  domain_id         = "1:1"
  domain_tag        = 5
  originate_default = "never"
  redistribute      = ["connected", "static"]
}
resource "routeros_routing_ospf_area" "test" {
  comment        = "tf-acc-cleared"
  name           = "tf-acc-cleared"
  disabled       = local.disabled
  instance       = routeros_routing_ospf_instance.test.name
  area_id        = "0.0.0.1"
  type           = "nssa"
  default_cost   = 10
  no_summaries   = true
  nssa_translate = "candidate"
}
resource "routeros_routing_ospf_area_range" "test" {
  comment  = "tf-acc-cleared"
  disabled = local.disabled
  area     = routeros_routing_ospf_area.test.name
  prefix   = "198.51.100.0/24"
  cost     = 10
}
resource "routeros_routing_ospf_interface_template" "test" {
  comment    = "tf-acc-cleared"
  disabled   = local.disabled
  area       = routeros_routing_ospf_area.test.name
  auth       = "md5"
  auth_id    = 5
  auth_key   = "example-only"
  interfaces = ["bridge"]
  networks   = ["198.51.100.0/24"]
  passive    = true
}
resource "routeros_routing_pimsm_instance" "test" {
  name     = "tf-acc-cleared"
  afi      = "ip"
  disabled = local.disabled
}
resource "routeros_routing_pimsm_interface_template" "test" {
  instance         = routeros_routing_pimsm_instance.test.name
  disabled         = local.disabled
  interfaces       = ["bridge"]
  source_addresses = ["192.0.2.1"]
}
resource "routeros_routing_pimsm_igmp_interface_template" "test" {
  instance   = routeros_routing_pimsm_instance.test.name
  disabled   = local.disabled
  interfaces = ["bridge"]
}
`

func TestAccClearedRoutingSettings(t *testing.T) {
	filters := map[string]string{"routeros_ip_route.blackhole": "comment=tf-acc-cleared-hole"}
	for typeName := range clearedRouting {
		filters[typeName+".test"] = "comment=tf-acc-cleared"
		if strings.Contains(typeName, "pimsm") {
			filters[typeName+".test"] = "instance=tf-acc-cleared"
		}
	}
	for _, disabled := range []bool{true, false} {
		t.Run(fmt.Sprintf("disabled=%v", disabled), func(t *testing.T) {
			testAccCleared(t, fmt.Sprintf(clearedRoutingLive, disabled), filters)
		})
	}
}
