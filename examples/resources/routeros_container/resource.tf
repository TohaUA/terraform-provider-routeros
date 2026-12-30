resource "routeros_container" "busybox" {
  remote_image  = "library/busybox:1.35.0"
  cmd           = "/bin/httpd -f -p 8080"
  interface     = routeros_interface_veth.busybox.name
  logging       = true
  root_dir      = "/usb1-part1/containers/busybox/root"
  start_on_boot = true
}

resource "routeros_container" "caddy" {
  remote_image = "library/caddy:latest"
  interface    = routeros_interface_veth.caddy.name
  root_dir     = "/usb1-part1/containers/caddy/root"
  mountlists   = [routeros_container_mounts.caddyfile.list]
  envlists     = [routeros_container_envs.caddy.name]

  memory_max        = "256M"
  restart_policy    = "on-failure"
  restart_max_count = 5
  restart_interval  = "10m"

  # Change the value to download the image again.
  repull_triggers = {
    date = "2026-12-30"
  }

  # Variables with secrets are not stored in the plan or state. Increase the version to send new values.
  env_wo         = "API_TOKEN=${var.api_token}"
  env_wo_version = 1
}

variable "api_token" {
  type      = string
  sensitive = true
  ephemeral = true
}
