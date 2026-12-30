variable "radius_user_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "routeros_user_manager_user_group" "test" {
  name = "test"
}

resource "routeros_user_manager_user" "test" {
  # These attributes are predefined in User Manager.
  attributes = [
    "Mikrotik-Wireless-Comment:Test Group",
    "Mikrotik-Wireless-VLANID:100",
  ]
  group               = routeros_user_manager_user_group.test.name
  name                = "test"
  password            = var.radius_user_password
  password_wo_version = 1
  shared_users        = "unlimited"
}
