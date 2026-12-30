package routeros

import (
	"fmt"
	"slices"
	"strings"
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
	{
		name: "routeros_interface_bridge_host",
		config: `
resource "routeros_interface_bridge" "host" {
  name           = "bridge-upgrade-host"
  vlan_filtering = true
}

resource "routeros_interface_bridge_port" "host" {
  bridge    = routeros_interface_bridge.host.name
  interface = "ether3"
  pvid      = 10
}

resource "routeros_interface_bridge_host" "test" {
  bridge      = routeros_interface_bridge.host.name
  interface   = routeros_interface_bridge_port.host.interface
  mac_address = "02:00:5e:00:53:01"
  vid         = 10
  comment     = ""
  disabled    = false
}
`,
		importOf: "routeros_interface_bridge_host.test", importID: "mac_address=02:00:5E:00:53:01",
		change: [2]string{"53:01\"\n  vid         = 10", "53:02\"\n  vid         = 11"}, // the port is not in VLAN 11, so the entry becomes invalid
	},
	{
		name: "routeros_interface_bridge_port",
		config: `
resource "routeros_interface_bridge_port" "test" {
  bridge    = "bridge"
  interface = "ether3"
  comment   = ""
  disabled  = false
  priority  = "0x80"
  pvid      = 200
  trusted   = false
}
`,
		importOf: "routeros_interface_bridge_port.test", importID: "interface=ether3",
		change: [2]string{"priority  = \"0x80\"\n  pvid      = 200", "priority  = \"0x90\"\n  pvid      = 201"},
	},
	{
		name: "routeros_interface_bridge_port",
		config: `
resource "routeros_interface_bridge_port" "disabled" {
  bridge    = "bridge"
  interface = "ether4"
  disabled  = true
}
`,
		change: [2]string{"disabled  = true", "disabled  = false"},
	},
	{
		name: "routeros_interface_ethernet",
		config: `
resource "routeros_interface_ethernet" "test" {
  factory_name = "ether4"
  name         = "ether4"
  comment      = ""
  disabled     = false
  mtu          = 1500
  loop_protect = "off"
}
`,
		importOf: "routeros_interface_ethernet.test", importID: "name=ether4",
		importUpdates: []string{"comment", "factory_name"}, // an import does not read factory_name
		change:        [2]string{"mtu          = 1500\n  loop_protect = \"off\"", "mtu          = 1400\n  loop_protect = \"on\""},
	},
	{
		name: "routeros_queue_simple",
		config: `
resource "routeros_queue_simple" "test" {
  name            = "queue-upgrade"
  target          = ["192.0.2.8/32"]
  comment         = ""
  disabled        = false
  burst_limit     = "30M/30M"
  burst_threshold = "25M/25M"
  burst_time      = "10/10"
  max_limit       = "20M/20M"
  total_max_limit = 0
}
`,
		importOf: "routeros_queue_simple.test", importID: "name=queue-upgrade",
		change: [2]string{`"20M/20M"`, `"26M/26M"`},
	},
	{
		name: "routeros_queue_tree",
		config: `
resource "routeros_queue_tree" "test" {
  name        = "queue-tree-upgrade"
  parent      = "global"
  comment     = ""
  disabled    = false
  max_limit   = "10M"
  packet_mark = ["pmark-upgrade"]
}
`,
		importOf: "routeros_queue_tree.test", importID: "name=queue-tree-upgrade",
		change: [2]string{`"10M"`, `"12M"`},
	},
	{
		name: "routeros_snmp",
		config: `
resource "routeros_snmp" "test" {
  enabled          = false
  contact          = ""
  location         = "Backyard"
  engine_id_suffix = "8a3c"
  trap_target      = []
  trap_version     = 1
}
`,
		importOf: "routeros_snmp.test", importID: ".",
		change: [2]string{`"8a3c"`, `"8a3d"`},
	},
}

func TestAccUpgradeInterfaces(t *testing.T) { testUpgrades(t, interfacesUpgrades) }

