variable "radius_shared_secret" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "routeros_user_manager_router" "test" {
  address                  = "127.0.0.1"
  name                     = "test"
  shared_secret            = var.radius_shared_secret
  shared_secret_wo_version = 1
}
