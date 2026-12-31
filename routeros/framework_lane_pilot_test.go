package routeros

import "testing"

var pilotUpgrades = []upgradeCase{
	{
		name: "routeros_interface_vlan",
		config: `
resource "routeros_interface_vlan" "test" {
  name      = "vlan-upgrade"
  vlan_id   = 901
  interface = "bridge"
  comment   = ""
  disabled  = false
}
`,
		importOf: "routeros_interface_vlan.test", importID: "name=vlan-upgrade",
		change: [2]string{"= 901", "= 903"},
	},
	{
		name: "routeros_interface_vlan",
		config: `
resource "routeros_interface_vlan" "minimal" {
  name      = "vlan-upgrade-min"
  vlan_id   = 902
  interface = "bridge"
}
`,
		importOf: "routeros_interface_vlan.minimal", importID: "name=vlan-upgrade-min",
	},
	{
		name: "routeros_system_ntp_client",
		config: `
resource "routeros_system_ntp_client" "test" {
  enabled = true
  mode    = "unicast"
  servers = ["192.0.2.10", "192.0.2.11"]
}
`,
		importOf: "routeros_system_ntp_client.test", importID: ".",
		change: [2]string{`, "192.0.2.11"`, ""},
	},
	{
		name: "routeros_ppp_secret",
		config: `
resource "routeros_ppp_secret" "test" {
  name                = "upgrade"
  password            = "12345678"
  password_wo_version = 1
  comment             = ""
  caller_id           = ""
  limit_bytes_in      = 0
  service             = "l2tp"
}
`,
		change: [2]string{`comment             = ""`, `comment             = "changed"`},
	},
	{
		name: "routeros_ppp_secret",
		config: `
resource "routeros_ppp_secret" "minimal" {
  name = "upgrade-min"
}
`,
		importOf: "routeros_ppp_secret.minimal", importID: "name=upgrade-min",
	},
	{
		name: "routeros_routing_bgp_vpn",
		config: `
resource "routeros_routing_bgp_instance" "test" {
  as   = "65000"
  name = "bgp-instance-upgrade"
}

resource "routeros_routing_bgp_vpn" "test" {
  disabled = false
  export {
    redistribute  = "connected"
    route_targets = ["1:1", "1:3"]
  }
  import {
    route_targets = ["1:2"]
  }
  instance                = routeros_routing_bgp_instance.test.name
  label_allocation_policy = "per-vrf"
  name                    = "bgp-vpn-upgrade"
  route_distinguisher     = "1.2.3.4:2"
  vrf                     = "main"
}
`,
		importOf: "routeros_routing_bgp_vpn.test", importID: "name=bgp-vpn-upgrade",
		change:        [2]string{`["1:1", "1:3"]`, `["1:1"]`},
		importUpdates: []string{"export", "import"}, // an import does not read the blocks
	},
	{
		// v2.24.0 sends nothing for a block with only an empty list, and the new code sends the empty list.
		name: "routeros_routing_bgp_vpn",
		config: `
resource "routeros_routing_bgp_instance" "empty" {
  as   = "65000"
  name = "bgp-instance-empty"
}

resource "routeros_routing_bgp_vpn" "empty" {
  export {
    route_targets = []
  }
  import {
    route_targets = ["1:2"]
  }
  instance                = routeros_routing_bgp_instance.empty.name
  label_allocation_policy = "per-vrf"
  name                    = "bgp-vpn-empty"
  route_distinguisher     = "1.2.3.4:3"
  vrf                     = "main"
}
`,
		change: [2]string{`["1:2"]`, "[]"},
	},
	{
		name: "routeros_interface_wireguard",
		config: `
resource "routeros_interface_wireguard" "test" {
  name        = "wg-upgrade"
  listen_port = 13299
  mtu         = 1400
}
`,
		importOf: "routeros_interface_wireguard.test", importID: "name=wg-upgrade",
		change: [2]string{"= 1400", "= 1412"},
	},
	{
		name: "routeros_ip_addresses",
		config: `
data "routeros_ip_addresses" "all" {
}

data "routeros_ip_addresses" "some" {
  filter = { disabled = "false" }
}

output "addresses" {
  value = [data.routeros_ip_addresses.all.addresses, data.routeros_ip_addresses.some.addresses]
}
`,
	},
}

func TestAccUpgradePilot(t *testing.T) { testUpgrades(t, pilotUpgrades) }

// The same from the release before.
func TestAccUpgradePilotFrom2230(t *testing.T) { testUpgradesFrom(t, "2.23.0", pilotUpgrades) }

func TestLanePilotIsCovered(t *testing.T) {
	testLaneIsCovered(t, frameworkLanePilot, pilotUpgrades, nil)
}
