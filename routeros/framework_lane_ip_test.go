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
}

func TestAccUpgradeIP(t *testing.T) { testUpgrades(t, ipUpgrades) }

func TestLaneIPIsCovered(t *testing.T) {
	testLaneIsCovered(t, frameworkLaneIP, ipUpgrades, map[string]string{
		"routeros_ip_dns import": "the resource has no import",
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
