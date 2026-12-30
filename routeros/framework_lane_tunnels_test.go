package routeros

import (
	"testing"

	"github.com/hashicorp/go-cty/cty"
)

var tunnelsUpgrades = []upgradeCase{
	{
		name: "routeros_interface_6to4",
		config: `
resource "routeros_interface_6to4" "test" {
  name           = "6to4-upgrade"
  local_address  = "192.0.2.1"
  remote_address = "192.0.2.2"
  keepalive      = "10,10"
  mtu            = "1400"
  comment        = ""
  disabled       = false
}
`,
		importOf: "routeros_interface_6to4.test", importID: "name=6to4-upgrade",
		change: [2]string{`"1400"`, `"1412"`},
	},
	{
		name: "routeros_interface_bonding",
		config: `
resource "routeros_interface_bonding" "test" {
  name               = "bonding-upgrade"
  slaves             = ["ether3", "ether4"]
  forced_mac_address = "02:00:00:00:09:01"
  arp_ip_targets     = ""
  comment            = ""
  disabled           = false
  min_links          = 0
  up_delay           = "0"
}
`,
		importOf: "routeros_interface_bonding.test", importID: "name=bonding-upgrade",
		change: [2]string{"02:00:00:00:09:01", "02:00:00:00:09:02"},
	},
	{
		name: "routeros_interface_detect_internet",
		config: `
resource "routeros_interface_detect_internet" "test" {
  detect_interface_list   = "none"
  internet_interface_list = "none"
  lan_interface_list      = "static"
  wan_interface_list      = "none"
}
`,
		importOf: "routeros_interface_detect_internet.test", importID: ".",
		change: [2]string{`"static"`, `"dynamic"`},
	},
	{
		name: "routeros_interface_dot1x_client",
		config: `
resource "routeros_interface_dot1x_client" "test" {
  interface           = "ether4"
  identity            = "upgrade"
  anon_identity       = ""
  eap_methods         = ["eap-peap", "eap-mschapv2"]
  password            = "tf-upgrade"
  password_wo_version = 1
  comment             = ""
  disabled            = false
}
`,
		importOf: "routeros_interface_dot1x_client.test", importID: "interface=ether4",
		change:        [2]string{`"upgrade"`, `"changed"`},
		importUpdates: []string{"comment", "password_wo_version"},
	},
	{
		name: "routeros_interface_dot1x_server",
		config: `
resource "routeros_interface_dot1x_server" "test" {
  interface      = "ether4"
  auth_types     = ["dot1x", "mac-auth"]
  interim_update = "0s"
  reauth_timeout = "1h"
  comment        = ""
  disabled       = false
}
`,
		importOf: "routeros_interface_dot1x_server.test", importID: "interface=ether4",
		change: [2]string{`"1h"`, `"2h"`},
	},
	{
		name: "routeros_interface_eoip",
		config: `
resource "routeros_interface_eoip" "test" {
  name            = "eoip-upgrade"
  local_address   = "192.0.2.1"
  remote_address  = "192.0.2.2"
  tunnel_id       = 901
  mtu             = "1400"
  allow_fast_path = false
  ipsec_secret    = "tf-upgrade"
  keepalive       = "10s,10"
  comment         = ""
  disabled        = false
}
`,
		importOf: "routeros_interface_eoip.test", importID: "name=eoip-upgrade",
		change: [2]string{`"1400"`, `"1412"`},
	},
	{
		name: "routeros_interface_eoip",
		config: `
resource "routeros_interface_eoip" "minimal" {
  name           = "eoip-upgrade-min"
  remote_address = "192.0.2.3"
  loop_protect   = "off"
}
`,
		importOf: "routeros_interface_eoip.minimal", importID: "name=eoip-upgrade-min",
		change: [2]string{`"off"`, `"on"`},
	},
	{
		name: "routeros_interface_eoipv6",
		config: `
resource "routeros_interface_eoipv6" "test" {
  name           = "eoipv6-upgrade"
  local_address  = "2001:db8::1"
  remote_address = "2001:db8::2"
  tunnel_id      = 901
  mtu            = "1400"
  arp_accept     = false
  comment        = ""
  disabled       = false
}
`,
		importOf: "routeros_interface_eoipv6.test", importID: "name=eoipv6-upgrade",
		change: [2]string{`"1400"`, `"1412"`},
	},
	{
		name: "routeros_interface_gre",
		config: `
resource "routeros_interface_gre" "test" {
  name            = "gre-upgrade"
  local_address   = "192.0.2.1"
  remote_address  = "192.0.2.2"
  mtu             = "1400"
  allow_fast_path = false
  ipsec_secret    = "tf-upgrade"
  keepalive       = "10s,10"
  comment         = ""
  disabled        = false
}
`,
		importOf: "routeros_interface_gre.test", importID: "name=gre-upgrade",
		change: [2]string{`"1400"`, `"1412"`},
	},
	{
		name: "routeros_interface_gre",
		config: `
resource "routeros_interface_gre" "minimal" {
  name           = "gre-upgrade-min"
  remote_address = "192.0.2.3"
}
`,
		importOf: "routeros_interface_gre.minimal", importID: "name=gre-upgrade-min",
	},
	{
		name: "routeros_interface_gre6",
		config: `
resource "routeros_interface_gre6" "test" {
  name           = "gre6-upgrade"
  local_address  = "2001:db8::1"
  remote_address = "2001:db8::2"
  mtu            = "1400"
  comment        = ""
  disabled       = false
}
`,
		importOf: "routeros_interface_gre6.test", importID: "name=gre6-upgrade",
		change:        [2]string{`"1400"`, `"1412"`},
		importUpdates: []string{"comment", "dscp"}, // the router does not print the default of dscp
	},
	{
		name: "routeros_interface_ipip",
		config: `
resource "routeros_interface_ipip" "test" {
  name           = "ipip-upgrade"
  local_address  = "192.0.2.1"
  remote_address = "192.0.2.2"
  mtu            = "1400"
  comment        = ""
  disabled       = false
}
`,
		importOf: "routeros_interface_ipip.test", importID: "name=ipip-upgrade",
		change: [2]string{`"1400"`, `"1412"`},
	},
	{
		name: "routeros_interface_macvlan",
		config: `
resource "routeros_interface_macvlan" "test" {
  name         = "macvlan-upgrade"
  interface    = "ether1"
  mode         = "private"
  mtu          = "1400"
  loop_protect = "off"
  comment      = ""
  disabled     = false
}
`,
		importOf: "routeros_interface_macvlan.test", importID: "name=macvlan-upgrade",
		change: [2]string{`"1400"`, `"1412"`},
	},
	{
		name: "routeros_interface_pppoe_client",
		config: `
resource "routeros_interface_pppoe_client" "test" {
  name                = "pppoe-upgrade"
  interface           = "ether4"
  user                = "upgrade"
  password            = "tf-upgrade"
  password_wo_version = 1
  service_name        = ""
  comment             = ""
  disabled            = false
}
`,
		importOf: "routeros_interface_pppoe_client.test", importID: "name=pppoe-upgrade",
		change:        [2]string{`"upgrade"`, `"changed"`},
		importUpdates: []string{"comment", "default_route_distance", "password_wo_version"},
	},
	{
		name: "routeros_interface_pppoe_server",
		config: `
resource "routeros_interface_pppoe_server" "test" {
  name     = "pppoe-in-upgrade"
  user     = ""
  service  = ""
  comment  = ""
  disabled = false
}
`,
		importOf: "routeros_interface_pppoe_server.test", importID: "name=pppoe-in-upgrade",
		change: [2]string{`user     = ""`, `user     = "changed"`},
	},
	{
		name: "routeros_interface_vrrp",
		config: `
resource "routeros_interface_vrrp" "test" {
  name                = "vrrp-upgrade"
  interface           = "ether4"
  vrid                = 91
  version             = 2
  authentication      = "simple"
  password            = "tf-vrrp"
  password_wo_version = 1
  on_master           = ""
  comment             = ""
  disabled            = false
}
`,
		importOf: "routeros_interface_vrrp.test", importID: "name=vrrp-upgrade",
		change:        [2]string{"= 91", "= 92"},
		importUpdates: []string{"comment", "password_wo_version"},
	},
	{
		name: "routeros_interface_vxlan",
		config: `
resource "routeros_interface_vxlan" "test" {
  name          = "vxlan-upgrade"
  vni           = 901
  port          = 8472
  mtu           = "1400"
  dont_fragment = "disabled"
  comment       = ""
  disabled      = false
}
`,
		importOf: "routeros_interface_vxlan.test", importID: "name=vxlan-upgrade",
		change: [2]string{`"1400"`, `"1412"`},
	},
	{
		name: "routeros_interface_vxlan_vteps",
		config: `
resource "routeros_interface_vxlan" "vteps" {
  name = "vxlan-vteps-upgrade"
  vni  = 902
}

resource "routeros_interface_vxlan_vteps" "test" {
  interface = routeros_interface_vxlan.vteps.name
  remote_ip = "192.0.2.10"
  comment   = ""
}
`,
		importOf: "routeros_interface_vxlan_vteps.test", importID: "remote_ip=192.0.2.10",
		change: [2]string{`"192.0.2.10"`, `"192.0.2.11"`},
	},
	{
		name: "routeros_interface_xfrm",
		config: `
resource "routeros_interface_xfrm" "test" {
  name     = "xfrm-upgrade"
  mtu      = 1400
  comment  = ""
  disabled = true
}
`,
		importOf: "routeros_interface_xfrm.test", importID: "name=xfrm-upgrade",
		change: [2]string{"= 1400", "= 1412"},
	},
	{
		name: "routeros_ppp_aaa",
		config: `
resource "routeros_ppp_aaa" "test" {
  accounting     = true
  use_radius     = false
  interim_update = "60s"
}
`,
		importOf: "routeros_ppp_aaa.test", importID: ".",
		change: [2]string{`"60s"`, `"0s"`},
	},
	{
		name: "routeros_ppp_profile",
		config: `
resource "routeros_ppp_profile" "test" {
  name            = "profile-upgrade"
  local_address   = "192.0.2.1"
  remote_address  = "192.0.2.2"
  dns_server      = ["192.0.2.53", "192.0.2.54"]
  rate_limit      = "10M/200k"
  session_timeout = "1h"
  use_encryption  = "required"
  bridge_learning = "default"
  on_up           = ""
  comment         = ""
}
`,
		importOf: "routeros_ppp_profile.test", importID: "name=profile-upgrade",
		change: [2]string{`"192.0.2.53", `, ""},
	},
}

