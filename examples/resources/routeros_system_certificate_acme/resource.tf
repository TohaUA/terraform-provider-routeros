# The IP Cloud name of the router needs no open port. The router knows its name only after the first DDNS update: if the
# service was off, the first apply can fail with an empty domain name. Then apply again.
resource "routeros_ip_cloud" "ddns" {
  ddns_enabled = "yes"
}

resource "routeros_system_certificate_acme" "cloud" {
  name         = "cloud-name"
  domain_names = [routeros_ip_cloud.ddns.dns_name]
}

resource "routeros_ip_service" "www_ssl" {
  numbers     = "www-ssl"
  port        = 443
  disabled    = false
  certificate = routeros_system_certificate_acme.cloud.name
}

# An authority that requires external account binding (EAB). The key is not stored in the plan or state.
variable "eab_key" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "routeros_system_certificate_acme" "public" {
  name                   = "public-name"
  domain_names           = ["router.example.com"]
  directory_url          = "https://acme.example.com/directory"
  eab_kid                = "key-id-1"
  eab_key_b64            = var.eab_key
  eab_key_b64_wo_version = 1

  # Change the text to renew the certificate now.
  renewal_trigger = "2026-12-30"

  timeouts {
    create = "5m"
  }
}
