resource "routeros_ip_pool" "pppoe" {
  name   = "pppoe"
  ranges = ["10.0.10.2-10.0.10.254"]
}

resource "routeros_ppp_profile" "pppoe" {
  name           = "pppoe"
  local_address  = "10.0.10.1"
  remote_address = routeros_ip_pool.pppoe.name
}

resource "routeros_interface_pppoe_server_service" "isp" {
  interface             = "ether2"
  service_name          = "isp"
  default_profile       = routeros_ppp_profile.pppoe.name
  authentication        = ["mschap2"]
  one_session_per_host  = true
  pppoe_over_vlan_range = "100-115,120"
  disabled              = false # RouterOS adds a new server disabled.
}
