# The DNS settings can not be imported.
# Terraform overwrites the settings of the router with the settings that are defined here.
resource "routeros_ip_dns" "dns-server" {
  allow_remote_requests = true
  servers = [
    "2606:4700:4700::1111",
    "1.1.1.1",
    "2606:4700:4700::1001",
    "1.0.0.1",
  ]
}
