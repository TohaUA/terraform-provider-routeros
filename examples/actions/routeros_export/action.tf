action "routeros_export" "before_firewall_change" {
  config {
    file = "before-firewall-change"
  }
}

resource "routeros_ip_firewall_filter" "drop_invalid" {
  chain            = "forward"
  action           = "drop"
  connection_state = "invalid"

  lifecycle {
    action_trigger {
      events  = [before_update]
      actions = [action.routeros_export.before_firewall_change]
    }
  }
}
