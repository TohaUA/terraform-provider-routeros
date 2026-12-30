variable "pppoe_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "routeros_interface_pppoe_client" "test" {
  interface           = "ether1"
  password            = var.pppoe_password
  password_wo_version = 1
  service_name        = "pppoeservice"
  name                = "PPPoE-Out"
  disabled            = false
  user                = "MT-User"
}