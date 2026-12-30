resource "routeros_interface_w60g_station" "test" {
  name           = "wlan60-station-1"
  parent         = "wlan60-1"
  mac_address    = "00:00:5E:00:53:01" # Of this interface.
  remote_address = "AA:AA:AA:AA:AA:AA" # Of the 60 GHz interface of the station.
  put_in_bridge  = "parent"
}
