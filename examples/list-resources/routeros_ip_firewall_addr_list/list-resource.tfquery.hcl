# Without a limit, Terraform stops after 100 entries.
list "routeros_ip_firewall_addr_list" "blocklist" {
  provider = routeros
  limit    = 5000

  config {
    filter = { list = "blocklist" }
  }
}