func TestLaneInterfacesIsCovered(t *testing.T) {
	const (
		noUserManager = "the test router does not have the user-manager package, and its installation needs a reboot"
		noSwitchChip  = "a virtual router has no switch chip and no such menu"
	)
	testLaneIsCovered(t, frameworkLaneInterfaces, interfacesUpgrades, map[string]string{
		"routeros_interface_ethernet_poe":                                 "a virtual router has no PoE ports and no such menu",
		"routeros_interface_ethernet_pon":                                 "a virtual router has no PON port, so the menu has no entry",
		"routeros_interface_ethernet_switch":                              noSwitchChip,
		"routeros_interface_ethernet_switch_crs":                          noSwitchChip,
		"routeros_interface_ethernet_switch_crs_egress_vlan_tag":          noSwitchChip,
		"routeros_interface_ethernet_switch_crs_egress_vlan_translation":  noSwitchChip,
		"routeros_interface_ethernet_switch_crs_ingress_vlan_translation": noSwitchChip,
		"routeros_interface_ethernet_switch_crs_vlan":                     noSwitchChip,
		"routeros_interface_ethernet_switch_host":                         noSwitchChip,
		"routeros_interface_ethernet_switch_port":                         noSwitchChip,
		"routeros_interface_ethernet_switch_port_isolation":               noSwitchChip,
		"routeros_interface_ethernet_switch_rule":                         noSwitchChip,
		"routeros_interface_ethernet_switch_rule_reset_counters":          noSwitchChip,
		"routeros_interface_ethernet_switch_rule_reset_counters_all":      noSwitchChip,
		"routeros_interface_ethernet_switch_vlan":                         noSwitchChip,
		"routeros_user_manager_advanced":                                  noUserManager,
		"routeros_user_manager_attribute":                                 noUserManager,
		"routeros_user_manager_database":                                  noUserManager,
		"routeros_user_manager_limitation":                                noUserManager,
		"routeros_user_manager_profile":                                   noUserManager,
		"routeros_user_manager_profile_limitation":                        noUserManager,
		"routeros_user_manager_router":                                    noUserManager,
		"routeros_user_manager_settings":                                  noUserManager,
		"routeros_user_manager_user":                                      noUserManager,
		"routeros_user_manager_user_group":                                noUserManager,
		"routeros_user_manager_user_profile":                              noUserManager,
	})
}

// A change of an argument makes these Computed attributes unknown in the plan, so the state does not keep an old value. No
// other attribute becomes unknown, because an unknown value can plan a replacement of what refers to it.
func TestInterfacesReadOnlyFollowsArgument(t *testing.T) {
	const port, tree = "bridge disabled interface", " edge internal_path_cost path_cost point_to_point priority restricted_role"
	expected := map[string]map[string]string{
		"routeros_interface_bridge":          {"actual_mtu": "mtu", "mac_address": "admin_mac auto_mac"},
		"routeros_interface_bridge_host":     {"invalid": "bridge disabled interface vid"},
		"routeros_interface_bridge_settings": {"bridge_fast_path_active": "allow_fast_path use_ip_firewall"},
		"routeros_interface_bridge_vlan": {
			"current_tagged": "bridge disabled tagged untagged vlan_ids", "current_untagged": "bridge disabled tagged untagged vlan_ids",
		},
		"routeros_interface_bridge_port": {
			"actual_path_cost": port + " path_cost", "designated_bridge": port + tree, "designated_bridge_id": port + tree,
			"designated_cost": port + tree, "designated_port_id": port + tree, "designated_port_number": port + tree,
			"edge_port": port + " edge", "edge_port_discovery": port + " edge", "external_fdb_status": port + " learn", "forwarding": port + " auto_isolate" + tree,
			"hw": "disabled", "hw_offload": port + " horizon hw tag_stacking", "hw_offload_group": port + " horizon hw tag_stacking", "inactive": port,
			"last_topology_change": port + tree, "learning": port + " auto_isolate learn" + tree, "point_to_point_port": port + " point_to_point",
			"port_id": port + " priority", "role": port + tree, "root_path_cost": port + " internal_path_cost path_cost",
			"sending_rstp": port, "status": port,
		},
		"routeros_interface_ethernet":             {"loop_protect_status": "loop_protect", "running": "disable_running_check disabled"},
		"routeros_interface_ethernet_switch_rule": {"invalid": "disabled switch dst_address dst_address6 dst_mac_address dst_port dscp flow_label mac_protocol ports protocol src_address src_address6 src_mac_address src_port traffic_class vlan_header vlan_id vlan_priority"},
		"routeros_queue_simple":                   {"invalid": "dst parent target"},
		"routeros_queue_tree":                     {"invalid": "parent"},
		"routeros_snmp":                           {"engine_id": "engine_id_suffix"},
	}
	for _, name := range frameworkLaneInterfaces.resources {
		resource := NewProvider().ResourcesMap[name]
		if isCommand(resource) {
			continue // each run has a new result
		}
		for argument, s := range resource.Schema {
			if s.ReadOnly() || s.ForceNew || s.WriteOnly || strings.HasPrefix(argument, "___") ||
				argument == rowSelectors[resourceMenu(resource)] { // another row has other values
				continue
			}
			l := newLife(t, name, "REST", true)
			prior := map[string]cty.Value{}
			for attribute, s := range l.r.Schema {
				if s.Required || s.ReadOnly() && !strings.HasPrefix(attribute, "___") {
					prior[attribute], _, _ = samples(s, s.AttributeType())
				}
				switch byDefault := s.Default.(type) {
				case bool:
					prior[attribute] = cty.BoolVal(byDefault)
				case int:
					prior[attribute] = cty.NumberIntVal(int64(byDefault))
				case string:
					prior[attribute] = cty.StringVal(byDefault)
				}
			}
			prior["id"] = cty.StringVal("*1")
			before, after, _ := samples(s, s.AttributeType())
			prior[argument] = before
			l.state = l.config(prior)
			arguments := map[string]cty.Value{}
			for attribute, value := range prior {
				if s := l.r.Schema[attribute]; s != nil && !s.ReadOnly() {
					arguments[attribute] = value
				}
			}
			arguments[argument] = after
			action, planned, _, err := l.plan(l.config(arguments))
			if err != nil || action != "update" {
				t.Errorf("%s %s: %s, error %v", name, argument, action, err)
				continue
			}
			for attribute, s := range l.r.Schema {
				if !s.Computed || attribute == argument || strings.HasPrefix(attribute, "___") {
					continue
				}
				want := slices.Contains(strings.Fields(expected[name][attribute]), argument)
				if unknown := !planned.GetAttr(attribute).IsKnown(); unknown != want {
					t.Errorf("%s: a change of %s makes %s unknown: %t, want %t", name, argument, attribute, unknown, want)
				}
			}
		}
	}
}

