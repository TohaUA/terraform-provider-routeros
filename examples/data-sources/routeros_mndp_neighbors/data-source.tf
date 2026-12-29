provider "routeros" {}

data "routeros_mndp_neighbors" "lab" {
  interface = "eth0"
  timeout   = "5s"
}

# The uptime changes with every plan, so it is left out.
output "discovered_neighbors" {
  value = [for n in data.routeros_mndp_neighbors.lab.neighbors : {
    mac_address = n.mac_address
    identity    = n.identity
    interface   = n.interface_name
  }]
}
