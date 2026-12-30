data "routeros_ipv6_firewall" "fw" {
  rules {
    filter = {
      chain = "input"
    }
  }
}

output "rules" {
  value = [for value in data.routeros_ipv6_firewall.fw.rules : [value.id, value.action, value.comment]]
}
