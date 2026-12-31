package routeros

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/go-cty/cty/convert"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

var routingUpgrades = []upgradeCase{
	{
		// The router completes this address, and an update keeps it.
		name: "routeros_ipv6_address",
		config: `
resource "routeros_ipv6_address" "test" {
  interface = "bridge"
  address   = "fc00:4::/64"
  advertise = true
  eui_64    = true
  no_dad    = true
  comment   = ""
  disabled  = false
}
`,
		change: [2]string{`comment   = ""`, `comment   = "changed"`},
	},
	{
		name: "routeros_ipv6_address",
		config: `
resource "routeros_ipv6_address" "plain" {
  interface = "bridge"
  address   = "fc00:5::1/64"
  advertise = true
  eui_64    = false
}
`,
		importOf: "routeros_ipv6_address.plain", importID: "address=fc00:5::1/64",
		change: [2]string{`::1/64`, `::2/64`},
	}, {
		// The router takes the prefix from the pool.
		name: "routeros_ipv6_address",
		config: `
resource "routeros_ipv6_address" "pool" {
  interface = "bridge"
  from_pool = routeros_ipv6_pool.first.name
  advertise = true
}

resource "routeros_ipv6_pool" "first" {
  name          = "upgrade-v6-first"
  prefix        = "2001:db8:21::/48"
  prefix_length = 64
}

resource "routeros_ipv6_pool" "second" {
  name          = "upgrade-v6-second"
  prefix        = "2001:db8:22::/48"
  prefix_length = 64
}
`,
		change: [2]string{"routeros_ipv6_pool.first.name", "routeros_ipv6_pool.second.name"},
	}, {
		// The router completes the address from the pool.
		name: "routeros_ipv6_address",
		config: `
resource "routeros_ipv6_address" "eui" {
  interface = "bridge"
  from_pool = routeros_ipv6_pool.eui.name
  advertise = true
  eui_64    = false
}

resource "routeros_ipv6_pool" "eui" {
  name          = "upgrade-v6-eui"
  prefix        = "2001:db8:25::/48"
  prefix_length = 64
}
`,
		change: [2]string{`eui_64    = false`, `eui_64    = true`},
	}, {
		// The completed address has the MAC address of the interface.
		name: "routeros_ipv6_address",
		config: `
resource "routeros_ipv6_address" "eui_moved" {
  interface = "bridge"
  from_pool = routeros_ipv6_pool.eui_moved.name
  advertise = true
  eui_64    = true
}

resource "routeros_ipv6_pool" "eui_moved" {
  name          = "upgrade-v6-eui-moved"
  prefix        = "2001:db8:26::/48"
  prefix_length = 64
}
`,
		change: [2]string{`"bridge"`, `"ether4"`},
	}, {
		// Without EUI-64 the plan promises that the address stays.
		name: "routeros_ipv6_address",
		config: `
resource "routeros_ipv6_address" "pool_moved" {
  interface = "bridge"
  from_pool = routeros_ipv6_pool.pool_moved.name
  advertise = true
  eui_64    = false
}

resource "routeros_ipv6_pool" "pool_moved" {
  name          = "upgrade-v6-pool-moved"
  prefix        = "2001:db8:27::/48"
  prefix_length = 64
}
`,
		change: [2]string{`interface = "bridge"`, `interface = "ether4"`},
	}, {
		name: "routeros_ipv6_address",
		config: `
resource "routeros_ipv6_address" "eui_off" {
  interface = "bridge"
  from_pool = routeros_ipv6_pool.eui_off.name
  advertise = true
  eui_64    = true
}

resource "routeros_ipv6_pool" "eui_off" {
  name          = "upgrade-v6-eui-off"
  prefix        = "2001:db8:28::/48"
  prefix_length = 64
}
`,
		change: [2]string{`eui_64    = true`, `eui_64    = false`},
	},
	{
		name: "routeros_ipv6_address",
		config: `
resource "routeros_ipv6_address" "moved" {
  interface = "bridge"
  address   = "fe80::5:1/64"
  advertise = false
}
`,
		change: [2]string{`"bridge"
  address   = "fe80::5:1/64"`, `"ether4"
  address   = "2001:db8:23::1/64"`},
	}, {
		name: "routeros_ipv6_address",
		config: `
resource "routeros_ipv6_address" "disabled" {
  interface = "bridge"
  address   = "2001:db8:24::1/64"
  advertise = false
  disabled  = false
}
`,
		change: [2]string{"disabled  = false", "disabled  = true"},
	},

	{
		name: "routeros_ipv6_dhcp_client_option",
		config: `
resource "routeros_ipv6_dhcp_client_option" "test" {
  name    = "upgrade-v6-client"
  code    = 60
  value   = "0x01"
}
`,
		importOf: "routeros_ipv6_dhcp_client_option.test", importID: "name=upgrade-v6-client",
		change: [2]string{`"0x01"`, `"0x02"`},
	},
	{
		name: "routeros_ipv6_dhcp_server",
		config: `
resource "routeros_ipv6_dhcp_server" "test" {
  name          = "upgrade-v6-server"
  interface     = "bridge"
  address_pool  = routeros_ipv6_pool.addresses.name
  address_lists = ["upgrade-0", "upgrade-1"]
  lease_time    = "1m"
  comment       = ""
  disabled      = false
  rapid_commit  = false
}

resource "routeros_ipv6_pool" "addresses" {
  name          = "upgrade-v6-addresses"
  prefix        = "2001:db8:40::/65"
  prefix_length = 128
}
`,
		importOf: "routeros_ipv6_dhcp_server.test", importID: "name=upgrade-v6-server",
		change: [2]string{`"upgrade-0", `, ``},
	}, {
		name: "routeros_ipv6_dhcp_server",
		config: `
resource "routeros_ipv6_dhcp_server" "disabled" {
  name          = "upgrade-v6-server-disabled"
  interface     = "ether4"
  address_pool  = "static-only"
  disabled      = false
}
`,
		change: [2]string{"disabled      = false", "disabled      = true"},
	}, {
		// The reply to this update often reports the server as invalid.
		name: "routeros_ipv6_dhcp_server",
		config: `
resource "routeros_ipv6_dhcp_server" "enabled" {
  name          = "upgrade-v6-server-enabled"
  interface     = "ether4"
  address_pool  = "static-only"
  disabled      = true
}
`,
		change: [2]string{"disabled      = true", "disabled      = false"},
	},
	{
		name: "routeros_ipv6_dhcp_server_binding",
		config: `
resource "routeros_ipv6_dhcp_server_binding" "test" {
  address  = "2001:db8::726/128"
  duid     = "0x00030001aabbccddee02"
  iaid     = 726
  server   = "all"
  comment  = ""
  disabled = true
}
`,
		importOf: "routeros_ipv6_dhcp_server_binding.test", importID: "address=2001:db8::726/128",
		change: [2]string{`comment  = ""`, `comment  = "changed"`},
	}, {
		name: "routeros_ipv6_dhcp_server_binding",
		config: `
resource "routeros_ipv6_dhcp_server_binding" "disabled" {
  address  = "2001:db8::727/128"
  duid     = "0x00030001aabbccddee03"
  iaid     = 727
  server   = "all"
  disabled = false
}
`,
		change: [2]string{"disabled = false", "disabled = true"},
	},
	{
		name: "routeros_ipv6_dhcp_server_option",
		config: `
resource "routeros_ipv6_dhcp_server_option" "test" {
  name    = "upgrade-v6-option"
  code    = 24
  value   = "0x07'example'0x05'local'0x00"
  comment = ""
}
`,
		importOf: "routeros_ipv6_dhcp_server_option.test", importID: "name=upgrade-v6-option",
		change: [2]string{`'local'`, `'other'`},
	},
	{
		name: "routeros_ipv6_dhcp_server_option_sets",
		config: `
resource "routeros_ipv6_dhcp_server_option_sets" "test" {
  name    = "upgrade-v6-set"
  options = [routeros_ipv6_dhcp_server_option.a.name, routeros_ipv6_dhcp_server_option.b.name]
  comment = ""
}

resource "routeros_ipv6_dhcp_server_option" "a" {
  name  = "upgrade-v6-set-a"
  code  = 24
  value = "0x01"
}

resource "routeros_ipv6_dhcp_server_option" "b" {
  name  = "upgrade-v6-set-b"
  code  = 25
  value = "0x02"
}
`,
		importOf: "routeros_ipv6_dhcp_server_option_sets.test", importID: "name=upgrade-v6-set",
		change: [2]string{`, routeros_ipv6_dhcp_server_option.b.name`, ``},
	},
	{
		name: "routeros_ipv6_firewall_addr_list",
		config: `
resource "routeros_ipv6_firewall_addr_list" "test" {
  list     = "upgrade-v6"
  address  = "2001:db8:5::1"
  comment  = ""
  disabled = false
}
`,
		importOf: "routeros_ipv6_firewall_addr_list.test", importID: "list=upgrade-v6",
		change: [2]string{`comment  = ""`, `comment  = "changed"`},
	},
	{
		name: "routeros_ipv6_firewall_addr_list",
		config: `
resource "routeros_ipv6_firewall_addr_list" "timeout" {
  list    = "upgrade-v6-timeout"
  address = "2001:db8:6::/64"
  timeout = "50m"
}
`,
		change: [2]string{`6::/64`, `7::/64`},
	}, {
		// An entry with a timeout is dynamic.
		name: "routeros_ipv6_firewall_addr_list",
		config: `
resource "routeros_ipv6_firewall_addr_list" "expires" {
  list    = "upgrade-v6-expires"
  address = "2001:db8:8::/64"
  comment = "static"
}
`,
		change: [2]string{`comment = "static"`, `timeout = "1h"`},
	},
	{
		name: "routeros_ipv6_neighbor_discovery",
		config: `
resource "routeros_ipv6_neighbor_discovery" "test" {
  interface                     = "ether2"
  hop_limit                     = 33
  managed_address_configuration = false
  mtu                           = 9000
  pref64                        = []
  ra_preference                 = "high"
  reachable_time                = "10m"
  comment                       = ""
  disabled                      = false
}
`,
		importOf: "routeros_ipv6_neighbor_discovery.test", importID: "interface=ether2",
		change: [2]string{`= 33`, `= 34`},
	}, {
		name: "routeros_ipv6_neighbor_discovery",
		config: `
resource "routeros_ipv6_neighbor_discovery" "disabled" {
  interface = "ether3"
  disabled  = false
}
`,
		change: [2]string{"disabled  = false", "disabled  = true"},
	},
	{
		name: "routeros_ipv6_pool",
		config: `
resource "routeros_ipv6_pool" "test" {
  name          = "upgrade-v6-pool"
  prefix        = "2001:db8:13::/48"
  prefix_length = 64
}
`,
		importOf: "routeros_ipv6_pool.test", importID: "name=upgrade-v6-pool",
		change: [2]string{`= 64`, `= 63`},
	},
	{
		name: "routeros_ipv6_route",
		config: `
resource "routeros_ipv6_route" "test" {
  dst_address = "2001:db8:99::/48"
  gateway     = "2001:db8:1000::1"
  comment     = ""
  disabled    = false
  pref_src    = ""
}
`,
		importOf: "routeros_ipv6_route.test", importID: "dst-address=2001:db8:99::/48",
		change: [2]string{`disabled    = false`, `distance    = 2`},
	}, {
		// An active route, which the change turns off.
		name: "routeros_ipv6_route",
		config: `
resource "routeros_ipv6_route" "active" {
  dst_address = "2001:db8:98::/48"
  gateway     = "bridge"
  disabled    = false
}
`,
		change: [2]string{"disabled    = false", "disabled    = true"},
	}, {
		name: "routeros_ipv6_route",
		config: `
resource "routeros_ipv6_route" "enabled" {
  dst_address = "2001:db8:97::/48"
  gateway     = "bridge"
  disabled    = true
}
`,
		change: [2]string{"disabled    = true", "disabled    = false"},
	},

	{
		name: "routeros_ipv6_settings",
		config: `
resource "routeros_ipv6_settings" "test" {
  accept_redirects       = "no"
  allow_fast_path        = true
  disable_ipv6           = false
  stale_neighbor_timeout = "60"
}
`,
		importOf: "routeros_ipv6_settings.test", importID: ".",
		change: [2]string{"allow_fast_path        = true", "allow_fast_path        = false"},
	},
	{
		name: "routeros_routing_bfd_configuration",
		config: `
resource "routeros_routing_bfd_configuration" "test" {
  interfaces  = ["ether2", "ether3"]
  addresses   = []
  vrf         = "main"
  forbid_bfd  = false
  disabled    = false
  min_rx      = "300ms"
}
`,
		importOf: "routeros_routing_bfd_configuration.test", importID: "vrf=main",
		change: [2]string{`"ether2", `, ``},
	}, {
		name: "routeros_routing_bfd_configuration",
		config: `
resource "routeros_routing_bfd_configuration" "disabled" {
  interfaces = ["ether4"]
  disabled   = false
}
`,
		change: [2]string{"disabled   = false", "disabled   = true"},
	},
	{
		name: "routeros_routing_bgp_instance",
		config: `
resource "routeros_routing_bgp_instance" "test" {
  name               = "upgrade-bgp-instance"
  as                 = "65000"
  ignore_as_path_len = false
  router_id          = "192.0.2.1"
  comment            = ""
  disabled           = false
}
`,
		importOf: "routeros_routing_bgp_instance.test", importID: "name=upgrade-bgp-instance",
		change: [2]string{`"65000"`, `"65001"`},
	}, {
		name: "routeros_routing_bgp_instance",
		config: `
resource "routeros_routing_bgp_instance" "disabled" {
  name     = "upgrade-bgp-instance-disabled"
  as       = "65000"
  disabled = false
}
`,
		change: [2]string{"disabled = false", "disabled = true"},
	},

	{
		name: "routeros_routing_filter_rule",
		config: `
resource "routeros_routing_filter_rule" "test" {
  chain    = "upgrade-chain"
  rule     = "if (dst in 192.168.1.0/24 && dst-len>24) {set distance +1; accept} else {set distance -1; accept}"
  comment  = ""
  disabled = false
}
`,
		importOf: "routeros_routing_filter_rule.test", importID: "chain=upgrade-chain",
		change: [2]string{`distance +1`, `distance +2`},
	}, {
		name: "routeros_routing_filter_rule",
		config: `
resource "routeros_routing_filter_rule" "disabled" {
  chain    = "upgrade-chain-disabled"
  rule     = "accept"
  disabled = false
}
`,
		change: [2]string{"disabled = false", "disabled = true"},
	},

	{
		name: "routeros_routing_id",
		config: `
resource "routeros_routing_id" "test" {
  name              = "upgrade-router-id"
  router_id         = "192.0.2.10"
  select_dynamic_id = "any"
  comment           = ""
  disabled          = false
}
`,
		importOf: "routeros_routing_id.test", importID: "name=upgrade-router-id",
		change: [2]string{`2.10"`, `2.11"`},
	}, {
		// The router chooses the ID until the change sets one. The way back is no case: the router refuses an empty ID,
		// which v2.24.0 sends too.
		name: "routeros_routing_id",
		config: `
resource "routeros_routing_id" "dynamic" {
  name              = "upgrade-router-id-dynamic"
  select_dynamic_id = "lowest"
}
`,
		change: [2]string{`= "lowest"`, "= \"lowest\"\n  router_id         = \"192.0.2.12\""},
	},
	{
		name: "routeros_routing_id",
		config: `
resource "routeros_routing_id" "disabled" {
  name              = "upgrade-router-id-disabled"
  select_dynamic_id = "any"
  disabled          = false
}
`,
		change: [2]string{"disabled          = false", "disabled          = true"},
	},

	{
		name: "routeros_routing_igmp_proxy",
		config: `
resource "routeros_routing_igmp_proxy" "test" {
  robustness              = 3
  query_interval          = "2m5s"
  query_response_interval = "10s"
}
`,
		importOf: "routeros_routing_igmp_proxy.test", importID: ".",
		change: [2]string{`= 3`, `= 2`},
	},
	{
		name: "routeros_routing_igmp_proxy_interface",
		config: `
resource "routeros_routing_igmp_proxy_interface" "test" {
  interface           = "ether3"
  alternative_subnets = ["192.0.2.1/32", "192.0.2.2/32"]
  threshold           = 5
  upstream            = false
  comment             = ""
  disabled            = true
}
`,
		importOf: "routeros_routing_igmp_proxy_interface.test", importID: "interface=ether3",
		change: [2]string{`"192.0.2.1/32", `, ``},
	}, {
		name: "routeros_routing_igmp_proxy_interface",
		config: `
resource "routeros_routing_igmp_proxy_interface" "disabled" {
  interface = "ether4"
  disabled  = false
}
`,
		change: [2]string{"disabled  = false", "disabled  = true"},
	},

	{
		name: "routeros_routing_ospf_area",
		config: `
resource "routeros_routing_ospf_instance" "for_area" {
  name = "upgrade-ospf-for-area"
}

resource "routeros_routing_ospf_area" "test" {
  name         = "upgrade-ospf-area"
  instance     = routeros_routing_ospf_instance.for_area.name
  area_id      = "0.0.0.7"
  type         = "stub"
  no_summaries = true
  default_cost = 10
  comment      = ""
  disabled     = false
}
`,
		importOf: "routeros_routing_ospf_area.test", importID: "name=upgrade-ospf-area",
		change: [2]string{`= 10
`, `= 11
`},
	}, {
		name: "routeros_routing_ospf_area",
		config: `
resource "routeros_routing_ospf_instance" "for_disabled" {
  name = "upgrade-ospf-for-disabled"
}

resource "routeros_routing_ospf_area" "disabled" {
  name     = "upgrade-ospf-area-disabled"
  instance = routeros_routing_ospf_instance.for_disabled.name
  disabled = false
}
`,
		change: [2]string{"disabled = false", "disabled = true"},
	},
	{
		name: "routeros_routing_ospf_area",
		config: `
resource "routeros_routing_ospf_instance" "for_minimal" {
  name = "upgrade-ospf-for-minimal"
}

resource "routeros_routing_ospf_area" "minimal" {
  name         = "upgrade-ospf-area-min"
  instance     = routeros_routing_ospf_instance.for_minimal.name
  no_summaries = false
}
`,
	},
	{
		name: "routeros_routing_ospf_area_range",
		config: `
resource "routeros_routing_ospf_instance" "for_range" {
  name = "upgrade-ospf-for-range"
}

resource "routeros_routing_ospf_area" "for_range" {
  name     = "upgrade-ospf-area-for-range"
  instance = routeros_routing_ospf_instance.for_range.name
}

resource "routeros_routing_ospf_area_range" "test" {
  area      = routeros_routing_ospf_area.for_range.name
  prefix    = "198.51.100.0/24"
  advertise = true
  comment   = ""
  disabled  = true
}
`,
		importOf: "routeros_routing_ospf_area_range.test", importID: "prefix=198.51.100.0/24",
		change: [2]string{`advertise = true`, `advertise = false`},
	},
	{
		name: "routeros_routing_ospf_instance",
		config: `
resource "routeros_routing_ospf_instance" "test" {
  name              = "upgrade-ospf"
  originate_default = "never"
  redistribute      = ["connected", "static"]
  comment           = ""
  disabled          = false
}
`,
		importOf: "routeros_routing_ospf_instance.test", importID: "name=upgrade-ospf",
		change: [2]string{`, "static"`, ``},
	}, {
		name: "routeros_routing_ospf_instance",
		config: `
resource "routeros_routing_ospf_instance" "disabled" {
  name     = "upgrade-ospf-disabled"
  disabled = false
}
`,
		change: [2]string{"disabled = false", "disabled = true"},
	},

	{
		name: "routeros_routing_pimsm_igmp_interface_template",
		config: `
resource "routeros_routing_pimsm_instance" "for_igmp" {
  name     = "upgrade-pim-for-igmp"
  afi      = "ipv6"
  disabled = true
}

resource "routeros_routing_pimsm_igmp_interface_template" "test" {
  instance       = routeros_routing_pimsm_instance.for_igmp.name
  interfaces     = ["ether3", "ether4"]
  robustness     = 3
  query_interval = "2m"
  disabled       = true
}
`,
		importOf: "routeros_routing_pimsm_igmp_interface_template.test", importID: "instance=upgrade-pim-for-igmp",
		change: [2]string{`"ether3", `, ``},
	}, {
		name: "routeros_routing_pimsm_igmp_interface_template",
		config: `
resource "routeros_routing_pimsm_instance" "for_disabled" {
  name = "upgrade-pim-for-igmp-interface-template"
  afi  = "ipv6"
}

resource "routeros_routing_pimsm_igmp_interface_template" "disabled" {
  instance   = routeros_routing_pimsm_instance.for_disabled.name
  interfaces = ["ether4"]
  disabled   = false
}
`,
		change: [2]string{"disabled   = false", "disabled   = true"},
	},
	{
		name: "routeros_routing_pimsm_instance",
		config: `
resource "routeros_routing_pimsm_instance" "test" {
  name          = "upgrade-pim"
  vrf           = "main"
  afi           = "ipv6"
  switch_to_spt = true
  disabled      = true
}
`,
		importOf: "routeros_routing_pimsm_instance.test", importID: "name=upgrade-pim",
		change: [2]string{`spt = true`, `spt = false`},
	}, {
		name: "routeros_routing_pimsm_instance",
		config: `
resource "routeros_routing_pimsm_instance" "disabled" {
  name     = "upgrade-pim-disabled"
  afi      = "ip"
  disabled = false
}
`,
		change: [2]string{"disabled = false", "disabled = true"},
	},

	{
		name: "routeros_routing_pimsm_interface_template",
		config: `
resource "routeros_routing_pimsm_instance" "for_template" {
  name     = "upgrade-pim-for-template"
  afi      = "ipv6"
  disabled = true
}

resource "routeros_routing_pimsm_interface_template" "test" {
  instance   = routeros_routing_pimsm_instance.for_template.name
  interfaces = ["ether3", "ether4"]
  disabled   = true
}
`,
		importOf: "routeros_routing_pimsm_interface_template.test", importID: "instance=upgrade-pim-for-template",
		change: [2]string{`"ether3", `, ``},
	}, {
		name: "routeros_routing_pimsm_interface_template",
		config: `
resource "routeros_routing_pimsm_instance" "for_disabled" {
  name = "upgrade-pim-for-interface-template"
  afi  = "ipv6"
}

resource "routeros_routing_pimsm_interface_template" "disabled" {
  instance   = routeros_routing_pimsm_instance.for_disabled.name
  interfaces = ["ether4"]
  disabled   = false
}
`,
		change: [2]string{"disabled   = false", "disabled   = true"},
	},
	{
		name: "routeros_routing_pimsm_static_rp",
		config: `
resource "routeros_routing_pimsm_instance" "for_rp" {
  name     = "upgrade-pim-for-rp"
  afi      = "ipv6"
  disabled = true
}

resource "routeros_routing_pimsm_static_rp" "test" {
  instance = routeros_routing_pimsm_instance.for_rp.name
  group    = "ff3e::/16"
  address  = "2001:db8::1"
  disabled = true
}
`,
		importOf: "routeros_routing_pimsm_static_rp.test", importID: "instance=upgrade-pim-for-rp",
		change: [2]string{`8::1"`, `8::2"`},
	}, {
		name: "routeros_routing_pimsm_static_rp",
		config: `
resource "routeros_routing_pimsm_instance" "for_disabled" {
  name = "upgrade-pim-for-static-rp"
  afi  = "ipv6"
}

resource "routeros_routing_pimsm_static_rp" "disabled" {
  instance   = routeros_routing_pimsm_instance.for_disabled.name
  group      = "ff3e::/16"
  address    = "2001:db8::3"
  disabled   = false
}
`,
		change: [2]string{"disabled   = false", "disabled   = true"},
	},
	{
		name: "routeros_ipv6_dhcp_client",
		config: `
resource "routeros_ipv6_dhcp_client" "test" {
  interface          = "ether4"
  request            = ["prefix"]
  pool_name          = "upgrade-v6-provider"
  pool_prefix_length = 64
  prefix_hint        = "::/60"
  script             = ""
  comment            = ""
  disabled           = false
}
`,
		importOf: "routeros_ipv6_dhcp_client.test", importID: "interface=ether4",
		change: [2]string{`"::/60"`, `"::/56"`},
	}, {
		name: "routeros_ipv6_dhcp_client",
		config: `
resource "routeros_ipv6_dhcp_client" "disabled" {
  interface = "ether2"
  request   = ["address"]
  disabled  = false
}
`,
		change: [2]string{"disabled  = false", "disabled  = true"},
	}, {
		// The DUID follows this argument.
		name: "routeros_ipv6_dhcp_client",
		config: `
resource "routeros_ipv6_dhcp_client" "duid" {
  interface          = "ether2"
  request            = ["address"]
  use_interface_duid = false
}
`,
		change: [2]string{"use_interface_duid = false", "use_interface_duid = true"},
	},
	{
		name: "routeros_ipv6_dhcp_client",
		config: `
resource "routeros_ipv6_dhcp_client" "options" {
  interface    = "ether3"
  request      = ["address", "prefix"]
  pool_name    = "upgrade-v6-options"
  dhcp_options = []
}
`,
		change: [2]string{`"address", `, ""},
	},
	{
		name: "routeros_ipv6_firewall_filter",
		config: `
resource "routeros_ipv6_firewall_filter" "test" {
  chain       = "upgrade-v6-filter"
  action      = "drop"
  src_address = "ff00::/8"
  protocol    = "icmpv6"
  hop_limit   = "equal:1"
  log         = false
  log_prefix  = ""
  comment     = ""
  disabled    = false
}
`,
		importOf: "routeros_ipv6_firewall_filter.test", importID: "chain=upgrade-v6-filter",
		change: [2]string{"equal:1", "equal:2"},
	}, {
		name: "routeros_ipv6_firewall_filter",
		config: `
resource "routeros_ipv6_firewall_filter" "disabled" {
  chain    = "upgrade-v6-filter-disabled"
  action   = "accept"
  disabled = false
}
`,
		change: [2]string{"disabled = false", "disabled = true"},
	},
	{
		name: "routeros_ipv6_firewall_filter",
		config: `
resource "routeros_ipv6_firewall_filter" "address_list" {
  chain                = "upgrade-v6-list"
  action               = "add-src-to-address-list"
  address_list         = "upgrade-v6-seen"
  address_list_timeout = "10s"
  place_before         = routeros_ipv6_firewall_filter.anchor.id
}

resource "routeros_ipv6_firewall_filter" "anchor" {
  chain  = "upgrade-v6-list"
  action = "accept"
}
`,
		change: [2]string{`"10s"`, `"20s"`},
	},
	{
		name: "routeros_ipv6_firewall_nat",
		config: `
resource "routeros_ipv6_firewall_nat" "test" {
  chain    = "upgrade-v6-nat"
  action   = "accept"
  comment  = ""
  disabled = true
}
`,
		importOf: "routeros_ipv6_firewall_nat.test", importID: "chain=upgrade-v6-nat",
		change: [2]string{`comment  = ""`, `comment  = "changed"`},
	}, {
		name: "routeros_ipv6_firewall_nat",
		config: `
resource "routeros_ipv6_firewall_nat" "disabled" {
  chain    = "upgrade-v6-nat-disabled"
  action   = "accept"
  disabled = false
}
`,
		change: [2]string{"disabled = false", "disabled = true"},
	},
	{
		name: "routeros_ipv6_firewall_mangle",
		config: `
resource "routeros_ipv6_firewall_mangle" "test" {
  chain               = "upgrade-v6-mangle"
  action              = "mark-connection"
  new_connection_mark = "upgrade-mark"
  passthrough         = false
  comment             = ""
  disabled            = false
}
`,
		importOf: "routeros_ipv6_firewall_mangle.test", importID: "chain=upgrade-v6-mangle",
		change: [2]string{`"upgrade-mark"`, `"upgrade-other"`},
	}, {
		name: "routeros_ipv6_firewall_mangle",
		config: `
resource "routeros_ipv6_firewall_mangle" "disabled" {
  chain    = "upgrade-v6-mangle-disabled"
  action   = "accept"
  disabled = false
}
`,
		change: [2]string{"disabled = false", "disabled = true"},
	},
	{
		name: "routeros_ipv6_firewall_mangle",
		config: `
resource "routeros_ipv6_firewall_mangle" "minimal" {
  chain               = "upgrade-v6-mangle-min"
  action              = "mark-connection"
  new_connection_mark = "upgrade-mark-min"
}
`,
		importOf: "routeros_ipv6_firewall_mangle.minimal", importID: "chain=upgrade-v6-mangle-min",
	},
	{
		// The router sets passthrough itself when the new action knows it.
		name: "routeros_ipv6_firewall_mangle",
		config: `
resource "routeros_ipv6_firewall_mangle" "action" {
  chain  = "upgrade-v6-mangle-action"
  action = "accept"
}
`,
		change: [2]string{`action = "accept"`, "action = \"mark-connection\"\n  new_connection_mark = \"upgrade-mark-action\""},
	},
	{
		name: "routeros_routing_bgp_connection",
		config: `
resource "routeros_routing_bgp_instance" "for_connection" {
  name = "upgrade-bgp-for-connection"
  as   = "65000"
}

resource "routeros_routing_bgp_connection" "test" {
  name        = "upgrade-bgp-connection"
  instance    = routeros_routing_bgp_instance.for_connection.name
  as          = "65000"
  hold_time   = "infinity"
  comment     = ""
  templates   = []
  tcp_md5_key = "poipoipoi"
  multihop    = false
  input {
    accept_nlri               = ""
    affinity                  = "alone"
    allow_as                  = 0
    filter                    = ""
    limit_process_routes_ipv4 = 5
  }
  local {
    address = "127.0.0.1"
    port    = 22334
    role    = "ebgp"
  }
  output {
    affinity          = "alone"
    default_originate = "never"
    filter_chain      = ""
    redistribute      = "rip,bgp"
  }
  remote {
    address = "172.17.0.1"
    as      = "12345"
    ttl     = "5"
  }
}
`,
		importOf: "routeros_routing_bgp_connection.test", importID: "name=upgrade-bgp-connection",
		change:        [2]string{`"rip,bgp"`, `"rip"`},
		importUpdates: []string{"comment", "input", "local", "remote"}, // an import does not read the blocks
	}, {
		name: "routeros_routing_bgp_connection",
		config: `
resource "routeros_routing_bgp_instance" "for_disabled" {
  name = "upgrade-bgp-for-disabled"
  as   = "65000"
}

resource "routeros_routing_bgp_connection" "disabled" {
  name     = "upgrade-bgp-connection-disabled"
  instance = routeros_routing_bgp_instance.for_disabled.name
  as       = "65000"
  disabled = false
  local {
    role = "ebgp"
  }
  remote {
    address = "172.17.0.4"
  }
}
`,
		change: [2]string{"disabled = false", "disabled = true"},
	},
	{
		// Without an output block, although the router always reports a property of it.
		name: "routeros_routing_bgp_connection",
		config: `
resource "routeros_routing_bgp_instance" "for_minimal" {
  name = "upgrade-bgp-for-minimal"
  as   = "65000"
}

resource "routeros_routing_bgp_connection" "minimal" {
  name     = "upgrade-bgp-connection-min"
  instance = routeros_routing_bgp_instance.for_minimal.name
  as       = "65000"
  local {
    role = "ebgp"
  }
  remote {
    address = "172.17.0.2"
  }
}
`,
		change: [2]string{"172.17.0.2", "172.17.0.3"},
	},
	{
		name: "routeros_routing_bgp_evpn",
		config: `
resource "routeros_routing_bgp_instance" "for_evpn" {
  name = "upgrade-bgp-for-evpn"
  as   = "65000"
}

resource "routeros_routing_bgp_evpn" "test" {
  name     = "upgrade-evpn"
  instance = routeros_routing_bgp_instance.for_evpn.name
  vni      = 1011
  comment  = ""
  disabled = false
  export {
    route_targets = ["1011:1", "1011:2"]
  }
  import {
    route_targets = ["1011:1"]
  }
}
`,
		importOf: "routeros_routing_bgp_evpn.test", importID: "name=upgrade-evpn",
		change:        [2]string{`["1011:1", "1011:2"]`, `["1011:2"]`},
		importUpdates: []string{"comment", "export", "import"}, // an import does not read the blocks
	},
	{
		name: "routeros_routing_bgp_template",
		config: `
resource "routeros_routing_bgp_template" "test" {
  name      = "upgrade-bgp-template"
  as        = "65521"
  comment   = ""
  save_to   = ""
  templates = []
  input {
    limit_process_routes_ipv4 = 5
    filter                    = ""
  }
  output {
    affinity             = "alone"
    keep_sent_attributes = true
    default_originate    = "never"
  }
}
`,
		importOf: "routeros_routing_bgp_template.test", importID: "name=upgrade-bgp-template",
		change:        [2]string{`"never"`, `"always"`},
		importUpdates: []string{"comment", "input"}, // an import does not read the blocks
	},
	{
		name: "routeros_routing_bgp_template",
		config: `
resource "routeros_routing_bgp_template" "minimal" {
  name = "upgrade-bgp-template-min"
  as   = "65521"
}
`,
		importOf: "routeros_routing_bgp_template.minimal", importID: "name=upgrade-bgp-template-min",
		change: [2]string{`"65521"`, `"65522"`},
	},
	{
		name: "routeros_routing_ospf_interface_template",
		config: `
resource "routeros_routing_ospf_instance" "for_interface" {
  name = "upgrade-ospf-for-interface"
}

resource "routeros_routing_ospf_area" "for_interface" {
  name     = "upgrade-ospf-area-for-interface"
  instance = routeros_routing_ospf_instance.for_interface.name
}

resource "routeros_routing_ospf_interface_template" "test" {
  area                = routeros_routing_ospf_area.for_interface.name
  interfaces          = ["ether3", "ether4"]
  networks            = []
  auth                = "md5"
  auth_id             = 1
  auth_key            = "12345678"
  auth_key_wo_version = 1
  passive             = true
  comment             = ""
  disabled            = false
}
`,
		importOf: "routeros_routing_ospf_interface_template.test", importID: "area=upgrade-ospf-area-for-interface",
		change:        [2]string{`"ether3", `, ""},
		importUpdates: []string{"auth_key_wo_version", "comment"},
	}, {
		name: "routeros_routing_ospf_interface_template",
		config: `
resource "routeros_routing_ospf_instance" "for_disabled" {
  name = "upgrade-ospf-for-disabled-template"
}

resource "routeros_routing_ospf_area" "for_disabled" {
  name     = "upgrade-ospf-area-for-disabled-template"
  instance = routeros_routing_ospf_instance.for_disabled.name
}

resource "routeros_routing_ospf_interface_template" "disabled" {
  area       = routeros_routing_ospf_area.for_disabled.name
  interfaces = ["ether4"]
  disabled   = false
}
`,
		change: [2]string{"disabled   = false", "disabled   = true"},
	},
	{
		name: "routeros_routing_rule",
		config: `
resource "routeros_routing_rule" "test" {
  dst_address = "198.51.100.0/24"
  action      = "lookup-only-in-table"
  interface   = "ether1"
  table       = "main"
  comment     = ""
  disabled    = false
}
`,
		importOf: "routeros_routing_rule.test", importID: "dst-address=198.51.100.0/24",
		change: [2]string{`"lookup-only-in-table"`, `"lookup"`},
	}, {
		name: "routeros_routing_rule",
		config: `
resource "routeros_routing_rule" "disabled" {
  dst_address = "198.51.103.0/24"
  action      = "drop"
  disabled    = false
}
`,
		change: [2]string{"disabled    = false", "disabled    = true"},
	},
	{
		name: "routeros_routing_rule",
		config: `
resource "routeros_routing_rule" "ordered" {
  dst_address   = "198.51.101.0/24"
  action        = "drop"
  enforce_order = true
  place_before  = routeros_routing_rule.anchor.id
}

resource "routeros_routing_rule" "anchor" {
  dst_address = "198.51.102.0/24"
  action      = "drop"
}
`,
		change: [2]string{`"drop"`, `"unreachable"`},
	},
	{
		name: "routeros_routing_table",
		config: `
resource "routeros_routing_table" "test" {
  name     = "upgrade-table"
  fib      = false
  comment  = ""
  disabled = false
}
`,
		importOf: "routeros_routing_table.test", importID: "name=upgrade-table",
		change: [2]string{`comment  = ""`, `comment  = "changed"`},
	}, {
		name: "routeros_routing_table",
		config: `
resource "routeros_routing_table" "disabled" {
  name     = "upgrade-table-disabled"
  fib      = false
  disabled = false
}
`,
		change: [2]string{"disabled = false", "disabled = true"},
	},
	{
		name: "routeros_tool_bandwidth_server",
		config: `
resource "routeros_tool_bandwidth_server" "test" {
  enabled                 = true
  authenticate            = false
  max_sessions            = 100
  allocate_udp_ports_from = 2000
}
`,
		importOf: "routeros_tool_bandwidth_server.test", importID: ".",
		change: [2]string{"= 100", "= 99"},
	},
	{
		name: "routeros_tool_email",
		config: `
resource "routeros_tool_email" "test" {
  from                = "John Doe <jdoe@example.com>"
  password            = "password"
  password_wo_version = 1
  port                = "25"
  server              = "smtp.example.com"
  tls                 = "yes"
  user                = ""
  vrf                 = "main"
}
`,
		importOf: "routeros_tool_email.test", importID: ".",
		change:        [2]string{`"25"`, `"26"`},
		importUpdates: []string{"password_wo_version"},
	},
	{
		// The router asks its own REST API. The new code has to run the command again only for the change.
		name: "routeros_tool_fetch",
		config: `
resource "routeros_tool_fetch" "test" {
  url               = "https://127.0.0.1/rest/system/identity"
  user              = "admin"
  password          = ""
  check_certificate = "no"
  output            = "user"
}
`,
		change: [2]string{"/system/identity", "/system/resource"},
	},
	{
		name: "routeros_tool_graphing_interface",
		config: `
resource "routeros_tool_graphing_interface" "test" {
  interface     = "ether3"
  allow_address = "0.0.0.0/0"
  store_on_disk = false
}
`,
		importOf: "routeros_tool_graphing_interface.test", importID: "interface=ether3",
		change: [2]string{`"0.0.0.0/0"`, `"192.0.2.0/24"`},
	},
	{
		name: "routeros_tool_graphing_queue",
		config: `
resource "routeros_tool_graphing_queue" "test" {
  simple_queue  = "all"
  allow_address = "0.0.0.0/0"
  allow_target  = false
  store_on_disk = false
}
`,
		change: [2]string{`"0.0.0.0/0"`, `"192.0.2.0/24"`},
	},
	{
		name: "routeros_tool_graphing_resource",
		config: `
resource "routeros_tool_graphing_resource" "test" {
  allow_address = "198.51.100.0/24"
  store_on_disk = false
}
`,
		change: [2]string{"store_on_disk = false", "store_on_disk = true"},
	},
	{
		name: "routeros_tool_mac_server",
		config: `
resource "routeros_tool_mac_server" "test" {
  allowed_interface_list = "static"
}
`,
		importOf: "routeros_tool_mac_server.test", importID: ".",
		change: [2]string{`"static"`, `"all"`},
	},
	{
		name: "routeros_tool_mac_server_ping",
		config: `
resource "routeros_tool_mac_server_ping" "test" {
  enabled = false
}
`,
		importOf: "routeros_tool_mac_server_ping.test", importID: ".",
		change: [2]string{"enabled = false", "enabled = true"},
	},
	{
		name: "routeros_tool_mac_server_winbox",
		config: `
resource "routeros_tool_mac_server_winbox" "test" {
  allowed_interface_list = "static"
}
`,
		importOf: "routeros_tool_mac_server_winbox.test", importID: ".",
		change: [2]string{`"static"`, `"all"`},
	},
	{
		name: "routeros_tool_netwatch",
		config: `
resource "routeros_tool_netwatch" "test" {
  name        = "upgrade-netwatch"
  type        = "icmp"
  host        = "192.0.2.1"
  interval    = "30s"
  thr_max     = "400ms"
  down_script = ""
  up_script   = ":log info up"
  comment     = ""
  disabled    = false
}
`,
		importOf: "routeros_tool_netwatch.test", importID: "name=upgrade-netwatch",
		change: [2]string{`"30s"`, `"31s"`},
	},
	{
		name: "routeros_tool_netwatch",
		config: `
resource "routeros_tool_netwatch" "http" {
  name       = "upgrade-netwatch-http"
  type       = "http-get"
  host       = "192.0.2.2"
  port       = 8080
  http_codes = "200-299"
}
`,
		importOf: "routeros_tool_netwatch.http", importID: "name=upgrade-netwatch-http",
		change: [2]string{`"200-299"`, `"200-298"`},
	},
	{
		name: "routeros_tool_romon",
		config: `
resource "routeros_tool_romon" "test" {
  enabled            = true
  romon_id           = "02:00:00:00:00:0B"
  secrets            = "upgrade"
  secrets_wo_version = 1
}
`,
		importOf: "routeros_tool_romon.test", importID: ".",
		change:        [2]string{"enabled            = true", "enabled            = false"},
		importUpdates: []string{"secrets_wo_version"},
	},
	{
		name: "routeros_tool_romon_port",
		config: `
resource "routeros_tool_romon_port" "test" {
  interface          = "ether3"
  forbid             = false
  cost               = 200
  secrets            = "upgrade"
  secrets_wo_version = 1
  comment            = ""
  disabled           = false
}
`,
		importOf: "routeros_tool_romon_port.test", importID: "interface=ether3",
		change:        [2]string{"= 200", "= 300"},
		importUpdates: []string{"comment", "secrets_wo_version"},
	},
	{
		// The entry that the router always has.
		name: "routeros_tool_romon_port",
		config: `
resource "routeros_tool_romon_port" "all" {
  interface = "all"
  cost      = 100
}
`,
		importOf: "routeros_tool_romon_port.all", importID: "interface=all",
	},
	{
		name: "routeros_tool_sniffer",
		config: `
resource "routeros_tool_sniffer" "test" {
  streaming_enabled               = true
  streaming_server                = "192.0.2.5:37008"
  filter_stream                   = true
  filter_interface                = ["ether3"]
  filter_ip_address               = []
  filter_direction                = "rx"
  filter_operator_between_entries = "or"
}
`,
		importOf: "routeros_tool_sniffer.test", importID: ".",
		change: [2]string{`"or"`, `"and"`},
	},
	{
		// The router reports in running whether the sniffer is enabled.
		name: "routeros_tool_sniffer",
		config: `
resource "routeros_tool_sniffer" "stopped" {
  enabled           = true
  streaming_enabled = false
  filter_interface  = ["ether3"]
}
`,
		change: [2]string{"enabled           = true", "enabled           = false"},
	},
}

