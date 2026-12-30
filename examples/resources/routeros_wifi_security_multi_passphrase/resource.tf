variable "wifi_passphrase" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "routeros_wifi_security_multi_passphrase" "test" {
  group                 = "gr-123"
  passphrase            = var.wifi_passphrase
  passphrase_wo_version = 1
}
