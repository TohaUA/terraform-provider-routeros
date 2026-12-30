variable "vpn_user_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "routeros_interface_ovpn_client" "office" {
  name                = "ovpn-office"
  connect_to          = "vpn.example.com"
  protocol            = "udp"
  user                = "branch"
  password            = var.vpn_user_password
  password_wo_version = 1
  auth                = "sha256"
  cipher              = "aes256-cbc"
  tls_version         = "only-1.2"

  # The certificate store of the router must have the CA that signed the server certificate,
  # and the certificate must contain the name in connect_to.
  verify_server_certificate = true
}
