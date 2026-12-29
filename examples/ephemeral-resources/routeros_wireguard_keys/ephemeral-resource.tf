# Set ROS_PASSWORD in the environment, or a password for each router in a sensitive variable.
provider "routeros" {
  alias    = "left"
  hosturl  = "https://left.example"
  username = "terraform"
}

provider "routeros" {
  alias    = "right"
  hosturl  = "https://right.example"
  username = "terraform"
}

locals {
  # Increase these to replace the keys, together or one at a time.
  private_key_version   = 1
  preshared_key_version = 1
}

ephemeral "routeros_wireguard_keys" "tunnel" {
  provider = routeros.left
  number   = 2
}

resource "routeros_interface_wireguard" "left" {
  provider               = routeros.left
  name                   = "wg-right"
  listen_port            = 13231
  private_key            = ephemeral.routeros_wireguard_keys.tunnel.keys[0].private
  private_key_wo_version = local.private_key_version
}

resource "routeros_interface_wireguard" "right" {
  provider               = routeros.right
  name                   = "wg-left"
  listen_port            = 13231
  private_key            = ephemeral.routeros_wireguard_keys.tunnel.keys[1].private
  private_key_wo_version = local.private_key_version
}

resource "routeros_interface_wireguard_peer" "left" {
  provider                 = routeros.left
  interface                = routeros_interface_wireguard.left.name
  public_key               = routeros_interface_wireguard.right.public_key
  allowed_address          = ["10.0.0.2/32"]
  endpoint_address         = "right.example"
  endpoint_port            = "13231"
  preshared_key            = ephemeral.routeros_wireguard_keys.tunnel.keys[0].preshared
  preshared_key_wo_version = local.preshared_key_version
}

resource "routeros_interface_wireguard_peer" "right" {
  provider                 = routeros.right
  interface                = routeros_interface_wireguard.right.name
  public_key               = routeros_interface_wireguard.left.public_key
  allowed_address          = ["10.0.0.1/32"]
  endpoint_address         = "left.example"
  endpoint_port            = "13231"
  preshared_key            = ephemeral.routeros_wireguard_keys.tunnel.keys[0].preshared
  preshared_key_wo_version = local.preshared_key_version
}
