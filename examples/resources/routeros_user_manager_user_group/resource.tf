resource "routeros_user_manager_user_group" "test" {
  name = "test"
  # These attributes are predefined in User Manager.
  attributes = [
    "Mikrotik-Wireless-Comment:Test Group",
    "Mikrotik-Wireless-VLANID:100",
  ]
  inner_auths = [
    "ttls-chap",
    "ttls-pap",
  ]
  outer_auths = [
    "chap",
    "pap",
  ]
}
