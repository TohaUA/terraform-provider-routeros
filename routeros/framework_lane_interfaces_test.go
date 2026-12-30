package routeros

import (
	"maps"
	"testing"

	"github.com/hashicorp/go-cty/cty"
)

var interfacesUpgrades = []upgradeCase{
	{
		name: "routeros_interface_list",
		config: `
resource "routeros_interface_list" "test" {
  name    = "list-upgrade"
  comment = ""
  include = "static"
  exclude = ""
}
`,
		importOf: "routeros_interface_list.test", importID: "name=list-upgrade",
		change: [2]string{`"static"`, `"dynamic"`},
	},
	{
		name: "routeros_interface_list_member",
		config: `
resource "routeros_interface_list_member" "test" {
  interface = "ether3"
  list      = "list"
  comment   = ""
  disabled  = false
}
`,
		importOf: "routeros_interface_list_member.test", importID: "interface=ether3",
		change: [2]string{`"ether3"`, `"ether4"`},
	},
	{
		name: "routeros_interface_bridge",
		config: `
resource "routeros_interface_bridge" "test" {
  name              = "bridge-upgrade"
  comment           = ""
  disabled          = false
  auto_mac          = false
  admin_mac         = "02:00:5E:00:53:10"
  ageing_time       = "300s"
  ingress_filtering = true
  protocol_mode     = "rstp"
  priority          = "0x3000"
  igmp_snooping     = true
  query_interval    = "2m5s"
  multicast_querier = false
  vlan_filtering    = true
}
`,
		importOf: "routeros_interface_bridge.test", importID: "name=bridge-upgrade",
		change: [2]string{"53:10", "53:11"},
	},
	{
		name: "routeros_interface_bridge",
		config: `
resource "routeros_interface_bridge" "minimal" {
  name = "bridge-upgrade-min"
}
`,
		importOf: "routeros_interface_bridge.minimal", importID: "name=bridge-upgrade-min",
		change: [2]string{`"bridge-upgrade-min"`, "\"bridge-upgrade-min\"\n  mtu  = \"1400\""},
	},
	{
		name: "routeros_interface_bridge_filter",
		config: `
resource "routeros_interface_bridge_filter" "test" {
  chain        = "upgrade"
  action       = "drop"
  comment      = ""
  disabled     = false
  log          = false
  log_prefix   = ""
  ip_protocol  = "udp"
  dst_port     = "135-137"
  src_port     = ""
  mac_protocol = "ip"
}
`,
		importOf: "routeros_interface_bridge_filter.test", importID: "chain=upgrade",
		change: [2]string{`"135-137"`, `"135"`},
	},
	{
		name: "routeros_interface_bridge_settings",
		config: `
resource "routeros_interface_bridge_settings" "test" {
  use_ip_firewall          = true
  use_ip_firewall_for_vlan = false
  allow_fast_path          = false
}
`,
		importOf: "routeros_interface_bridge_settings.test", importID: ".",
		change: [2]string{ // with the IP firewall there is no fast path
			"= true\n  use_ip_firewall_for_vlan = false\n  allow_fast_path          = false",
			"= false\n  use_ip_firewall_for_vlan = false\n  allow_fast_path          = true",
		},
	},
	{
		name: "routeros_interface_bridge_vlan",
		config: `
resource "routeros_interface_bridge" "vlan" {
  name           = "bridge-upgrade-vlan"
  vlan_filtering = true
}

resource "routeros_interface_bridge_vlan" "test" {
  bridge   = routeros_interface_bridge.vlan.name
  comment  = ""
  disabled = false
  tagged   = [routeros_interface_bridge.vlan.name]
  untagged = []
  vlan_ids = ["210"]
}
`,
		importOf: "routeros_interface_bridge_vlan.test", importID: "vlan_ids=210",
		change: [2]string{"tagged   = [routeros_interface_bridge.vlan.name]", "tagged   = []"},
	},
	{
		name: "routeros_queue_type",
		config: `
resource "routeros_queue_type" "test" {
  name           = "pcq-upgrade"
  kind           = "pcq"
  pcq_rate       = 0
  pcq_limit      = 50
  pcq_burst_time = "10s"
  pcq_classifier = ["dst-address"]
}
`,
		importOf: "routeros_queue_type.test", importID: "name=pcq-upgrade",
		change: [2]string{`["dst-address"]`, `["dst-address", "dst-port"]`},
	},
	{
		name: "routeros_queue_type",
		config: `
resource "routeros_queue_type" "codel" {
  name              = "codel-upgrade"
  kind              = "fq-codel"
  fq_codel_ecn      = false
  fq_codel_interval = "100ms"
  fq_codel_target   = "5ms"
}
`,
		importOf: "routeros_queue_type.codel", importID: "name=codel-upgrade",
		change: [2]string{`"5ms"`, `"6ms"`},
	},
	{
		name: "routeros_radius",
		config: `
resource "routeros_radius" "test" {
  address           = "192.0.2.5"
  service           = ["ppp"]
  secret            = "upgrade"
  secret_wo_version = 1
  comment           = ""
  realm             = ""
  disabled          = false
}
`,
		change: [2]string{`["ppp"]`, `["ppp", "dhcp"]`},
	},
	{
		name: "routeros_radius",
		config: `
resource "routeros_radius" "minimal" {
  address = "192.0.2.6"
  timeout = "300ms"
}
`,
		importOf: "routeros_radius.minimal", importID: "address=192.0.2.6",
		change: [2]string{`"300ms"`, `"600ms"`},
	},
	{
		name: "routeros_radius_incoming",
		config: `
resource "routeros_radius_incoming" "test" {
  accept = true
  port   = 3799
}
`,
		importOf: "routeros_radius_incoming.test", importID: ".",
		change: [2]string{"accept = true", "accept = false"},
	},
	{
		name: "routeros_snmp_community",
		config: `
resource "routeros_snmp_community" "test" {
  name                               = "snmp-upgrade"
  comment                            = ""
  security                           = "authorized"
  authentication_password            = "authpasswd"
  authentication_password_wo_version = 1
  read_access                        = true
}
`,
		change: [2]string{"read_access                        = true", "read_access                        = false"},
	},
	{
		name: "routeros_snmp_community",
		config: `
resource "routeros_snmp_community" "minimal" {
  name         = "snmp-upgrade-min"
  comment      = ""
  disabled     = false
  write_access = false
}
`,
		importOf: "routeros_snmp_community.minimal", importID: "name=snmp-upgrade-min",
		change: [2]string{`comment      = ""`, `comment      = "changed"`},
	},
}

