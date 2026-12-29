resource "routeros_file" "test" {
  name     = "test"
  contents = "This is a test"
}

# A file that holds a secret. The value is not stored in the plan or state.
variable "api_token" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "routeros_file" "token" {
  name                = "token.txt"
  contents_wo         = var.api_token
  contents_wo_version = 1
}
