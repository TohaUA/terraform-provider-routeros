resource "routeros_interface_sstp_server" "server" {
  enabled         = true
  certificate     = "sstp-server" # A certificate on the router, with its private key.
  authentication  = ["mschap2"]
  default_profile = "default-encryption"
  tls_version     = "only-1.2"
}
