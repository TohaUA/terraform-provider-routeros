action "routeros_interface_wifi_radio_provision" "office" {
  config {
    radio_macs = ["02:00:00:00:01:0A", "02:00:00:00:01:0B"]
  }
}

resource "routeros_wifi_configuration" "office" {
  name    = "office"
  ssid    = "office"
  country = "Netherlands"
  mode    = "ap"
}

resource "routeros_wifi_provisioning" "office" {
  action               = "create-dynamic-enabled"
  master_configuration = routeros_wifi_configuration.office.name
}

# Provisions the radios when the provisioning rule changes, and once when Terraform creates this resource.
resource "terraform_data" "provision_office" {
  triggers_replace = [
    routeros_wifi_provisioning.office.action,
    routeros_wifi_provisioning.office.master_configuration,
  ]

  lifecycle {
    action_trigger {
      events  = [after_create]
      actions = [action.routeros_interface_wifi_radio_provision.office]
    }
  }
}
