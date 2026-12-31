package routeros

import (
	"fmt"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/go-cty/cty/convert"
)

var ipUpgrades = []upgradeCase{
	{
		name: "routeros_ip_dhcp_client",
		config: `
resource "routeros_ip_dhcp_client" "test" {
  interface         = "bridge"
  comment           = ""
  disabled          = false
  add_default_route = "no"
  use_peer_dns      = false
  script            = ""
}
`,
		importOf: "routeros_ip_dhcp_client.test", importID: "interface=bridge",
		change:        [2]string{`"no"`, `"yes"`},
		importUpdates: []string{"comment", "default_route_distance", "script"}, // the router has no distance without a route
	},
	{
		name: "routeros_ip_dhcp_client",
		config: `
resource "routeros_ip_dhcp_client" "minimal" {
  interface = "bridge"
}
`,
		importOf: "routeros_ip_dhcp_client.minimal", importID: "interface=bridge",
		change: [2]string{`"bridge"`, `"ether4"`},
	},
	{
		// No change here: v2.24.0 and the new code send the old raw_value with it, which RouterOS refuses.
		name: "routeros_ip_dhcp_client_option",
		config: `
resource "routeros_ip_dhcp_client_option" "test" {
  name  = "client-option-upgrade"
  code  = 60
  value = "s'upgrade'"
}
`,
		importOf: "routeros_ip_dhcp_client_option.test", importID: "name=client-option-upgrade",
	},
	{
		name: "routeros_ip_dhcp_client_option",
		config: `
resource "routeros_ip_dhcp_client_option" "minimal" {
  name = "client-option-upgrade-min"
  code = 61
}
`,
		importOf: "routeros_ip_dhcp_client_option.minimal", importID: "name=client-option-upgrade-min",
		change: [2]string{"= 61", "= 62"},
	},
	{
		name: "routeros_ip_dhcp_relay",
		config: `
resource "routeros_ip_dhcp_relay" "test" {
  name        = "relay-upgrade"
  interface   = "bridge"
  dhcp_server = "192.0.2.1"
  disabled    = false
}
`,
		importOf: "routeros_ip_dhcp_relay.test", importID: "name=relay-upgrade",
		change: [2]string{"192.0.2.1", "192.0.2.2"},
	},
	{
		name: "routeros_ip_dhcp_server",
		config: `
resource "routeros_ip_dhcp_server" "test" {
  name             = "server-upgrade"
  interface        = "bridge"
  address_pool     = "dhcp"
  comment          = ""
  disabled         = true
  add_arp          = false
  client_mac_limit = 0
  lease_script     = ""
  lease_time       = "10m"
  relay            = "0.0.0.0"
}
`,
		importOf: "routeros_ip_dhcp_server.test", importID: "name=server-upgrade",
		change:        [2]string{`"10m"`, `"20m"`},
		importUpdates: []string{"add_arp", "comment", "relay"},
	},
	{
		name: "routeros_ip_dhcp_server",
		config: `
resource "routeros_ip_dhcp_server" "minimal" {
  name      = "server-upgrade-min"
  interface = "bridge"
}
`,
		importOf: "routeros_ip_dhcp_server.minimal", importID: "name=server-upgrade-min",
		change: [2]string{`"bridge"`, `"ether4"`},
	},
	{
		name: "routeros_ip_dhcp_server_config",
		config: `
resource "routeros_ip_dhcp_server_config" "test" {
  accounting        = false
  interim_update    = "1m"
  store_leases_disk = "10m"
}
`,
		importOf: "routeros_ip_dhcp_server_config.test", importID: ".",
		change: [2]string{`"1m"`, `"0s"`},
	},
	{
		name: "routeros_ip_dhcp_server_network",
		config: `
resource "routeros_ip_dhcp_server_network" "test" {
  address    = "192.0.2.0/24"
  comment    = ""
  dns_none   = false
  dns_server = ["192.0.2.1", "192.0.2.2"]
  domain     = ""
  gateway    = "192.0.2.1"
  netmask    = 0
  ntp_server = []
}
`,
		importOf: "routeros_ip_dhcp_server_network.test", importID: "address=192.0.2.0/24",
		change: [2]string{`, "192.0.2.2"`, ""},
	},
	{
		name: "routeros_ip_dhcp_server_network",
		config: `
resource "routeros_ip_dhcp_server_network" "minimal" {
  address = "198.51.100.0/24"
}
`,
		importOf: "routeros_ip_dhcp_server_network.minimal", importID: "address=198.51.100.0/24",
	},
	{
		name: "routeros_ip_dhcp_server_lease",
		config: `
resource "routeros_ip_dhcp_server_lease" "test" {
  address      = "192.168.88.33"
  mac_address  = "aa:bb:cc:dd:ee:ff"
  block_access = false
  comment      = ""
  disabled     = false
  rate_limit   = ""
  use_src_mac  = false
}
`,
		importOf: "routeros_ip_dhcp_server_lease.test", importID: "address=192.168.88.33",
		change: [2]string{"block_access = false", "block_access = true"},
	},
	{
		name: "routeros_ip_dhcp_server_lease",
		config: `
resource "routeros_ip_dhcp_server_lease" "minimal" {
  address     = "192.168.88.34"
  mac_address = "AA:BB:CC:DD:EE:FE"
}
`,
		importOf: "routeros_ip_dhcp_server_lease.minimal", importID: "address=192.168.88.34",
	},
	{
		name: "routeros_ip_dhcp_server_option",
		config: `
resource "routeros_ip_dhcp_server_option" "test" {
  name    = "option-upgrade"
  code    = 77
  value   = "s'upgrade'"
  comment = ""
  force   = false
}
`,
		importOf: "routeros_ip_dhcp_server_option.test", importID: "name=option-upgrade",
		change: [2]string{"s'upgrade'", "s'changed'"},
	},
	{
		name: "routeros_ip_dhcp_server_option_matcher",
		config: `
resource "routeros_ip_dhcp_server_option_matcher" "test" {
  name          = "matcher-upgrade"
  code          = 60
  value         = "android-dhcp-11"
  matching_type = "exact"
  server        = "all"
  address_pool  = "dhcp"
  comment       = ""
  disabled      = false
}
`,
		importOf: "routeros_ip_dhcp_server_option_matcher.test", importID: "name=matcher-upgrade",
		change:        [2]string{"android-dhcp-11", "android-dhcp-12"},
		importUpdates: []string{"comment", "server"},
	},
	{
		name: "routeros_ip_dhcp_server_option_sets",
		config: `
resource "routeros_ip_dhcp_server_option" "member" {
  name  = "option-of-set"
  code  = 78
  value = "s'upgrade'"
}

resource "routeros_ip_dhcp_server_option_sets" "test" {
  name    = "sets-upgrade"
  options = routeros_ip_dhcp_server_option.member.name
  comment = ""
}
`,
		importOf: "routeros_ip_dhcp_server_option_sets.test", importID: "name=sets-upgrade",
		change: [2]string{`comment = ""`, `comment = "changed"`},
	},
	{
		name: "routeros_ip_dns",
		config: `
resource "routeros_ip_dns" "test" {
  allow_remote_requests = false
  cache_max_ttl         = "3d"
  query_server_timeout  = "500ms"
  query_total_timeout   = "15"
  servers               = ["192.0.2.1", "192.0.2.2"]
  use_doh_server        = ""
  verify_doh_cert       = false
}
`,
		change: [2]string{`, "192.0.2.2"`, ""},
	},
	{
		name: "routeros_ip_dns",
		config: `
resource "routeros_ip_dns" "minimal" {
  cache_size = 4096
}
`,
		change: [2]string{"4096", "2048"},
	},
	{
		name: "routeros_ip_dns_adlist",
		config: `
resource "routeros_ip_dns_adlist" "test" {
  url        = "https://127.0.0.1/hosts"
  ssl_verify = false
  disabled   = true
}
`,
		importOf: "routeros_ip_dns_adlist.test", importID: "url=https://127.0.0.1/hosts",
		change: [2]string{"/hosts", "/other"},
	},
	{
		name: "routeros_ip_dns_forwarders",
		config: `
resource "routeros_ip_dns_forwarders" "test" {
  name            = "forwarder-upgrade"
  dns_servers     = ["192.0.2.1", "192.0.2.2"]
  doh_servers     = []
  verify_doh_cert = false
  comment         = ""
  disabled        = false
}
`,
		importOf: "routeros_ip_dns_forwarders.test", importID: "name=forwarder-upgrade",
		change: [2]string{`, "192.0.2.2"`, ""},
	},
	{
		name: "routeros_ip_dns_record",
		config: `
resource "routeros_ip_dns_record" "test" {
  name            = "upgrade.example"
  type            = "A"
  address         = "192.0.2.1"
  address_list    = ""
  comment         = ""
  disabled        = false
  match_subdomain = false
  ttl             = "480"
}
`,
		importOf: "routeros_ip_dns_record.test", importID: "name=upgrade.example",
		change: [2]string{"192.0.2.1", "192.0.2.2"},
	},
	{
		name: "routeros_ip_dns_record",
		config: `
resource "routeros_ip_dns_record" "srv" {
  name         = "upgrade-srv.example"
  type         = "SRV"
  srv_port     = 8080
  srv_priority = 0
  srv_target   = "target.example"
  srv_weight   = "0"
}
`,
		importOf: "routeros_ip_dns_record.srv", importID: "name=upgrade-srv.example",
		change: [2]string{"8080", "8081"},
	},
	{
		name: "routeros_ip_dns_record",
		config: `
resource "routeros_ip_dns_record" "mx" {
  name        = "upgrade-mx.example"
  type        = "MX"
  mx_exchange = "mail.example"
}
`,
		importOf: "routeros_ip_dns_record.mx", importID: "name=upgrade-mx.example",
	},
	{
		name: "routeros_ip_nat_pmp",
		config: `
resource "routeros_ip_nat_pmp" "test" {
  enabled = false
}
`,
		importOf: "routeros_ip_nat_pmp.test", importID: ".",
		change: [2]string{"false", "true"},
	},
	{
		name: "routeros_ip_nat_pmp_interfaces",
		config: `
resource "routeros_ip_nat_pmp_interfaces" "test" {
  interface = "bridge"
  type      = "external"
  forced_ip = "0.0.0.0"
  disabled  = false
}
`,
		importOf: "routeros_ip_nat_pmp_interfaces.test", importID: "interface=bridge",
		change: [2]string{`"external"`, `"internal"`},
	},
	{
		name: "routeros_ip_pool",
		config: `
resource "routeros_ip_pool" "test" {
  name    = "pool-upgrade"
  ranges  = ["192.0.2.10-192.0.2.20", "192.0.2.30"]
  comment = ""
}
`,
		importOf: "routeros_ip_pool.test", importID: "name=pool-upgrade",
		change: [2]string{`, "192.0.2.30"`, ""},
	},
	{
		name: "routeros_ip_tftp",
		config: `
resource "routeros_ip_tftp" "test" {
  req_filename   = "file.txt"
  real_filename  = "/file.txt"
  ip_addresses   = ["192.0.2.0/24"]
  allow          = true
  allow_rollover = false
  read_only      = true
  disabled       = false
}
`,
		importOf: "routeros_ip_tftp.test", importID: "req_filename=file.txt",
		change: [2]string{"read_only      = true", "read_only      = false"},
	},
	{
		name: "routeros_ip_tftp",
		config: `
resource "routeros_ip_tftp" "minimal" {
  req_filename = "minimal.txt"
}
`,
		importOf: "routeros_ip_tftp.minimal", importID: "req_filename=minimal.txt",
	},
	{
		name: "routeros_ip_tftp_settings",
		config: `
resource "routeros_ip_tftp_settings" "test" {
  max_block_size = 4096
}
`,
		importOf: "routeros_ip_tftp_settings.test", importID: ".",
		change: [2]string{"4096", "8192"},
	},
	{
		name: "routeros_ip_upnp",
		config: `
resource "routeros_ip_upnp" "test" {
  enabled                          = false
  allow_disable_external_interface = false
  show_dummy_rule                  = true
}
`,
		importOf: "routeros_ip_upnp.test", importID: ".",
		change: [2]string{"show_dummy_rule                  = true", "show_dummy_rule                  = false"},
	},
	{
		name: "routeros_ip_upnp_interfaces",
		config: `
resource "routeros_ip_upnp_interfaces" "test" {
  interface = "bridge"
  type      = "external"
  forced_ip = "0.0.0.0"
  disabled  = false
}
`,
		importOf: "routeros_ip_upnp_interfaces.test", importID: "interface=bridge",
		change: [2]string{`"external"`, `"internal"`},
	},
	{
		name: "routeros_ip_vrf",
		config: `
resource "routeros_ip_vrf" "test" {
  name       = "vrf-upgrade"
  interfaces = ["ether3", "ether4"]
  comment    = ""
  disabled   = false
}
`,
		importOf: "routeros_ip_vrf.test", importID: "name=vrf-upgrade",
		change: [2]string{`, "ether4"`, ""},
	},

	{
		name: "routeros_ip_firewall_addr_list",
		config: `
resource "routeros_ip_firewall_addr_list" "test" {
  list     = "upgrade"
  address  = "192.0.2.0-192.0.2.255"
  comment  = ""
  disabled = false
}
`,
		importOf: "routeros_ip_firewall_addr_list.test", importID: "list=upgrade",
		change: [2]string{`comment  = ""`, `timeout  = "1h"`},
	},
	{
		name: "routeros_ip_firewall_addr_list",
		config: `
resource "routeros_ip_firewall_addr_list" "timeout" {
  list    = "upgrade-timeout"
  address = "192.0.2.1"
  timeout = "1h"
}
`,
		change: [2]string{`"1h"`, `"30m"`},
	},
	{
		name: "routeros_ip_firewall_connection_tracking",
		config: `
resource "routeros_ip_firewall_connection_tracking" "test" {
  enabled              = "auto"
  generic_timeout      = "3m"
  udp_timeout          = "20s"
  loose_tcp_tracking   = "true"
  liberal_tcp_tracking = false
}
`,
		importOf: "routeros_ip_firewall_connection_tracking.test", importID: ".",
		change: [2]string{`"3m"`, `"4m"`},
	},
	{
		name: "routeros_ip_firewall_filter",
		config: `
resource "routeros_ip_firewall_filter" "test" {
  chain            = "forward"
  action           = "accept"
  src_address      = "192.0.2.1"
  dst_address      = "198.51.100.0/24"
  dst_port         = "443"
  protocol         = "tcp"
  connection_state = "established,related"
  comment          = "filter-upgrade"
  disabled         = false
  log              = false
  log_prefix       = ""
}
`,
		importOf: "routeros_ip_firewall_filter.test", importID: "comment=filter-upgrade",
		change: [2]string{`"443"`, `"8443"`},
	},
	{
		name: "routeros_ip_firewall_filter",
		config: `
resource "routeros_ip_firewall_filter" "list" {
  chain                = "forward"
  action               = "add-dst-to-address-list"
  address_list         = "upgrade-hosts"
  address_list_timeout = "00:00:10"
  src_address_list     = "!upgrade"
  comment              = ""
}
`,
		change: [2]string{`"00:00:10"`, `"20s"`},
	},
	{
		name: "routeros_ip_firewall_filter",
		config: `
resource "routeros_ip_firewall_filter" "ordered" {
  chain         = "forward"
  action        = "passthrough"
  comment       = "filter-upgrade-order"
  place_before  = routeros_ip_firewall_filter.anchor.id
  enforce_order = true
}

resource "routeros_ip_firewall_filter" "anchor" {
  chain  = "forward"
  action = "passthrough"
}
`,
		change: [2]string{`"filter-upgrade-order"`, `"changed"`},
	},
	{
		name: "routeros_ip_firewall_layer7_protocol",
		config: `
resource "routeros_ip_firewall_layer7_protocol" "test" {
  name   = "layer7-upgrade"
  regexp = "rdpdr.*cliprdr.*rdpsnd"
}
`,
		importOf: "routeros_ip_firewall_layer7_protocol.test", importID: "name=layer7-upgrade",
		change: [2]string{"cliprdr.*", ""},
	},
	{
		name: "routeros_ip_firewall_mangle",
		config: `
resource "routeros_ip_firewall_mangle" "test" {
  chain               = "prerouting"
  action              = "mark-connection"
  new_connection_mark = "upgrade"
  passthrough         = false
  src_address         = "192.0.2.1"
  comment             = "mangle-upgrade"
  disabled            = false
  log                 = false
  log_prefix          = ""
}
`,
		importOf: "routeros_ip_firewall_mangle.test", importID: "comment=mangle-upgrade",
		change:        [2]string{"passthrough         = false", "passthrough         = true"},
		importUpdates: []string{"address_list_timeout"}, // its default, which the router does not have for this action
	},
	{
		name: "routeros_ip_firewall_mangle",
		config: `
resource "routeros_ip_firewall_mangle" "ttl" {
  chain       = "forward"
  action      = "change-ttl"
  new_ttl     = "increment:1"
  src_address = "192.0.2.1"
  comment     = ""
}
`,
		change: [2]string{"increment:1", "set:64"},
	},
	{
		name: "routeros_ip_firewall_nat",
		config: `
resource "routeros_ip_firewall_nat" "test" {
  chain              = "srcnat"
  action             = "masquerade"
  src_address        = "192.0.2.1"
  out_interface_list = "!list"
  comment            = "nat-upgrade"
  disabled           = false
  log                = false
  log_prefix         = ""
}
`,
		importOf: "routeros_ip_firewall_nat.test", importID: "comment=nat-upgrade",
		change: [2]string{`"192.0.2.1"`, `"192.0.2.2/32"`},
	},
	{
		name: "routeros_ip_firewall_nat",
		config: `
resource "routeros_ip_firewall_nat" "dst" {
  chain        = "dstnat"
  action       = "dst-nat"
  dst_address  = "192.0.2.1"
  protocol     = "tcp"
  dst_port     = "8080"
  to_addresses = "198.51.100.1"
  to_ports     = "80"
  comment      = ""
}
`,
		change: [2]string{`to_ports     = "80"`, ""},
	},
	{
		name: "routeros_ip_firewall_raw",
		config: `
resource "routeros_ip_firewall_raw" "test" {
  chain       = "prerouting"
  action      = "accept"
  src_address = "192.0.2.1"
  dst_port    = "443"
  protocol    = "tcp"
  comment     = "raw-upgrade"
  disabled    = false
  log         = false
  log_prefix  = ""
}
`,
		importOf: "routeros_ip_firewall_raw.test", importID: "comment=raw-upgrade",
		change: [2]string{`"443"`, `"8443"`},
	},
	{
		name: "routeros_ip_hotspot",
		config: `
resource "routeros_ip_hotspot" "test" {
  name         = "hotspot-upgrade"
  interface    = "ether3"
  address_pool = "none"
  disabled     = true
  idle_timeout = "300"
}
`,
		importOf: "routeros_ip_hotspot.test", importID: "name=hotspot-upgrade",
		change:        [2]string{`"300"`, `"10m"`},
		importUpdates: []string{"address_pool"}, // the router has no value for none
	},
	{
		name: "routeros_ip_hotspot",
		config: `
resource "routeros_ip_hotspot" "minimal" {
  name      = "hotspot-upgrade-min"
  interface = "ether3"
}
`,
		importOf: "routeros_ip_hotspot.minimal", importID: "name=hotspot-upgrade-min",
	},
	{
		name: "routeros_ip_hotspot_ip_binding",
		config: `
resource "routeros_ip_hotspot_ip_binding" "test" {
  address     = "192.0.2.1"
  mac_address = "00:00:00:00:01:10"
  to_address  = "192.0.2.2"
  comment     = ""
  disabled    = false
}
`,
		importOf: "routeros_ip_hotspot_ip_binding.test", importID: "mac_address=00:00:00:00:01:10",
		change: [2]string{"192.0.2.2", "192.0.2.3"},
	},
	{
		name: "routeros_ip_hotspot_profile",
		config: `
resource "routeros_ip_hotspot_profile" "test" {
  name                         = "profile-upgrade"
  login_by                     = ["mac", "https", "trial"]
  dns_name                     = ""
  use_radius                   = false
  split_user_domain            = false
  trial_uptime_limit           = "1800"
  mac_auth_password            = "12345678"
  mac_auth_password_wo_version = 1
}
`,
		change: [2]string{`, "trial"`, ""},
	},
	{
		name: "routeros_ip_hotspot_profile",
		config: `
resource "routeros_ip_hotspot_profile" "minimal" {
  name = "profile-upgrade-min"
}
`,
		importOf: "routeros_ip_hotspot_profile.minimal", importID: "name=profile-upgrade-min",
	},
	{
		name: "routeros_ip_hotspot_service_port",
		config: `
resource "routeros_ip_hotspot_service_port" "test" {
  name     = "ftp"
  disabled = false
}
`,
		importOf: "routeros_ip_hotspot_service_port.test", importID: "name=ftp",
		change:        [2]string{"false", "true"},
		importUpdates: []string{"name"}, // an import does not read it
	},
	{
		name: "routeros_ip_hotspot_user",
		config: `
resource "routeros_ip_hotspot_user" "test" {
  name                = "user-upgrade"
  password            = "12345678"
  password_wo_version = 1
  comment             = ""
  disabled            = false
  email               = ""
  limit_bytes_in      = 0
  limit_uptime        = "3600"
  routes              = ""
}
`,
		change: [2]string{`"3600"`, `"2h"`},
	},
	{
		name: "routeros_ip_hotspot_user",
		config: `
resource "routeros_ip_hotspot_user" "minimal" {
  name = "user-upgrade-min"
}
`,
		importOf: "routeros_ip_hotspot_user.minimal", importID: "name=user-upgrade-min",
	},
	{
		name: "routeros_ip_hotspot_user_profile",
		config: `
resource "routeros_ip_hotspot_user_profile" "test" {
  name               = "user-profile-upgrade"
  add_mac_cookie     = true
  address_list       = ""
  advertise          = false
  idle_timeout       = "none"
  keepalive_timeout  = "120"
  mac_cookie_timeout = "3d"
  shared_users       = "3"
  transparent_proxy  = false
}
`,
		importOf: "routeros_ip_hotspot_user_profile.test", importID: "name=user-profile-upgrade",
		change: [2]string{`"3"`, `"unlimited"`},
	},
	{
		name: "routeros_ip_hotspot_user_profile",
		config: `
resource "routeros_ip_hotspot_user_profile" "minimal" {
  name           = "user-profile-upgrade-min"
  add_mac_cookie = true
}
`,
		importOf: "routeros_ip_hotspot_user_profile.minimal", importID: "name=user-profile-upgrade-min",
	},
	{
		name: "routeros_ip_hotspot_walled_garden",
		config: `
resource "routeros_ip_hotspot_walled_garden" "test" {
  action   = "deny"
  dst_host = "upgrade.example"
  dst_port = "!443"
  comment  = ""
  disabled = false
}
`,
		importOf: "routeros_ip_hotspot_walled_garden.test", importID: "dst_host=upgrade.example",
		change: [2]string{`"!443"`, `"443"`},
	},
	{
		name: "routeros_ip_hotspot_walled_garden_ip",
		config: `
resource "routeros_ip_hotspot_walled_garden_ip" "test" {
  action           = "reject"
  dst_address      = "!192.0.2.1"
  dst_address_list = "upgrade"
  dst_port         = "0-65535"
  protocol         = "tcp"
  comment          = ""
  disabled         = false
}
`,
		importOf: "routeros_ip_hotspot_walled_garden_ip.test", importID: "dst_address_list=upgrade",
		change: [2]string{`"reject"`, `"drop"`},
	},
	{
		name: "routeros_ip_neighbor_discovery_settings",
		config: `
resource "routeros_ip_neighbor_discovery_settings" "test" {
  discover_interface_list  = "static"
  lldp_med_net_policy_vlan = "1"
  mode                     = "rx-only"
  protocol                 = ["cdp", "lldp"]
}
`,
		importOf: "routeros_ip_neighbor_discovery_settings.test", importID: ".",
		change: [2]string{`"cdp", `, ""},
	},
	{
		name: "routeros_ip_settings",
		config: `
resource "routeros_ip_settings" "test" {
  accept_redirects    = false
  accept_source_route = false
  arp_timeout         = "30"
  icmp_rate_limit     = 10
  rp_filter           = "no"
  send_redirects      = true
}
`,
		importOf: "routeros_ip_settings.test", importID: ".",
		change: [2]string{`"30"`, `"40s"`},
	},
	{
		name: "routeros_ip_traffic_flow",
		config: `
resource "routeros_ip_traffic_flow" "test" {
  enabled             = false
  active_flow_timeout = "1800"
  packet_sampling     = false
  sampling_interval   = 0
  sampling_space      = 0
}
`,
		importOf: "routeros_ip_traffic_flow.test", importID: ".",
		change: [2]string{"sampling_space      = 0", "sampling_space      = 1111"},
	},
	{
		name: "routeros_ip_traffic_flow_ipfix",
		config: `
resource "routeros_ip_traffic_flow_ipfix" "test" {
  nat_events = false
  dst_port   = true
}
`,
		importOf: "routeros_ip_traffic_flow_ipfix.test", importID: ".",
		change: [2]string{"false", "true"},
	},
	{
		name: "routeros_ip_traffic_flow_target",
		config: `
resource "routeros_ip_traffic_flow_target" "test" {
  dst_address         = "192.0.2.1"
  port                = 2055
  version             = "9"
  v9_template_timeout = "1800"
  disabled            = false
}
`,
		importOf: "routeros_ip_traffic_flow_target.test", importID: "dst_address=192.0.2.1",
		change: [2]string{"2055", "2056"},
	},

	{
		name: "routeros_ip_address",
		config: `
resource "routeros_ip_address" "test" {
  interface = "bridge"
  address   = "172.16.255.1/24"
  comment   = ""
  disabled  = false
}
`,
		importOf: "routeros_ip_address.test", importID: "address=172.16.255.1/24",
		change: [2]string{`comment   = ""`, `comment   = "changed"`},
	},
	{
		name: "routeros_ip_address",
		config: `
resource "routeros_ip_address" "moved" {
  interface = "bridge"
  address   = "172.16.254.1/24"
}
`,
		change: [2]string{`"bridge"`, `"ether4"`},
	},
	{
		name: "routeros_ip_address",
		config: `
resource "routeros_ip_address" "renumbered" {
  interface = "bridge"
  address   = "172.16.252.1/24"
}
`,
		change: [2]string{"252.1/24", "251.1/24"},
	},
	{
		name: "routeros_ip_address",
		config: `
resource "routeros_ip_address" "point" {
  interface = "bridge"
  address   = "172.16.253.1/32"
  network   = "172.16.253.2"
}
`,
		importOf: "routeros_ip_address.point", importID: "address=172.16.253.1/32",
		change: [2]string{"253.2", "253.3"},
	},
	{
		// Over REST this shows whether the router reports other values for an address that gets enabled.
		name: "routeros_ip_address",
		config: `
resource "routeros_ip_address" "enabled" {
  interface = "bridge"
  address   = "172.16.250.1/24"
  disabled  = true
}
`,
		change: [2]string{"disabled  = true", "disabled  = false"},
	},
	{
		name: "routeros_ip_arp",
		config: `
resource "routeros_ip_arp" "test" {
  address     = "192.0.2.50"
  interface   = "bridge"
  mac_address = "00:11:22:33:44:aa"
  comment     = ""
  disabled    = false
  published   = false
}
`,
		importOf: "routeros_ip_arp.test", importID: "192.0.2.50,bridge",
		change: [2]string{"44:aa", "44:bb"},
	},
	{
		name: "routeros_ip_cloud",
		config: `
resource "routeros_ip_cloud" "test" {
  ddns_enabled         = true
  ddns_update_interval = "600"
  update_time          = "false"
}
`,
		importOf: "routeros_ip_cloud.test", importID: ".",
		change: [2]string{`"600"`, `"15m"`},
	},
	{
		name: "routeros_ip_cloud_advanced",
		config: `
resource "routeros_ip_cloud_advanced" "test" {
  use_local_address = false
}
`,
		importOf: "routeros_ip_cloud_advanced.test", importID: ".",
		change: [2]string{"false", "true"},
	},
	{
		name: "routeros_ip_route",
		config: `
resource "routeros_ip_route" "test" {
  dst_address   = "198.51.100.0/24"
  gateway       = "192.0.2.1"
  check_gateway = "ping"
  comment       = ""
  disabled      = false
  distance      = 1
}
`,
		importOf: "routeros_ip_route.test", importID: "dst_address=198.51.100.0/24",
		change: [2]string{"192.0.2.1", "bridge"},
	},
	{
		name: "routeros_ip_route",
		config: `
resource "routeros_ip_route" "minimal" {
  dst_address = "203.0.113.0/24"
  gateway     = "bridge"
}
`,
		importOf: "routeros_ip_route.minimal", importID: "dst_address=203.0.113.0/24",
		change: [2]string{`"bridge"`, `"ether4"`},
	},
	{
		// The gateway is in a connected network, so the router resolves it when the route gets enabled.
		name: "routeros_ip_route",
		config: `
resource "routeros_ip_address" "of_route" {
  interface = "bridge"
  address   = "172.16.249.1/24"
}

resource "routeros_ip_route" "enabled" {
  depends_on  = [routeros_ip_address.of_route]
  dst_address = "203.0.113.128/25"
  gateway     = "172.16.249.2"
  disabled    = true
}
`,
		change: [2]string{"disabled    = true", "disabled    = false"},
	},
	{
		// Telnet, because the tests need the API and REST.
		name: "routeros_ip_service",
		config: `
resource "routeros_ip_service" "test" {
  numbers  = "telnet"
  port     = 23
  disabled = true
  address  = ""
}
`,
		importOf: "routeros_ip_service.test", importID: "telnet",
		change:        [2]string{"= 23", "= 2323"},
		importUpdates: []string{"numbers"}, // an import sets only the name
	},
	{
		name: "routeros_ip_smb",
		config: `
resource "routeros_ip_smb" "test" {
  enabled    = "no"
  domain     = "UPGRADE"
  comment    = "upgrade"
  interfaces = ["bridge"]
}
`,
		importOf: "routeros_ip_smb.test", importID: ".",
		change: [2]string{`"UPGRADE"`, `"CHANGED"`},
	},
	{
		name: "routeros_ip_ssh_known_hosts",
		config: `
resource "routeros_ip_ssh_known_hosts" "test" {
  host    = "192.0.2.10"
  key     = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIDtqJ7zOtqQtYqOo0CpvDXNlMhV3HeJDpjrASKGLWdop"
  comment = ""
}
`,
	},
	{
		name: "routeros_ip_ssh_known_hosts",
		config: `
resource "routeros_ip_ssh_known_hosts" "commented" {
  host    = "192.0.2.11"
  key     = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIDtqJ7zOtqQtYqOo0CpvDXNlMhV3HeJDpjrASKGLWdop"
  comment = "known-host-upgrade"
}
`,
		importOf: "routeros_ip_ssh_known_hosts.commented", importID: "comment=known-host-upgrade", // host=192.0.2.11 finds nothing
	},
	{
		name: "routeros_ip_ssh_server",
		config: `
resource "routeros_ip_ssh_server" "test" {
  strong_crypto           = false
  password_authentication = "yes-if-no-key"
  forwarding_enabled      = "no"
}
`,
		importOf: "routeros_ip_ssh_server.test", importID: ".",
		change: [2]string{`"no"`, `"both"`},
	},
	{
		// No import: RouterOS 7.26 does not report the size, so v2.24.0 updates it after an import, on 7.26 only.
		name: "routeros_ip_ssh_server",
		config: `
resource "routeros_ip_ssh_server" "key" {
  host_key_size = 2048
}
`,
		change: [2]string{"2048", "1024"},
	},
	{
		name: "routeros_ip_ipsec_identity",
		config: `
resource "routeros_ip_ipsec_peer" "of_identity" {
  name    = "peer-of-identity"
  address = "192.0.2.1/32"
}

resource "routeros_ip_ipsec_identity" "test" {
  peer              = routeros_ip_ipsec_peer.of_identity.name
  auth_method       = "pre-shared-key"
  secret            = "12345678"
  secret_wo_version = 1
  certificate       = ""
  comment           = ""
  disabled          = false
  generate_policy   = "no"
}
`,
		change: [2]string{`comment           = ""`, `comment           = "changed"`},
	},
	{
		name: "routeros_ip_ipsec_identity",
		config: `
resource "routeros_ip_ipsec_peer" "of_minimal" {
  name    = "peer-of-minimal"
  address = "192.0.2.1/32"
}

resource "routeros_ip_ipsec_identity" "minimal" {
  peer = routeros_ip_ipsec_peer.of_minimal.name
}
`,
		importOf: "routeros_ip_ipsec_identity.minimal", importID: "peer=peer-of-minimal",
	},
	{
		name: "routeros_ip_ipsec_key",
		config: `
resource "routeros_ip_ipsec_key" "test" {
  name     = "key-upgrade"
  key_size = 2048
}
`,
		importOf: "routeros_ip_ipsec_key.test", importID: "name=key-upgrade",
	},
	{
		name: "routeros_ip_ipsec_mode_config",
		config: `
resource "routeros_ip_ipsec_mode_config" "test" {
  name             = "mode-config-upgrade"
  address          = "192.0.2.1"
  split_include    = ["192.0.2.0/24", "198.51.100.0/24"]
  split_dns        = []
  src_address_list = ""
  static_dns       = ""
}
`,
		importOf: "routeros_ip_ipsec_mode_config.test", importID: "name=mode-config-upgrade",
		change: [2]string{`, "198.51.100.0/24"`, ""},
	},
	{
		name: "routeros_ip_ipsec_mode_config",
		config: `
resource "routeros_ip_ipsec_mode_config" "minimal" {
  name      = "mode-config-upgrade-min"
  responder = false
}
`,
		importOf: "routeros_ip_ipsec_mode_config.minimal", importID: "name=mode-config-upgrade-min",
	},
	{
		name: "routeros_ip_ipsec_peer",
		config: `
resource "routeros_ip_ipsec_peer" "test" {
  name          = "peer-upgrade"
  address       = "192.0.2.1/32"
  exchange_mode = "ike2"
  comment       = ""
  disabled      = false
  passive       = false
}
`,
		importOf: "routeros_ip_ipsec_peer.test", importID: "name=peer-upgrade",
		change: [2]string{"passive       = false", "passive       = true"},
	},
	{
		name: "routeros_ip_ipsec_peer",
		config: `
resource "routeros_ip_ipsec_peer" "minimal" {
  name = "peer-upgrade-min"
}
`,
		importOf: "routeros_ip_ipsec_peer.minimal", importID: "name=peer-upgrade-min",
	},
	{
		name: "routeros_ip_ipsec_peer",
		config: `
resource "routeros_ip_ipsec_peer" "enabled" {
  name     = "peer-upgrade-enabled"
  address  = "192.0.2.3/32"
  disabled = true
}
`,
		change: [2]string{"disabled = true", "disabled = false"},
	},
	{
		name: "routeros_ip_ipsec_policy",
		config: `
resource "routeros_ip_ipsec_policy" "test" {
  src_address = "192.0.2.0/24"
  dst_address = "198.51.100.0/24"
  group       = "default"
  proposal    = "default"
  template    = true
  comment     = ""
  disabled    = false
}
`,
		importOf: "routeros_ip_ipsec_policy.test", importID: "dst_address=198.51.100.0/24",
		change: [2]string{"198.51.100.0", "203.0.113.0"},
	},
	{
		name: "routeros_ip_ipsec_policy_group",
		config: `
resource "routeros_ip_ipsec_policy_group" "test" {
  name    = "group-upgrade"
  comment = ""
}
`,
		importOf: "routeros_ip_ipsec_policy_group.test", importID: "name=group-upgrade",
		change: [2]string{`comment = ""`, `comment = "changed"`},
	},
	{
		name: "routeros_ip_ipsec_profile",
		config: `
resource "routeros_ip_ipsec_profile" "test" {
  name           = "profile-upgrade"
  hash_algorithm = "sha256"
  enc_algorithm  = ["aes-192", "aes-256"]
  dh_group       = ["ecp384", "ecp521"]
  dpd_interval   = "120"
  lifebytes      = 0
  nat_traversal  = false
}
`,
		importOf: "routeros_ip_ipsec_profile.test", importID: "name=profile-upgrade",
		change: [2]string{`"aes-192", `, ""},
	},
	{
		name: "routeros_ip_ipsec_profile",
		config: `
resource "routeros_ip_ipsec_profile" "minimal" {
  name = "profile-upgrade-min"
}
`,
		importOf: "routeros_ip_ipsec_profile.minimal", importID: "name=profile-upgrade-min",
	},
	{
		name: "routeros_ip_ipsec_proposal",
		config: `
resource "routeros_ip_ipsec_proposal" "test" {
  name            = "proposal-upgrade"
  auth_algorithms = ["sha256", "sha512"]
  lifetime        = "2700"
  pfs_group       = "none"
  comment         = ""
  disabled        = false
}
`,
		importOf: "routeros_ip_ipsec_proposal.test", importID: "name=proposal-upgrade",
		change: [2]string{`, "sha512"`, ""},
	},
	{
		name: "routeros_ip_ipsec_proposal",
		config: `
resource "routeros_ip_ipsec_proposal" "minimal" {
  name = "proposal-upgrade-min"
}
`,
		importOf: "routeros_ip_ipsec_proposal.minimal", importID: "name=proposal-upgrade-min",
	},
	{
		name: "routeros_ip_ipsec_settings",
		config: `
resource "routeros_ip_ipsec_settings" "test" {
  accounting       = false
  interim_update   = "60"
  xauth_use_radius = false
}
`,
		importOf: "routeros_ip_ipsec_settings.test", importID: ".",
		change: [2]string{`"60"`, `"2m"`},
	},
}