// For RouterOS an empty new-dst-ports means that the rule drops the packets, so only a configured [] may send it. What an empty
// mirror-ports does is not known, so it is the same there. After the removal of the argument the router keeps its ports, as
// with v2.24.0, and every plan shows the removal again.
func TestSwitchRuleKeepsRemovedPorts(t *testing.T) {
	null := cty.NullVal(cty.Set(cty.String))
	empty, ether2 := cty.SetValEmpty(cty.String), cty.SetVal([]cty.Value{cty.StringVal("ether2")})
	for _, tc := range []struct {
		name          string
		before, after cty.Value
		sent          bool
		ports         string
		again         string // the action of the next plan
	}{
		{"removed", ether2, null, false, "ether2", "update"},
		{"emptied", ether2, empty, true, "", "nothing"},
		{"never configured", null, null, false, "", "nothing"},
	} {
		for _, attribute := range []string{"mirror_ports", "new_dst_ports"} {
			property := SnakeToKebab(attribute)
			for _, transport := range testNames {
				for _, framework := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s/%s/%s/framework=%t", attribute, tc.name, transport, framework), func(t *testing.T) {
						l := newLife(t, "routeros_interface_ethernet_switch_rule", transport, framework)
						config := func(ports cty.Value, comment string) cty.Value {
							return l.config(map[string]cty.Value{
								"switch": cty.StringVal("switch1"), "ports": cty.ListVal([]cty.Value{cty.StringVal("ether1")}),
								attribute: ports, "comment": cty.StringVal(comment),
							})
						}
						run := func(config cty.Value) string {
							t.Helper()
							if err := l.read(); err != nil {
								t.Fatal(err)
							}
							action, planned, private, err := l.plan(config)
							if err == nil && action != "nothing" {
								err = l.apply(planned, private, config)
							}
							if err != nil {
								t.Fatal(err)
							}
							return action
						}
						run(config(tc.before, "a"))
						// The comment changes too, so there is always an update.
						if action := run(config(tc.after, "b")); action != "update" || len(l.router.sets) != 1 {
							t.Fatalf("%s with %v", action, l.router.sets)
						}
						value, sent := l.router.sets[0][property]
						if sent != tc.sent || value != "" {
							t.Errorf("sent %t %q, want %t", sent, value, tc.sent)
						}
						for id, row := range l.router.rows {
							if row["comment"] == "b" && row[property] != tc.ports {
								t.Errorf("the router has the ports %q in %s, want %q", row[property], id, tc.ports)
							}
						}
						if left := l.state.GetAttr(attribute); !left.IsNull() && left.LengthInt() != 0 {
							t.Errorf("the state has %#v after the update", left)
						}
						if err := l.read(); err != nil {
							t.Fatal(err)
						}
						read := l.state.GetAttr(attribute)
						if tc.ports != "" && !read.RawEquals(ether2) || tc.ports == "" && !read.IsNull() && read.LengthInt() != 0 {
							t.Errorf("the next read gives %#v", read)
						}
						if again := run(config(tc.after, "b")); again != tc.again {
							t.Errorf("the next plan: %s, want %s", again, tc.again)
						}
					})
				}
			}
		}
	}
}