func TestAccUpgradeTunnels(t *testing.T) { testUpgrades(t, tunnelsUpgrades) }

func TestLaneTunnelsIsCovered(t *testing.T) {
	testLaneIsCovered(t, frameworkLaneTunnels, tunnelsUpgrades, map[string]string{
		"routeros_interface_veth": "a CHR has no menu /interface/veth",
	})
}

// Read-only values that follow an argument. The plan must not promise the old one.
var tunnelsFollowers = []struct {
	name, argument string
	before, after  cty.Value
	follows        []string
}{
	{"routeros_interface_6to4", "mtu", cty.StringVal("1400"), cty.StringVal("1412"), []string{"actual_mtu"}},
	{"routeros_interface_bonding", "forced_mac_address", cty.StringVal("02:00:00:00:09:01"), cty.StringVal("02:00:00:00:09:02"), []string{"mac_address"}},
	{"routeros_interface_bonding", "slaves", cty.SetVal([]cty.Value{cty.StringVal("ether3")}), cty.SetVal([]cty.Value{cty.StringVal("ether4")}), []string{"mac_address"}},
	{"routeros_interface_eoip", "mtu", cty.StringVal("1400"), cty.StringVal("1412"), []string{"actual_mtu"}},
	{"routeros_interface_eoip", "loop_protect", cty.StringVal("off"), cty.StringVal("on"), []string{"loop_protect_status"}},
	{"routeros_interface_eoipv6", "mtu", cty.StringVal("1400"), cty.StringVal("1412"), []string{"actual_mtu"}},
	{"routeros_interface_eoipv6", "loop_protect", cty.StringVal("off"), cty.StringVal("on"), []string{"loop_protect_status"}},
	{"routeros_interface_gre", "mtu", cty.StringVal("1400"), cty.StringVal("1412"), []string{"actual_mtu"}},
	{"routeros_interface_gre6", "mtu", cty.StringVal("1400"), cty.StringVal("1412"), []string{"actual_mtu"}},
	{"routeros_interface_ipip", "mtu", cty.StringVal("1400"), cty.StringVal("1412"), []string{"actual_mtu"}},
	{"routeros_interface_macvlan", "interface", cty.StringVal("ether1"), cty.StringVal("ether2"), []string{"l2mtu"}},
	{"routeros_interface_vrrp", "vrid", cty.NumberIntVal(91), cty.NumberIntVal(92), []string{"mac_address"}},
	{"routeros_interface_vrrp", "version", cty.NumberIntVal(2), cty.NumberIntVal(3), []string{"mac_address"}},
	{"routeros_interface_vrrp", "v3_protocol", cty.StringVal("ipv4"), cty.StringVal("ipv6"), []string{"mac_address"}},
	{"routeros_interface_vrrp", "interface", cty.StringVal("ether1"), cty.StringVal("ether2"), []string{"mtu"}},
	{"routeros_interface_vxlan", "interface", cty.StringVal("ether1"), cty.StringVal("ether2"), []string{"l2mtu"}},
	{"routeros_interface_vxlan", "loop_protect", cty.StringVal("off"), cty.StringVal("on"), []string{"loop_protect_status"}},
	{"routeros_interface_vxlan", "hw", cty.False, cty.True, []string{"hw_offloaded"}},
}

func TestTunnelsFollowers(t *testing.T) {
	for _, tc := range tunnelsFollowers {
		l := newLife(t, tc.name, "REST", true)
		arguments := map[string]cty.Value{}
		for name, s := range l.r.Schema {
			if s.Required {
				arguments[name], _, _ = samples(s, s.AttributeType())
			}
		}
		arguments[tc.argument] = tc.before
		config := l.config(arguments)
		_, planned, private, err := l.plan(config)
		if err == nil {
			err = l.apply(planned, private, config)
		}
		if err == nil {
			arguments[tc.argument] = tc.after
			_, planned, _, err = l.plan(l.config(arguments))
		}
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		for _, name := range tc.follows {
			if planned.GetAttr(name).IsKnown() {
				t.Errorf("%s: a change of %s plans the old %s", tc.name, tc.argument, name)
			}
		}
	}
}
