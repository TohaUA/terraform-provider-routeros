# RouterOS 7.25.1+. Check the menu's package and hardware requirements.
# Manages an existing entry. Destroy only forgets Terraform state.
resource "routeros_interface_ethernet_pon" "example" {
  name        = "pon1"
  olt_max_mtu = 1500 # Not in the CLI reference of RouterOS 7.26.
}

# RouterOS 7.26. How the port identifies itself to the network.
variable "ploam_password" {
  type      = string
  ephemeral = true
  sensitive = true
}

resource "routeros_interface_ethernet_pon" "identity" {
  name                      = "pon2"
  vendor_id                 = "MTIK"
  serial_number             = "MTIK0001"
  ploam_password            = var.ploam_password # exactly 10 characters
  ploam_password_wo_version = 1
}