func TestAccUpgradeIP(t *testing.T) { testUpgrades(t, ipUpgrades) }

func TestLaneIPIsCovered(t *testing.T) {
	testLaneIsCovered(t, frameworkLaneIP, ipUpgrades, map[string]string{
		"routeros_ip_cloud_back_to_home_file_settings_remove_certificate": "a virtual router has no certificate to remove, and refuses the command",
		"routeros_ip_cloud_back_to_home_user":                             "a virtual router does not have the menu: \"no such command prefix\"",
		"routeros_ip_dns import":                                          "the resource has no import",
		"routeros_ip_ipsec_key change":                                    "v2.24.0 and the new code send key_size with a new name, which RouterOS refuses; a new size replaces the key",
		"routeros_ip_ssh_known_hosts change":                              "RouterOS cannot change an entry, so every change replaces it",
	})
}

// These arguments are not configured, and the router changes them with another one. SDKv2 has the old value after an update
// over the API.
func TestIPValuesOfTheRouterFollowTheUpdate(t *testing.T) {
	type arguments = map[string]cty.Value
	text := cty.StringVal
	for _, tc := range []struct {
		name, attribute, property string
		before, after             arguments
		old, new                  string // of the router
	}{
		{
			"routeros_ip_dhcp_client_option", "raw_value", "raw-value",
			arguments{"name": text("a"), "code": cty.NumberIntVal(60)},
			arguments{"name": text("a"), "code": cty.NumberIntVal(60), "value": text("s'a'")}, "", "61",
		},
		{
			"routeros_ip_dhcp_server_lease", "status", "status",
			arguments{"address": text("192.0.2.9"), "mac_address": text("00:00:5E:00:53:01")},
			arguments{"address": text("192.0.2.9"), "mac_address": text("00:00:5E:00:53:02")}, "bound", "waiting",
		},
		{
			"routeros_ip_firewall_filter", "invalid", "invalid",
			arguments{"chain": text("forward"), "action": text("accept"), "in_interface": text("a")},
			arguments{"chain": text("forward"), "action": text("accept"), "in_interface": text("b")}, "true", "false",
		},
		{
			"routeros_ip_firewall_nat", "invalid", "invalid",
			arguments{"chain": text("srcnat"), "action": text("accept"), "in_interface": text("a")},
			arguments{"chain": text("srcnat"), "action": text("accept"), "in_interface": text("b")}, "true", "false",
		},
		{
			"routeros_ip_firewall_raw", "invalid", "invalid",
			arguments{"chain": text("prerouting"), "action": text("accept"), "in_interface": text("a")},
			arguments{"chain": text("prerouting"), "action": text("accept"), "in_interface": text("b")}, "true", "false",
		},
		{
			"routeros_ip_hotspot_walled_garden_ip", "invalid", "invalid",
			arguments{"action": text("accept"), "server": text("a")},
			arguments{"action": text("accept"), "server": text("b")}, "true", "false",
		},
		{
			"routeros_ip_firewall_mangle", "passthrough", "passthrough",
			arguments{"chain": text("forward"), "action": text("accept")},
			arguments{"chain": text("forward"), "action": text("mark-connection"), "new_connection_mark": text("a")}, "", "true",
		},
		{
			"routeros_ip_arp", "status", "status",
			arguments{"address": text("192.0.2.9"), "interface": text("a"), "mac_address": text("00:00:5E:00:53:01")},
			arguments{"address": text("192.0.2.9"), "interface": text("b"), "mac_address": text("00:00:5E:00:53:01")}, "failed", "permanent",
		},
		{
			"routeros_ip_cloud", "status", "status",
			arguments{"ddns_enabled": text("auto")},
			arguments{"ddns_enabled": text("yes")}, "", "updating...",
		},
		{
			"routeros_ip_ssh_server", "host_key_fingerprint", "host-key-fingerprint",
			arguments{"host_key_type": text("rsa")},
			arguments{"host_key_type": text("ed25519")}, "SHA256:a", "SHA256:b",
		},
		{
			"routeros_ip_route", "ecmp", "ecmp",
			arguments{"gateway": text("192.0.2.1"), "distance": cty.NumberIntVal(2)},
			arguments{"gateway": text("192.0.2.1"), "distance": cty.NumberIntVal(1)}, "false", "true",
		},
		{
			"routeros_ip_route", "immediate_gw", "immediate-gw",
			arguments{"gateway": text("192.0.2.1"), "disabled": cty.True},
			arguments{"gateway": text("192.0.2.1"), "disabled": cty.False}, "", "192.0.2.1%bridge",
		},
		{
			"routeros_ip_route", "hw_offloaded", "hw-offloaded",
			arguments{"gateway": text("192.0.2.1")},
			arguments{"gateway": text("192.0.2.1"), "suppress_hw_offload": cty.True}, "true", "false",
		},
		{
			"routeros_ip_address", "network", "network",
			arguments{"interface": text("bridge"), "address": text("192.0.2.1/24")},
			arguments{"interface": text("bridge"), "address": text("198.51.100.1/24")}, "192.0.2.0", "198.51.100.0",
		},
	} {
		for _, c := range []struct {
			transport string
			framework bool
		}{{"REST", false}, {"REST", true}, {"API", true}} {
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
