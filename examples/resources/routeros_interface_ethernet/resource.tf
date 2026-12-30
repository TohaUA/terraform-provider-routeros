resource "routeros_interface_ethernet" "test" {
  factory_name = "sfp-sfpplus8"
  name         = "switch-eth0"
  l2mtu        = 9000 # The router lowers an MTU that is above the L2MTU.
  mtu          = 9000
}