func TestAccUpgradeRouting(t *testing.T) { testUpgrades(t, routingUpgrades) }

// Over REST, v2.24.0 stores fib = false for a new table that has it. The next refresh corrects that, but Terraform's test
// library plans without a refresh first and would see a replacement. So the released provider ignores fib here, and the new
// code gets the state as it is. It must not replace the table.
func TestAccUpgradeRoutingTableWithFib(t *testing.T) {
	if !inUpgradePart(t, os.Getenv("UPGRADE_PART"), 0) {
		t.Skip("another CI job runs it")
	}
	const address = "routeros_routing_table.fib"
	config := providerConfig + `
resource "routeros_routing_table" "fib" {
  name = "upgrade-table-fib"
  fib  = true
}
`
	stored := map[string]string{"API": "true", "REST": "false"}
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "tohaua")
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, transport)
				},
				Steps: []resource.TestStep{
					{
						ExternalProviders: map[string]resource.ExternalProvider{
							"routeros": {Source: "TohaUA/routeros", VersionConstraint: releasedVersion},
						},
						Config: strings.Replace(config, "  fib  = true\n", "  fib  = true\n  lifecycle {\n    ignore_changes = [fib]\n  }\n", 1),
						Check:  resource.TestCheckResourceAttr(address, "fib", stored[transport]),
					},
					{
						ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
						Config:                   config,
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply:             []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
							PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
						},
						Check: resource.TestCheckResourceAttr(address, "fib", "true"),
					},
				},
			})
		})
	}
}

