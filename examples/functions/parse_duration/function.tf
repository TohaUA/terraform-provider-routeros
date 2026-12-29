# 93784
output "seconds" {
  value = provider::routeros::parse_duration("1d 02:03:04")
}
