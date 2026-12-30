resource "routeros_tool_netwatch" "test" {
  name      = "watch-google-pdns"
  type      = "icmp"
  host      = "8.8.8.8"
  interval  = "30s"
  up_script = ":log info \"Ping to 8.8.8.8 successful\""
  thr_max   = "400ms"
}

resource "routeros_tool_netwatch" "web" {
  name       = "watch-web-server"
  type       = "http-get"
  host       = "192.0.2.10"
  http_codes = "200-299,401"
}
