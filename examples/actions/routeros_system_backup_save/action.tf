variable "backup_password" {
  type      = string
  sensitive = true
}

action "routeros_system_backup_save" "before_firewall_change" {
  config {
    name     = "before-firewall-change"
    password = var.backup_password
  }
}

resource "routeros_ip_firewall_filter" "drop_invalid" {
  chain            = "forward"
  action           = "drop"
  connection_state = "invalid"

  lifecycle {
    action_trigger {
      events  = [before_update]
      actions = [action.routeros_system_backup_save.before_firewall_change]
    }
  }
}
