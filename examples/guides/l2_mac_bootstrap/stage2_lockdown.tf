terraform {
  required_version = ">= 1.11.0"
  required_providers {
    routeros = {
      source = "terraform-routeros/routeros"
    }
  }
}

variable "router_address" {
  type        = string
  description = "Output router_address of stage 1."
}

variable "tls_fingerprint" {
  type        = string
  description = "Output tls_fingerprint of stage 1, compared with the router over another channel."
}

variable "admin_password" {
  type        = string
  sensitive   = true
  ephemeral   = true
  description = "Current password of the admin user."
}

# The provider accepts only the certificate with this fingerprint.
provider "routeros" {
  hosturl         = "https://${var.router_address}"
  username        = "admin"
  password        = var.admin_password
  tls_fingerprint = var.tls_fingerprint
}

# Turn off MAC-Telnet, MAC-WinBox, MAC ping and neighbor discovery.
resource "routeros_tool_mac_server" "lockdown" {
  allowed_interface_list = "none"
}

resource "routeros_tool_mac_server_winbox" "lockdown" {
  allowed_interface_list = "none"

  # "all" is the current list of a router without the default configuration. With that configuration it is "LAN".
  lockout_ack = "mac-winbox:all->none"
}

resource "routeros_tool_mac_server_ping" "lockdown" {
  enabled = false
}

resource "routeros_ip_neighbor_discovery_settings" "lockdown" {
  discover_interface_list = "none"
}
