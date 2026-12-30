data "routeros_ip_services" "router" {}

# Turns off every service except www-ssl, which Terraform uses for an https:// host URL. Also leave out other services
# that you need, such as ssh, or api-ssl for an apis:// host URL.
resource "routeros_ip_service" "router-disabled" {
  for_each = { for s in data.routeros_ip_services.router.services : s.name => s if s.name != "www-ssl" }

  disabled = true
  numbers  = each.value.name
  port     = each.value.port
}