action "routeros_system_reboot" "apply_routerboard_settings" {
  config {
    timeout = "10m"
  }
}

resource "routeros_system_routerboard_settings" "settings" {
  auto_upgrade = true

  # Changing the settings reboots the router.
  lifecycle {
    action_trigger {
      events  = [after_update]
      actions = [action.routeros_system_reboot.apply_routerboard_settings]
    }
  }
}
