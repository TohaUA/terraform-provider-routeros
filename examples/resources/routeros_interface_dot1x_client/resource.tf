variable "dot1x_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "routeros_interface_dot1x_client" "ether2" {
  eap_methods         = ["eap-peap", "eap-mschapv2"]
  identity            = "router"
  password            = var.dot1x_password
  password_wo_version = 1
  interface           = "ether2"
}
