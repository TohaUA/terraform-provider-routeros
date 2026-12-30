resource "routeros_interface_bridge_vlan" "bridge_vlan" {
  bridge   = "bridge"
  vlan_ids = ["50"]
  tagged = [
    "bridge",
    "ether1"
  ]
  untagged = [
    "ether5"
  ]
}

# One entry can hold several VLAN IDs and ranges.
# A VLAN ID can be in only one static entry of a bridge.
resource "routeros_interface_bridge_vlan" "bridge_vlan_list" {
  bridge   = "bridge"
  vlan_ids = ["4", "10", "20", "201", "202", "220", "254"]
}

resource "routeros_interface_bridge_vlan" "bridge_vlan_ranges" {
  bridge   = "bridge"
  vlan_ids = ["100-115", "120", "122", "128-130"]
}
