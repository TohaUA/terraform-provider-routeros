action "routeros_system_package_update_install" "channel" {
  config {
    timeout = "20m"
  }
}

resource "routeros_system_package_update" "channel" {
  channel = "stable"

  # Changing the channel installs its version and reboots the router.
  lifecycle {
    action_trigger {
      events  = [after_update]
      actions = [action.routeros_system_package_update_install.channel]
    }
  }
}
