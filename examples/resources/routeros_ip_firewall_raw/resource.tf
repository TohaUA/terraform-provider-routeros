resource "routeros_ip_firewall_raw" "rule" {
  action            = "drop"
  chain             = "prerouting"
  in_interface_list = "WAN"
  protocol          = "udp"
  dst_port          = "53"
  comment           = "Drop DNS queries from the internet"
}
