variable "web_private_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "routeros_user_manager_advanced" "settings" {
  web_private_password            = var.web_private_password
  web_private_password_wo_version = 1
  web_private_username            = "admin"
}
