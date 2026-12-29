list "routeros_interface_vlan" "on_bridge" {
  provider = routeros

  config {
    filter = { interface = "bridge" }
  }
}
