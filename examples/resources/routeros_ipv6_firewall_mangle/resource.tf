resource "routeros_ipv6_firewall_mangle" "rule" {
  action        = "change-mss"
  chain         = "forward"
  out_interface = "pppoe-out"
  protocol      = "tcp"
  tcp_flags     = "syn"
  new_mss       = "1130"
  tcp_mss       = "1301-65535"
}

resource "routeros_ipv6_firewall_mangle" "hop_limit" {
  action        = "change-hop-limit"
  chain         = "postrouting"
  out_interface = "pppoe-out"
  hop_limit     = "less-than:64"
  new_hop_limit = "set:64"
}

resource "routeros_ipv6_firewall_mangle" "npt" {
  action     = "snpt"
  chain      = "postrouting"
  src_prefix = "fd00:1::/48"
  dst_prefix = "2001:db8:1::/48"
}
