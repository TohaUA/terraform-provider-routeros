list "routeros_ip_address" "enabled" {
  provider = routeros

  config {
    filter = { disabled = "false" }
  }
}
