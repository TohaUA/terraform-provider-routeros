variable "vpn_user_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "routeros_ppp_secret" "test" {
  name                = "user-test"
  password            = var.vpn_user_password
  password_wo_version = 1
  profile             = "default"
}