// v2.24.0 stores 0 and "" for the arguments of a block that are not configured. If the network is unknown in the plan and then the
// same as before, the final plan must keep them: Terraform refuses anything else as "Provider produced inconsistent final plan".
func TestAccUpgradeBGPTemplateWithUnknownOutput(t *testing.T) {
	if !inUpgradePart(t, os.Getenv("UPGRADE_PART"), 1) {
		t.Skip("another CI job runs it")
	}
	const address = "routeros_routing_bgp_template.unknown"
	config := func(trigger string) string {
		return providerConfig + fmt.Sprintf(`
resource "terraform_data" "network" {
  input            = "bgp-networks"
  triggers_replace = %q
}

resource "routeros_routing_bgp_template" "unknown" {
  name = "upgrade-unknown-output"
  as   = "65522"
  output {
    affinity = "alone"
    network  = terraform_data.network.output
  }
}
`, trigger)
	}
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "tohaua")
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, transport)
				},
				Steps: []resource.TestStep{
					{
						ExternalProviders: map[string]resource.ExternalProvider{
							"routeros": {Source: "TohaUA/routeros", VersionConstraint: releasedVersion},
						},
						Config: config("1"),
						Check:  resource.TestCheckResourceAttr(address, "output.0.default_prepend", "0"),
					},
					{
						ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
						Config:                   config("1"),
						ConfigPlanChecks:         resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
					},
					{
						ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
						Config:                   config("2"),
						Check:                    resource.TestCheckResourceAttr(address, "output.0.network", "bgp-networks"),
					},
				},
			})
		})
	}
}

