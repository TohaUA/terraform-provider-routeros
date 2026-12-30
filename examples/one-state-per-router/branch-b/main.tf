terraform {
  required_version = ">= 1.11"

  required_providers {
    routeros = {
      source  = "TohaUA/routeros"
      version = "= 2.21.0"
    }
  }

  backend "s3" {
    bucket       = "example-router-state"
    key          = "routers/branch-b/terraform.tfstate"
    region       = "eu-central-1"
    use_lockfile = true
  }
}

provider "routeros" {
  hosturl  = "https://branch-b.example"
  username = "terraform"
}

module "router" {
  source = "../modules/router"

  monitoring_address = "192.0.2.20"
}
