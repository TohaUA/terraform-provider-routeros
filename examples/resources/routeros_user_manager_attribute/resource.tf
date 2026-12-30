# User Manager already has many attributes, for example "Mikrotik-Group". Add only the ones that are missing.
resource "routeros_user_manager_attribute" "reply_message" {
  name         = "Reply-Message"
  packet_types = ["access-accept"]
  type_id      = 18
  value_type   = "string"
}