// The router gives these attributes another value when an update changes the argument. The old value must not stay in the state.
func TestRoutingValuesOfTheRouterFollowTheUpdate(t *testing.T) {
	type arguments = map[string]cty.Value
	text := cty.StringVal
	for _, tc := range []struct {
		name, attribute, property string
		before, after             arguments
		old, new                  string // of the router
	}{
		{
			"routeros_ipv6_firewall_mangle", "passthrough", "passthrough",
			arguments{"chain": text("forward"), "action": text("accept")},
			arguments{"chain": text("forward"), "action": text("mark-connection"), "new_connection_mark": text("a")}, "", "true",
		},
		{
			"routeros_ipv6_route", "immediate_gw", "immediate-gw",
			arguments{"gateway": text("2001:db8::1"), "disabled": cty.True},
			arguments{"gateway": text("2001:db8::1"), "disabled": cty.False}, "", "2001:db8::1%bridge",
		},
		{
			"routeros_ipv6_neighbor_discovery", "invalid", "invalid",
			arguments{"interface": text("bridge"), "disabled": cty.True},
			arguments{"interface": text("bridge"), "disabled": cty.False}, "true", "false",
		},
		{ // the interface is gone
			"routeros_ipv6_address", "invalid", "invalid",
			arguments{"interface": text("*9"), "address": text("2001:db8::1/64"), "disabled": cty.False},
			arguments{"interface": text("*9"), "address": text("2001:db8::1/64"), "disabled": cty.True}, "true", "false",
		},
		{ // the interface is gone
			"routeros_ipv6_dhcp_server", "invalid", "invalid",
			arguments{"interface": text("*9"), "name": text("a"), "address_pool": text("static-only"), "disabled": cty.False},
			arguments{"interface": text("*9"), "name": text("a"), "address_pool": text("static-only"), "disabled": cty.True}, "true", "false",
		},
		{
			"routeros_ipv6_dhcp_client", "invalid", "invalid",
			arguments{"interface": text("bridge"), "request": cty.ListVal([]cty.Value{text("address")}), "disabled": cty.True},
			arguments{"interface": text("bridge"), "request": cty.ListVal([]cty.Value{text("address")}), "disabled": cty.False}, "", "false",
		},
		{
			"routeros_ipv6_dhcp_client", "duid", "duid",
			arguments{"interface": text("bridge"), "request": cty.ListVal([]cty.Value{text("address")}), "use_interface_duid": cty.False},
			arguments{"interface": text("bridge"), "request": cty.ListVal([]cty.Value{text("address")}), "use_interface_duid": cty.True},
			"0x00030001000000000001", "0x00030001000000000002",
		},
	} {
		for _, c := range []struct {
			transport string
			framework bool
		}{{"REST", false}, {"REST", true}, {"API", true}} { // the SDK keeps the old value over the native API
			t.Run(fmt.Sprintf("%s.%s/%s/framework %v", tc.name, tc.attribute, c.transport, c.framework), func(t *testing.T) {
				l := newLife(t, tc.name, c.transport, c.framework)
				for _, step := range []struct {
					arguments arguments
					reported  string
				}{{tc.before, tc.old}, {tc.after, tc.new}} {
					l.router.hook = func(_ string, sent map[string]string) (string, bool) { // it computes the value itself, whatever the update sends
						delete(sent, tc.property)
						if sent != nil && step.reported != "" {
							sent[tc.property] = step.reported
						}
						return "", false
					}
					_, planned, private, err := l.plan(l.config(step.arguments))
					if err == nil {
						err = l.apply(planned, private, l.config(step.arguments))
					}
					if err != nil {
						t.Fatal(err)
					}
				}
				got, err := convert.Convert(l.state.GetAttr(tc.attribute), cty.String)
				if err != nil || !got.RawEquals(text(tc.new)) {
					t.Errorf("%s is %#v after the update, error %v", tc.attribute, got, err)
				}
			})
		}
	}
}

func TestLaneRoutingIsCovered(t *testing.T) {
	testLaneIsCovered(t, frameworkLaneRouting, routingUpgrades, map[string]string{
		"routeros_tool_fetch import":             "a command has no import",
		"routeros_tool_graphing_queue import":    "it takes only the ID, which this test cannot know: TestAccToolGraphingQueueTest_basic has it",
		"routeros_tool_graphing_resource import": "it takes only the ID, which this test cannot know: TestAccToolGraphingResourceTest_basic has it",
	})
}
