resource "routeros_container_envs" "test_envs" {
  name  = "test_envs"
  key   = "TZ"
  value = "UTC"
}

# A secret, which is not stored in the plan or the state. It needs Terraform 1.11 or later.
variable "token" {
  type      = string
  ephemeral = true
}

resource "routeros_container_envs" "token" {
  name             = "test_envs"
  key              = "TOKEN"
  value_wo         = var.token
  value_wo_version = 1
}
