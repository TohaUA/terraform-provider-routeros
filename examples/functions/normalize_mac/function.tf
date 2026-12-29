# "AA:BB:CC:DD:EE:FF"
output "mac" {
  value = provider::routeros::normalize_mac("aabb.ccdd.eeff")
}
