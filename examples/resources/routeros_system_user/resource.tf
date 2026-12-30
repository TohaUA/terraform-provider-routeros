variable "router_user_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "routeros_system_user" "test" {
  name                = "test-user-1"
  address             = "0.0.0.0/0"
  group               = "read"
  password            = var.router_user_password
  password_wo_version = 1
  comment             = "Test User"
}