func TestAccUpgradeInterfaces(t *testing.T) { testUpgrades(t, interfacesUpgrades) }

func TestLaneInterfacesIsCovered(t *testing.T) {
	const noUserManager = "the test router does not have the user-manager package, and its installation needs a reboot"
	testLaneIsCovered(t, frameworkLaneInterfaces, interfacesUpgrades, map[string]string{
		"routeros_user_manager_advanced":           noUserManager,
		"routeros_user_manager_attribute":          noUserManager,
		"routeros_user_manager_database":           noUserManager,
		"routeros_user_manager_limitation":         noUserManager,
		"routeros_user_manager_profile":            noUserManager,
		"routeros_user_manager_profile_limitation": noUserManager,
		"routeros_user_manager_router":             noUserManager,
		"routeros_user_manager_settings":           noUserManager,
		"routeros_user_manager_user":               noUserManager,
		"routeros_user_manager_user_group":         noUserManager,
		"routeros_user_manager_user_profile":       noUserManager,
	})
}

// A change of the argument makes the read-only attribute unknown in the plan, so the state does not keep an old value.
func TestInterfacesReadOnlyFollowsArgument(t *testing.T) {
	for _, tc := range []struct{ name, argument, readOnly string }{
		{"routeros_interface_bridge", "admin_mac", "mac_address"},
		{"routeros_interface_bridge", "mtu", "actual_mtu"},
		{"routeros_interface_bridge_settings", "allow_fast_path", "bridge_fast_path_active"},
		{"routeros_interface_bridge_vlan", "tagged", "current_tagged"},
	} {
		l := newLife(t, tc.name, "REST", true)
		arguments := map[string]cty.Value{}
		for attribute, s := range l.r.Schema {
			if s.Required {
				arguments[attribute], _, _ = samples(s, s.AttributeType())
			}
		}
		s := l.r.Schema[tc.argument]
		before, after, _ := samples(s, s.AttributeType())
		arguments[tc.argument] = before
		prior := maps.Clone(arguments)
		prior["id"] = cty.StringVal("*1")
		prior[tc.readOnly], _, _ = samples(nil, l.r.Schema[tc.readOnly].AttributeType())
		l.state = l.config(prior)
		arguments[tc.argument] = after
		action, planned, _, err := l.plan(l.config(arguments))
		if err != nil || action != "update" {
			t.Errorf("%s %s: %s, error %v", tc.name, tc.argument, action, err)
			continue
		}
		if value := planned.GetAttr(tc.readOnly); value.IsKnown() {
			t.Errorf("%s: a change of %s plans %s = %#v", tc.name, tc.argument, tc.readOnly, value)
		}
	}
}
