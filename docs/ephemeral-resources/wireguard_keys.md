# routeros_wireguard_keys (Ephemeral Resource)
Generates key sets for WireGuard tunnels without storing them in the Terraform plan or state.

Ephemeral resources need Terraform 1.10 or later, and the write-only arguments that take the keys need Terraform 1.11
or later. Generating keys does not contact the router, but Terraform still needs a configured provider.

## Example Usage
This example connects two routers. Both keep their private key, and Terraform stores neither the private keys nor the
preshared key.

```terraform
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
  # Increase one of these at a time to replace the keys.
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
```

## Which key is in use

Terraform generates new keys in every plan and every apply. The router gets them only in an apply that creates the
resource or changes the version argument next to the key, `private_key_wo_version` or `preshared_key_wo_version`. The
keys generated in any other run are discarded, and the router keeps the ones it has.

- **Public key:** use `public_key` of the `routeros_interface_wireguard` resource, as in the example. RouterOS calculates
  it from the private key, so it always belongs to the key in use.
- **Preshared key:** both peers must receive it in the same apply, because the next apply has another one. If an apply
  creates or replaces only one of the two peers, or fails between them, the keys no longer match. Increase the version of
  both peers to give them a new common key.

## Replacing the keys

Replace the private keys with two applies. The tunnel is down between them, so do not manage a router through it.

1. Increase `private_key_wo_version` and apply. The interfaces get new private keys, but the peers still have the old
   public keys.
2. Apply again without changing anything. The peers get the new public keys.

To replace the preshared key, increase `preshared_key_wo_version` of both peers in a separate apply. If you increase
both versions together, a second apply is still needed to give the peers the new public keys. With an
`https://` host URL (REST), the first apply fails with "Provider produced inconsistent final plan" after it has changed
the interfaces. With an `apis://` or `api://` host URL, it succeeds without a hint that the peers still have the old
public keys.

## Limitations

- The `public` attribute cannot be assigned to `public_key` of `routeros_interface_wireguard_peer`, or to any other
  argument that Terraform stores. Terraform rejects that with "Invalid use of ephemeral value".
- For the same reason, the keys cannot be written to a file or an ordinary output for a device that Terraform does not
  manage. Generate the key on that device and set its public key on the peer.

## Moving from the managed resource

The attributes have the names they have in the [managed resource](../resources/wireguard_keys.md). Replace
`resource "routeros_wireguard_keys"` with this ephemeral resource, and `routeros_wireguard_keys` with
`ephemeral.routeros_wireguard_keys` in the write-only arguments that use it. Take public keys from the interface. While
the versions stay the same, the routers keep their keys. The old keys remain in earlier copies of the state, so replace
them after the move.

<!-- schema generated by tfplugindocs -->
## Schema

### Optional

- `number` (Number) The number of key sets, from 1 to 1000. Defaults to 1.

### Read-Only

- `keys` (Attributes List) The generated key sets. (see [below for nested schema](#nestedatt--keys))

<a id="nestedatt--keys"></a>
### Nested Schema for `keys`

Read-Only:

- `preshared` (String, Sensitive) Preshared key in base64. It is independent of the other two keys.
- `private` (String, Sensitive) Private key in base64.
- `public` (String) Public key in base64, calculated from the private key.
