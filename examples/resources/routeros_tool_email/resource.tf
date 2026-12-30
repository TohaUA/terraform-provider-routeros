variable "smtp_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "routeros_tool_email" "settings" {
  server              = "smtp.example.com"
  port                = "587"
  tls                 = "starttls"
  from                = "router@example.com"
  user                = "router@example.com"
  password            = var.smtp_password
  password_wo_version = 1
}
