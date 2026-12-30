---
page_title: "Certificate rotation"
---

# Certificate rotation

This example creates a certificate with the [hashicorp/tls](https://registry.terraform.io/providers/hashicorp/tls/latest/docs)
provider and imports it into the router. `tls_locally_signed_cert` plans a new certificate when the old one has expired, or
`early_renewal_hours` before that. The rotation happens in the next `terraform apply`, so run it in that period.

- A new value of `cert_file_content` replaces the certificate on the router: Terraform removes the old one and imports the new
  one with its key. Check the services that use the certificate afterwards, for example `www-ssl`.
- Give the contents of the certificate and the key, not `cert_file_name` and `key_file_name` of `routeros_file` resources.
  RouterOS deletes these files after the import, so Terraform would create them again, and the same file name does not show
  that the certificate is new.
- `key_file_content` is write-only, but `tls_private_key` stores the keys in the state. Protect the state.

Original [issue](https://github.com/terraform-routeros/terraform-provider-routeros/issues/584)

## Example
```terraform
resource "tls_private_key" "ca_key" {
  algorithm = "RSA"
}

resource "tls_self_signed_cert" "ca_cert" {
  subject {
    common_name  = "testCA"
    organization = "test"
  }

  private_key_pem       = tls_private_key.ca_key.private_key_pem
  allowed_uses          = ["digital_signature", "cert_signing", "crl_signing"]
  validity_period_hours = 24 * 365 * 5
  is_ca_certificate     = true
}

resource "tls_private_key" "server_key" {
  algorithm = "RSA"
}

resource "tls_cert_request" "server_csr" {
  private_key_pem = tls_private_key.server_key.private_key_pem
  subject {
    common_name  = "mikrotik.example.com"
    organization = "test"
  }
}

resource "tls_locally_signed_cert" "server_cert" {
  cert_request_pem   = tls_cert_request.server_csr.cert_request_pem
  ca_private_key_pem = tls_private_key.ca_key.private_key_pem
  ca_cert_pem        = tls_self_signed_cert.ca_cert.cert_pem

  validity_period_hours = 24 * 90
  early_renewal_hours   = 24 * 30

  allowed_uses = [
    "key_encipherment",
    "digital_signature",
    "server_auth",
  ]
}

output "cert_serial_number_expected" {
  value = format("%x", tls_locally_signed_cert.server_cert.id)
}

resource "routeros_system_certificate" "server_cert" {
  name        = "server"
  common_name = tls_cert_request.server_csr.subject[0].common_name
  trusted     = false # The certificate is not an authority.

  # Increase this number to import the same certificate again.
  import_wo_version = 1

  import {
    cert_file_content = tls_locally_signed_cert.server_cert.cert_pem
    key_file_content  = tls_private_key.server_key.private_key_pem
  }
}

output "cert_serial_number_on_device" {
  value = routeros_system_certificate.server_cert.serial_number
}
```
