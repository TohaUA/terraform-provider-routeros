# Deprecated: creating or changing this resource always fails. Remove the block if you have one.
resource "routeros_interface_wifi_sniffer" "example" {
  stream_address = "192.0.2.10"
  stream_port    = 37008
}
