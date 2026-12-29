action "routeros_interface_wifi_registration_table_remove" "laptop" {
  config {
    mac_address = "02:00:00:00:30:01"
  }
}

resource "routeros_wifi_access_list" "laptop" {
  mac_address = "02:00:00:00:30:01"
  action      = "accept"
  vlan_id     = 30

  # RouterOS checks a client against the list when it connects, so disconnect a laptop that is connected already.
  lifecycle {
    action_trigger {
      events  = [after_create, after_update]
      actions = [action.routeros_interface_wifi_registration_table_remove.laptop]
    }
  }
}
