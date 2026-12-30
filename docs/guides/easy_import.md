---
page_title: "Import existing RouterOS configuration"
---

# Import existing RouterOS configuration

Use import to adopt a RouterOS object into an existing Terraform root. Follow
the [installation instructions](https://github.com/TohaUA/terraform-provider-routeros#installing-the-provider),
initialize the root, and confirm its backend key and provider endpoint before
importing. Import binds the object to the resource address in that root's state.

## Import a static firewall address-list entry

Declare the destination resource with values that match the object already
on the router.

```terraform
resource "routeros_ip_firewall_addr_list" "monitoring" {
  address = "192.0.2.10"
  list    = "monitoring"
}
```

List the existing rows and their IDs in RouterOS Terminal.

```routeros
/ip/firewall/address-list/print show-ids
```

Match both the list name and address. Choose the static entry and substitute its
`.id` for `*A`. Quote the ID so the shell passes the asterisk literally.

```sh
terraform import routeros_ip_firewall_addr_list.monitoring '*A'
terraform plan
```

The plan should show no changes when the configuration matches, or only changes
you intend to make. Resolve any unexpected replacement or deletion before
applying. Terraform expects each remote object to be bound to one state
address. If the address is already bound, inspect it before proceeding.

## Import by a unique field

Resources that use the shared importer can accept a `field=value` lookup.
For example, the same address-list entry can be found by address when that
address occurs only once in the menu.

```sh
terraform import routeros_ip_firewall_addr_list.monitoring 'address=192.0.2.10'
```

Choose one import method. The lookup must return exactly one row. An address
can appear in several lists, so use the RouterOS ID when a lookup is ambiguous.
Check the reference page for resources with a custom importer.
[Firewall address-list reference](../resources/ip_firewall_addr_list.md)

## Import by identity

With Terraform 1.12 or later, an `import` block can name the object by its identity instead of an ID. Resources with a
list resource have one, see the next section. It is `id`, the RouterOS `.id`, for an object, and `path`, the menu, for a
resource that manages the settings of a menu.

```terraform
import {
  to = routeros_ip_firewall_addr_list.monitoring
  identity = {
    id = "*A"
  }
}

import {
  to = routeros_snmp.settings
  identity = {
    path = "/snmp"
  }
}
```

A state from a provider version without identities needs no change, and a normal plan stays empty. A drift check with
`terraform plan -refresh-only -detailed-exitcode` returns 2 for these resources, although it prints "No changes", until
one `terraform apply` has stored the identities.

## Find objects with terraform query

Terraform 1.14 or later can list existing objects of [these resources](../index.md#compatibility). Describe them in a
file such as `find.tfquery.hcl`, next to the provider configuration.

```terraform
list "routeros_ip_firewall_addr_list" "monitoring" {
  provider = routeros

  config {
    filter = { list = "monitoring" }
  }
}
```

`terraform query` prints what it finds, but at most 100 objects, and it does not say when there are more. Add
`limit = 1000` to the `list` block, next to `provider`, for a longer list. This command also writes the `resource` and
`import` blocks:

```sh
terraform query -generate-config-out=generated.tf
```

Review the file, delete the objects that Terraform should not manage, and run `terraform plan`. The file has no secrets:
add those yourself. [Firewall address-list query reference](../list-resources/ip_firewall_addr_list.md)

## Bulk discovery and adoption

The repository's SSH-based importer can inspect supported menus and produce
candidate configuration. Review that output and choose the resource addresses
before importing into the intended root. Write-only inputs require separate
secret configuration when Terraform should manage them.
[Importer tool](https://github.com/TohaUA/terraform-provider-routeros/tree/main/tools/importer) · [Write-only inputs](write_only_secrets.md)
