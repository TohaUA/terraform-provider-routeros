resource "routeros_routing_bgp_instance" "test" {
  name = "bgp-instance"
  as   = "65550"
}

resource "routeros_routing_bgp_connection" "test" {
  name     = "neighbor-test"
  instance = routeros_routing_bgp_instance.test.name
  as       = "65550/5"
  remote {
    address = "172.17.0.1"
    as      = "12345/5"
  }
  local {
    role = "ebgp"
  }
  output {
    as_override = true
  }
}