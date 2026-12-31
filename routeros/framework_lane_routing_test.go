package routeros

import "testing"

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
}

func TestAccUpgradeRouting(t *testing.T) { testUpgrades(t, routingUpgrades) }

func TestLaneRoutingIsCovered(t *testing.T) {
	testLaneIsCovered(t, frameworkLaneRouting, routingUpgrades, nil)
}
