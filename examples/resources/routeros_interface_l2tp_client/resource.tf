variable "l2tp_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "routeros_interface_l2tp_client" "test" {
  name                = "l2tp-test-out"
  connect_to          = "127.0.0.1"
  user                = "aaa"
  password            = var.l2tp_password
  password_wo_version = 1
}
