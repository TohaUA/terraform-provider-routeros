# The built-in entry: forbid RoMON on every port that has no entry of its own.
resource "routeros_tool_romon_port" "all" {
  interface = "all"
  forbid    = true
}

resource "routeros_tool_romon_port" "lan" {
  interface = "ether2"
  forbid    = false
}

# Turn RoMON on only after the ports are set.
resource "routeros_tool_romon" "settings" {
  enabled    = true
  depends_on = [routeros_tool_romon_port.all]
}
