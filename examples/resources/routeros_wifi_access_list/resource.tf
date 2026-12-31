resource "routeros_wifi_access_list" "radius" {
  action            = "query-radius"
  comment           = "RADIUS"
  radius_accounting = true
}

resource "routeros_wifi_access_list" "office_hours" {
  action  = "accept"
  comment = "Office hours"
  time    = "8h-17h"
  days    = ["mon", "tue", "wed", "thu", "fri"]
}
