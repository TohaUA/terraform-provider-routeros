list "routeros_interface_bridge_port" "lan" {
  provider = routeros

  config {
    filter = { bridge = "bridge" }
  }
}
