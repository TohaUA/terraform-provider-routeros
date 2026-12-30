variable "vpn_user_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "routeros_interface_sstp_client" "office" {
  name                = "sstp-office"
  connect_to          = "vpn.example.com"
  user                = "branch"
  password            = var.vpn_user_password
  password_wo_version = 1
  tls_version         = "only-1.2"

  # The certificate store of the router must have the CA that signed the server certificate,
  # and the certificate must contain the name in connect_to.
  verify_server_certificate              = true
  verify_server_address_from_certificate = true
}
