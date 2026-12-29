terraform {
  required_version = ">= 1.11.0"
  required_providers {
    routeros = {
      source = "terraform-routeros/routeros"
    }
  }
}

# The router has no IP address yet, so the provider gets no hosturl.
provider "routeros" {}

variable "l2_interface" {
  type        = string
  description = "Interface of this computer on the isolated segment of the router."
}

variable "router_mac" {
  type        = string
  description = "MAC address of the router interface on that segment, checked against the router."
}

variable "bootstrap_password" {
  type        = string
  sensitive   = true
  ephemeral   = true
  default     = ""
  description = "Current password of the admin user."
}

# This is for a router without the default configuration. With it, ether2 is a port of the bridge, and the bridge usually has
# this address already: use target_interface = "bridge" then.
resource "routeros_mac_bootstrap" "router" {
  interface           = var.l2_interface
  mac_address         = var.router_mac
  address             = "192.168.88.1/24"
  target_interface    = "ether2"
  username            = "admin"
  password            = var.bootstrap_password
  password_wo_version = 1

  # The session after the login is clear text, and nothing proves that the other side is the router.
  allow_insecure_l2 = true
}

output "router_address" {
  value = routeros_mac_bootstrap.router.router_address
}

# Compare it with the fingerprint that the router shows over another channel before you use it in stage 2.
output "tls_fingerprint" {
  value = routeros_mac_bootstrap.router.tls_fingerprint
}
