list "routeros_interface_bridge" "all" {
  provider = routeros
}

# With the attributes of the bridges, and only those that filter VLANs.
list "routeros_interface_bridge" "vlan_aware" {
  provider         = routeros
  include_resource = true

  config {
    filter = { vlan_filtering = "true" }
  }
}
