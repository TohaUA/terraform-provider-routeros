resource "routeros_interface_bridge" "bridge" {
  name           = "bridge"
  vlan_filtering = true
}

resource "routeros_interface_bridge_port" "ether2" {
  bridge    = routeros_interface_bridge.bridge.name
  interface = "ether2"
  pvid      = 10
}

resource "routeros_interface_bridge_host" "printer" {
  bridge      = routeros_interface_bridge.bridge.name
  interface   = routeros_interface_bridge_port.ether2.interface
  mac_address = "00:00:5E:00:53:01"
  vid         = 10
  comment     = "Printer"
}
