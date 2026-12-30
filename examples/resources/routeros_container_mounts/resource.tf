# A container can use several mounts through one list.
resource "routeros_container_mounts" "caddyfile" {
  list = "caddy"
  src  = "/usb1-part1/containers/caddy/Caddyfile"
  dst  = "/etc/caddy/Caddyfile"
  mode = "ro"
}

resource "routeros_container_mounts" "caddy_data" {
  list = "caddy"
  src  = "/usb1-part1/containers/caddy/data"
  dst  = "/data"
}
