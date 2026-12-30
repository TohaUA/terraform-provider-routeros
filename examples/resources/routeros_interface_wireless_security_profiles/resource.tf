variable "wifi_passphrase" {
  type      = string
  sensitive = true
}

resource "routeros_interface_wireless_security_profiles" "test" {
  name                 = "test-profile"
  mode                 = "dynamic-keys"
  authentication_types = ["wpa-psk", "wpa2-psk"]
  wpa_pre_shared_key   = var.wifi_passphrase
  wpa2_pre_shared_key  = var.wifi_passphrase
}