resource "routeros_routing_ospf_instance" "ospf-v3" {
  name    = "ospf-v3"
  version = 3 # For IPv6 prefixes.
}

resource "routeros_routing_ospf_area" "ospf-area-1" {
  name     = "ospf-area-1"
  area_id  = "0.0.0.1"
  instance = routeros_routing_ospf_instance.ospf-v3.name
}

resource "routeros_routing_ospf_area_range" "test" {
  area      = routeros_routing_ospf_area.ospf-area-1.name
  advertise = true
  prefix    = "::/64"
  disabled  = true
}
