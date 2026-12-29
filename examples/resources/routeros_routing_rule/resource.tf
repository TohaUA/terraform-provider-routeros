resource "routeros_routing_rule" "test" {
  dst_address = "192.168.1.0/24"
  action      = "lookup-only-in-table"
  interface   = "ether1"
}

# Rules are evaluated in order. This device uses the second WAN link...
resource "routeros_routing_rule" "to_wan2" {
  src_address = "192.168.88.50/32"
  action      = "lookup"
  table       = "to-wan2"
}

# ...but its traffic to the local network must match this rule first.
resource "routeros_routing_rule" "local" {
  dst_address   = "192.168.88.0/24"
  action        = "lookup-only-in-table"
  table         = "main"
  place_before  = routeros_routing_rule.to_wan2.id
  enforce_order = true
}
