---
page_title: "Layer-2 MAC bootstrap security and two-stage workflow"
---

# Layer-2 MAC bootstrap security and two-stage workflow

A new router may have no IP address, so the provider cannot reach it. The bootstrap uses layer 2 once to change that: it
finds the router, logs in over MAC-Telnet, adds an IPv4 address, creates a TLS certificate and enables the HTTPS REST API.
Everything else goes over TLS.

~> **Status: experimental.** CI runs it against RouterOS CHR, a virtual machine. It is not tested on RouterOS hardware.

Use it only on a **trusted, isolated segment**: one cable between the computer and the router, or a VLAN of its own.

## Security model

- **The login does not send the password.** MAC-Telnet uses a challenge and response (EC-SRP5).
- **Everything after the login is clear text without integrity protection.** This includes the commands, their output and the
  certificate fingerprint. A host on the segment can read and change them.
- **Nothing proves that the other side is the router.** Another host can answer for its MAC address, and MNDP answers can be
  forged. A fingerprint that came over layer 2 is only as trustworthy as the segment.
- **An explicit opt-in is needed.** Without `allow_insecure_l2 = true` (`--allow-insecure-l2`) the bootstrap sends nothing.
  With it, every plan and every run shows a warning. The discovery needs no opt-in.
- **The bootstrap script contains no secrets.** It creates no users and sets no passwords or keys. The router generates the
  private key of the certificate and keeps it.
- **The password is a write-only argument.** Terraform stores it neither in the plan nor in the state. The logs do not
  contain it. With `--unsafe-raw-debug`, the command-line tool dumps all packets. The dump does not contain the login
  password, but it contains everything that you type in `shell`.

### Check the fingerprint

If the certificate already exists, read its fingerprint over another channel and pass it as `expected_tls_fingerprint`. The
bootstrap compares it before the first change. If it does not match, the bootstrap stops, and the router stays as it is.

A new router has no certificate yet, so there is nothing to pass. Do this instead, in this order:

1. Run the bootstrap. It returns `tls_fingerprint`.
2. Compare it with the fingerprint that the router shows over another channel, for example with
   `/certificate/print detail` on the serial console.
3. Only if they match, use it as `tls_fingerprint` of the provider in stage 2.
4. Change the admin password over this connection. Not earlier: the new password could go to an impostor.

## Requirements

- The router should run RouterOS 7.25 or later. Older versions are not tested.
- The computer must run Linux or macOS. On other systems, such as Windows and FreeBSD, the discovery and the bootstrap stop
  with an error.
- The computer needs a network interface on the segment of the router. If the discovery reports that UDP port 5678 is in
  use, close WinBox and other programs that use this port.
- The computer must be able to reach the new router address, because the bootstrap checks the REST API at the end. Usually
  this means an IPv4 address in the same network.
- Linux 5.7 and later let a process without root bind its socket to an interface. On an older kernel, such a process can only
  use an interface that has an IPv4 address. For another interface, run it as root or give it the `CAP_NET_RAW` capability:
  `sudo setcap cap_net_raw+ep <binary>`.
- Use a RouterOS user of the group `full`, such as the default `admin`. The `telnet` policy alone is not enough: the
  bootstrap changes the configuration, and with `expected_tls_fingerprint` it also logs in to the REST API.
