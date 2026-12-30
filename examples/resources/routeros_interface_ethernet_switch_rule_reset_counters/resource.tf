# RouterOS 7.25.1+. Check the menu's package and hardware requirements.
resource "routeros_interface_ethernet_switch_rule" "example" {
  switch      = "switch1"
  ports       = ["ether1"]
  copy_to_cpu = true
}

# Executes on apply; a changed trigger runs it again. Destroy cannot undo it.
resource "routeros_interface_ethernet_switch_rule_reset_counters" "example" {
  arguments = {
    numbers = routeros_interface_ethernet_switch_rule.example.id
  }
  triggers = {
    request = "initial-reset"
  }
}
