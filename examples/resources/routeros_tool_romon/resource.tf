variable "romon_secret" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "routeros_tool_romon" "settings" {
  enabled            = true
  secrets            = var.romon_secret
  secrets_wo_version = 1
}