- The [MAC server](https://manual.mikrotik.com/docs/management-tools/mac-server/) of the router must allow the interface. The
  default configuration allows only the interface list `LAN`. A router without the default configuration allows all.

## Stage 1: layer-2 bootstrap

Find the MAC address of the router first. MNDP answers can be forged, so compare the address with the sticker on the router
and write it into the configuration. Do not take it from the data source.

```terraform
provider "routeros" {}

data "routeros_mndp_neighbors" "lab" {
  interface = "eth0"
  timeout   = "5s"
}

# The uptime changes with every plan, so it is left out.
output "discovered_neighbors" {
  value = [for n in data.routeros_mndp_neighbors.lab.neighbors : {
    mac_address = n.mac_address
    identity    = n.identity
    interface   = n.interface_name
  }]
}
```

Then run the bootstrap. Keep it in a root module of its own.

```terraform
terraform {
  required_version = ">= 1.11.0"
  required_providers {
    routeros = {
      source = "TohaUA/routeros"
    }
  }
}

# The router has no IP address yet, so the provider gets no hosturl.
provider "routeros" {}

variable "l2_interface" {
  type        = string
  description = "Interface of this computer on the isolated segment of the router."
}

variable "router_mac" {
  type        = string
  description = "MAC address of the router interface on that segment, checked against the router."
}

variable "bootstrap_password" {
  type        = string
  sensitive   = true
  ephemeral   = true
  default     = ""
  description = "Current password of the admin user."
}

# This is for a router without the default configuration. With it, ether2 is a port of the bridge, and the bridge usually has
# this address already: use target_interface = "bridge" then.
resource "routeros_mac_bootstrap" "router" {
  interface           = var.l2_interface
  mac_address         = var.router_mac
  address             = "192.168.88.1/24"
  target_interface    = "ether2"
  username            = "admin"
  password            = var.bootstrap_password
  password_wo_version = 1

  # The session after the login is clear text, and nothing proves that the other side is the router.
  allow_insecure_l2 = true
}

output "router_address" {
  value = routeros_mac_bootstrap.router.router_address
}

# Compare it with the fingerprint that the router shows over another channel before you use it in stage 2.
output "tls_fingerprint" {
  value = routeros_mac_bootstrap.router.tls_fingerprint
}
```

`ROS_HOSTURL` must not be set in this stage. With a `hosturl`, the provider tries to connect to that router.

At the first login a router can ask questions. The bootstrap skips the software license, sets no password and keeps the
default configuration.

A second run changes nothing: it keeps the address and the certificate with the given name. Later plans do not use layer 2.
`terraform destroy` only removes the resource from the state. The address, the certificate and the services stay on the
router.

### Without Terraform

The same steps are available as a command-line tool. It is not part of the releases. Build it from a checkout of the
repository:

```shell
go build ./cmd/routeros-macboot
./routeros-macboot discover --interface eth0
./routeros-macboot bootstrap --interface eth0 --mac 54:05:AB:01:02:03 \
  --address 192.168.88.1/24 --target-interface ether2 --allow-insecure-l2
```

It reads the router password from `ROS_PASSWORD`. If the variable is not set, it asks for the password. An empty password is
allowed. `./routeros-macboot shell` opens a terminal on the router to look for problems. It also needs `--interface`, `--mac`
and `--allow-insecure-l2`.

## Stage 2: configuration over TLS and layer-2 lockdown

Stage 2 connects over HTTPS and accepts only the certificate with the fingerprint of stage 1. It turns off MAC-Telnet,
MAC-WinBox, MAC ping and neighbor discovery. If the HTTPS connection breaks later, WinBox can no longer connect by MAC
address.

```terraform
terraform {
  required_version = ">= 1.11.0"
  required_providers {
    routeros = {
      source = "TohaUA/routeros"
    }
  }
}

variable "router_address" {
  type        = string
  description = "Output router_address of stage 1."
}

variable "tls_fingerprint" {
  type        = string
  description = "Output tls_fingerprint of stage 1, compared with the router over another channel."
}

variable "admin_password" {
  type        = string
  sensitive   = true
  ephemeral   = true
  description = "Current password of the admin user."
}

# The provider accepts only the certificate with this fingerprint.
provider "routeros" {
  hosturl         = "https://${var.router_address}"
  username        = "admin"
  password        = var.admin_password
  tls_fingerprint = var.tls_fingerprint
}

# Turn off MAC-Telnet, MAC-WinBox, MAC ping and neighbor discovery.
resource "routeros_tool_mac_server" "lockdown" {
  allowed_interface_list = "none"
}

resource "routeros_tool_mac_server_winbox" "lockdown" {
  allowed_interface_list = "none"

  # "all" is the current list of a router without the default configuration. With that configuration it is "LAN".
  lockout_ack = "mac-winbox:all->none"
}

resource "routeros_tool_mac_server_ping" "lockdown" {
  enabled = false
}

resource "routeros_ip_neighbor_discovery_settings" "lockdown" {
  discover_interface_list = "none"
}
```

The provider refuses to turn off MAC-WinBox without `lockout_ack`, because MAC-WinBox may be the last way to the router. The
value contains the current interface list. The example is for a router without the default configuration, where the list is
`all`. For another list, the error shows the value to use.