// With ignore_changes, Terraform plans with the ports of the state, but the apply gets the configuration as it is written.
func TestSwitchRuleIgnoresConfiguredPorts(t *testing.T) {
	null := cty.NullVal(cty.Set(cty.String))
	ether2, ether3 := cty.SetVal([]cty.Value{cty.StringVal("ether2")}), cty.SetVal([]cty.Value{cty.StringVal("ether3")})
	for _, attribute := range []string{"mirror_ports", "new_dst_ports"} {
		for _, transport := range testNames {
			for _, framework := range []bool{false, true} {
				for _, tc := range []struct {
					state cty.Value
					want  string
				}{{null, ""}, {ether2, "ether2"}} {
					l := newLife(t, "routeros_interface_ethernet_switch_rule", transport, framework)
					config := func(ports cty.Value, comment string) cty.Value {
						return l.config(map[string]cty.Value{
							"switch": cty.StringVal("switch1"), "ports": cty.ListVal([]cty.Value{cty.StringVal("ether1")}),
							attribute: ports, "comment": cty.StringVal(comment),
						})
					}
					for _, step := range [][2]cty.Value{{config(tc.state, "a"), config(tc.state, "a")}, {config(tc.state, "b"), config(ether3, "b")}} {
						_, planned, private, err := l.plan(step[0])
						if err == nil {
							err = l.apply(planned, private, step[1])
						}
						if err != nil {
							t.Fatal(err)
						}
					}
					if len(l.router.sets) != 1 {
						t.Fatalf("sent %v", l.router.sets)
					}
					value, sent := l.router.sets[0][SnakeToKebab(attribute)]
					if value != tc.want || sent != (tc.want != "") {
						t.Errorf("%s over %s, framework %t, state %#v: sent %t %q", attribute, transport, framework, tc.state, sent, value)
					}
				}
			}
		}
	}
}

// The removal of an argument sends the same with both libraries, alone and together with all others, and with and without
// reset_removed_attributes. TestLivesAreTheSame cannot show it for these resources: its router has no such port, so it refuses
// every update.
func TestEthernetRemovalsAreTheSame(t *testing.T) {
	for name, updates := range map[string]bool{
		"routeros_interface_ethernet":     true,
		"routeros_interface_ethernet_pon": false, // both arguments keep the value of the router
	} {
		resource := NewProvider().ResourcesMap[name]
		var all []string
		for attribute, s := range resource.Schema {
			if !s.ReadOnly() && !s.Required && !s.WriteOnly && !strings.HasPrefix(attribute, "___") {
				all = append(all, attribute)
			}
		}
		slices.Sort(all)
		groups := [][]string{all}
		for _, attribute := range all {
			groups = append(groups, []string{attribute})
		}

		// life sets the arguments, removes them and plans once more.
		life := func(removed []string, sample int, transport string, framework, reset bool) (steps string, updated bool) {
			l := newLife(t, name, transport, framework)
			l.server.provider.SetMeta(resetTestClient{Client: l.server.provider.Meta().(Client), extra: &ExtraParams{ResetRemovedAttributes: reset}})
			l.router.rows["*1"] = MikrotikItem{".id": "*1", "name": "7", "default-name": "7"}
			arguments := map[string]cty.Value{}
			for attribute, s := range resource.Schema {
				first, second, _ := samples(s, s.AttributeType())
				if s.Required {
					arguments[attribute] = first
				} else if slices.Contains(removed, attribute) {
					arguments[attribute] = []cty.Value{first, second}[sample]
				}
			}
			for step := range 3 {
				if err := l.read(); err != nil {
					t.Fatalf("%s %s: %v", name, removed, err)
				}
				config := l.config(arguments)
				l.router.sets = nil
				action, planned, private, err := l.plan(config)
				if err == nil && action != "nothing" {
					err = l.apply(planned, private, config)
				}
				if err != nil {
					t.Fatalf("%s %s: %v", name, removed, err)
				}
				updated = updated || step == 1 && len(l.router.sets) != 0
				steps += fmt.Sprintln(action, l.router.sets, l.router.rows["*1"])
				for _, attribute := range removed {
					delete(arguments, attribute)
				}
			}
			return steps, updated
		}

		updated := map[bool]bool{}
		for _, removed := range groups {
			for sample := range 2 {
				for _, transport := range testNames {
					for _, reset := range []bool{false, true} {
						sdk, _ := life(removed, sample, transport, false, reset)
						framework, sent := life(removed, sample, transport, true, reset)
						updated[reset] = updated[reset] || sent
						if sdk != framework {
							t.Errorf("%s without %s over %s, reset %t:\nSDKv2\n%sFramework\n%s", name, removed, transport, reset, sdk, framework)
						}
					}
				}
			}
		}
		if updated[false] != updates || updated[true] != updates {
			t.Errorf("%s: a removal sent an update: %v", name, updated)
		}
	}
}
