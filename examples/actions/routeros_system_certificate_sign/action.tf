action "routeros_system_certificate_sign" "root_ca" {
  config {
    certificate = "root-ca"
    ca_crl_host = "192.168.88.1"
  }
}

# Without a "sign" block, the resource creates only the template.
resource "routeros_system_certificate" "root_ca" {
  name        = "root-ca"
  common_name = "root-ca"
  key_usage   = ["key-cert-sign", "crl-sign"]

  lifecycle {
    action_trigger {
      events  = [after_create]
      actions = [action.routeros_system_certificate_sign.root_ca]
    }
  }
}
