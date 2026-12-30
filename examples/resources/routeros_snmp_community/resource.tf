variable "snmp_authentication_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

variable "snmp_encryption_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "routeros_snmp_community" "test" {
  authentication_password            = var.snmp_authentication_password
  authentication_password_wo_version = 1
  authentication_protocol            = "SHA256" # SHA-2 requires RouterOS 7.25.1+.
  comment                            = "Comment"
  disabled                           = true
  encryption_password                = var.snmp_encryption_password
  encryption_password_wo_version     = 1
  encryption_protocol                = "DES"
  name                               = "private"
  read_access                        = true
  security                           = "private"
  write_access                       = true
}

resource "routeros_snmp_community" "mything" {
  addresses = ["10.0.1.12", "10.10.0.129"]
  name      = "mything"
}
