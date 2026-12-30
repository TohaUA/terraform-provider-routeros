resource "routeros_ovpn_server" "server" {
  name        = "site-ovpn"
  certificate = "OpenVPN-Server-Certificate" # A certificate on the router, with its private key.
}

# Create the server instance before its static interfaces.
resource "routeros_interface_ovpn_server" "user1" {
  name       = "ovpn-in1"
  user       = "user1"
  depends_on = [routeros_ovpn_server.server]
}
