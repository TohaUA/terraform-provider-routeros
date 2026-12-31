resource "routeros_wifi_steering" "steering1" {
  name           = "steering1"
  neighbor_group = ["something"]
}

resource "routeros_wifi_steering" "roaming" {
  name                      = "roaming"
  probe_delay_2g            = true
  transition_threshold      = -80
  transition_threshold_time = "10s"
  transition_request_period = "30s"
  transition_request_count  = "3"
  transition_time           = "unlimited"
}
