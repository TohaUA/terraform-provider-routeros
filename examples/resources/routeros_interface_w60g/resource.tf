variable "w60g_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "routeros_interface_w60g" "test" {
  name                = "wlan60-1"
  password            = var.w60g_password
  password_wo_version = 1
  ssid                = "put_your_new_ssid_here"
  disabled            = false
  mode                = "ap-bridge"
}
