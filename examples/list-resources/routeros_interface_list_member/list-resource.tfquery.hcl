list "routeros_interface_list_member" "wan" {
  provider = routeros

  config {
    filter = { list = "WAN" }
  }
}
