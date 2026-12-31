---
page_title: "Upgrade from v2.24.0: the move to terraform-plugin-framework"
---

# Upgrade from v2.24.0: the move to terraform-plugin-framework

In this release all 272 resources and 33 data sources move from `terraform-plugin-sdk/v2` to `terraform-plugin-framework`,
the current library for Terraform providers. Your state stays as it is, and so does nearly every configuration. An upgrade from
v2.24.0 is meant to give an **empty plan**, and the tests check exactly that, see [What was tested](#what-was-tested). The known
exceptions are in the points 1, 2 and 5 below, and `nat_events` of `routeros_ip_traffic_flow_ipfix`.

What changes is how some plans look, and what the state holds directly after an apply. A few fixes also change what a plan
does. Read the first section before you run `terraform apply`.

## Before the first apply

### 1. User Manager groups imported on RouterOS 7.26: users can be locked out

This concerns you if all of this is true:

- the router runs RouterOS 7.26,
- you imported a `routeros_user_manager_user_group` there with v2.24.0 or earlier, or somebody set the methods of a group on the
  router itself,
- `outer_auths` or `inner_auths` is missing in its configuration.

RouterOS 7.26 has new names for the login methods of a group, and v2.24.0 does not read them. So its plan was empty, although
the router had methods that the configuration did not. This release reads them. A missing argument means "no methods", so the
plan now **removes the methods, and the users of the group can no longer log in**.

Run `terraform plan` and look for a removal like this:

```text
  # routeros_user_manager_user_group.staff will be updated in-place
      - outer_auths = [
          - "eap-ttls",
          - "pap",
        ] -> null
      - inner_auths = [
          - "ttls-pap",
        ] -> null
```

Do not apply it. Copy the values into the configuration first, and set both arguments:

```terraform
resource "routeros_user_manager_user_group" "staff" {
  name        = "staff"
  outer_auths = ["eap-ttls", "pap"]
  inner_auths = ["ttls-pap"]
}
```

Then plan again. The group must no longer show a change.

On RouterOS 7.26, `eap-tls` and `eap-mschap2` stand for a method that is both allowed and offered. If the router has only one
of the two, the plan does not show the method, and a later change of the group can remove it. Compare with
`/user-manager/user/group/print` on the router.

### 2. Stopped containers: the first apply can start them

This concerns every `routeros_container` that is stopped on the router and does not have `running = false`. `running = true` is
the default, but v2.24.0 could not start a container on RouterOS 7.25 and later: each apply failed. This release can, so
**the next apply starts the container**.

- If the plan shows `running` as a change from `false` to `true`, the apply starts the container. Set `running = false` to keep
  it stopped.
- If v2.24.0 created the container and failed to start it, Terraform has marked it as tainted. The plan then shows a
  **replacement**: the container is deleted, created again with a new download of the image, and started. To keep the
  existing one, run `terraform untaint` for it first.

### 3. `count` and `for_each` on a value that is now unknown

Terraform needs to know the value of `count` and the keys of `for_each` in the plan. Two kinds of values that v2.24.0 showed
as known are now "(known after apply)":

- **A new object:** an argument that you do not set, if the router fills it in.
- **An update:** a value that follows an argument you change, even if it ends up the same. All of them are in the
  [table](#values-that-an-update-can-show-as-known-after-apply).

Such a plan stops with "Invalid count argument" or "Invalid for_each argument". Nothing is changed on the router.

This example worked with v2.24.0. Now it fails as soon as `address` changes, because `network` follows it:

```terraform
resource "routeros_ip_address" "lan" {
  address   = "192.168.20.1/24"
  interface = "bridge"
}

resource "routeros_ip_firewall_addr_list" "lan" {
  for_each = toset([routeros_ip_address.lan.network]) # the key is unknown in the plan
  list     = "lan"
  address  = each.value
}
```

Use keys that you write yourself. The values may be unknown:

```terraform
resource "routeros_ip_firewall_addr_list" "lan" {
  for_each = { lan = routeros_ip_address.lan.network }
  list     = "lan"
  address  = each.value
}
```

A new key is a new address in Terraform, so add a [`moved` block](https://developer.hashicorp.com/terraform/language/moved) if
the object exists already. For an argument that is not set, the fix is to set it: a configured value is always known.

### 4. A replacement that comes from an unknown value

Some arguments replace their object when they change. If such an argument gets its value from an attribute in the table, an
update of the first object can now plan a **replacement of the second one**, also when the value stays the same in the end.
Example: `subject_alt_name` of a `routeros_system_certificate` that contains the address of a `routeros_ipv6_address`, when
`from_pool` of the address changes.

The upgrade itself does not cause this, only a later change of the first object. Look for `must be replaced` and
`# forces replacement` in each plan. If the replacement is not wanted, write the value into the configuration instead of the
reference.

### 5. Outputs with a whole object

Some resources have new attributes. An output that holds such a resource as a whole, and not a single attribute of it, changes:

- `routeros_interface_ethernet_pon` has its first **sensitive** attributes now. An output with the whole object, or with a map of
  such objects, stops the plan with "Output refers to sensitive values", on every RouterOS version. Give the
  output only the attributes that you need, or set `sensitive = true`.
- For the other resources, and for the `mangle` rules of the data source `routeros_ipv6_firewall`, the first plan adds the new
  attributes to the output. Nothing changes on the router. The resources are `routeros_interface_wifi_network`,
  `routeros_interface_wifi_radio_settings`, `routeros_ipv6_firewall_mangle`, `routeros_wifi_access_list`,
  `routeros_wifi_datapath` and `routeros_wifi_steering`.

```terraform
output "pon" {
  # value = routeros_interface_ethernet_pon.uplink # fails now
  value = {
    name   = routeros_interface_ethernet_pon.uplink.name
    status = routeros_interface_ethernet_pon.uplink.status
  }
}
```

### 6. Upgrade step by step

1. Make a backup of the state. The format of the state does not change, but no test covers the way back to v2.24.0.
2. With v2.24.0, run `terraform plan` and apply what is open, until the plan is empty or shows only changes that v2.24.0 cannot
   finish, such as the start of a container. This matters most for objects that you have just imported: v2.24.0 itself
   updates some arguments in the first apply after an import, for example `comment`, the `_wo_version` arguments and the
   blocks of a BGP connection. If you upgrade before that apply, you see these changes in the first plan of this release.
3. Change the provider version and run `terraform init -upgrade`.
4. Run `terraform plan` with the normal refresh, not with `-refresh=false`. The refresh repairs values that v2.24.0 could store
   wrongly, such as the ID of `routeros_move_items` after a failed move to another table. Without it, the first plan can also
   **replace** a `routeros_container` whose image v2.24.0 stored with the name of the registry.
5. If the plan is not empty, compare it with the points above and with the next section before you apply it.

A configuration that showed a change in every plan with v2.24.0 can still do so. Not every such case is fixed.

## What behaves differently

### For all resources

- **The state holds what you configured until the next refresh.** RouterOS stores some values in another form. v2.24.0 took that form
  into the state directly after an apply. Now it comes with the next refresh. An example is `public_key` of a
  `routeros_interface_wireguard_peer` with spaces around it. The next plan still shows no change of the resource, but an output
  with such a value can change.
- **A removed argument can be null in the state**, where it was `""`, `0` or `false`. If an expression needs a value, use
  `coalesce()` or compare with `null`. For example, `basic` of `routeros_capsman_rates` is null after its removal, and an empty
  set after the next refresh.
- **A read-only value that is not in the table keeps its old value until the next refresh**, also if an update changed it on
  the router. Counters and states that change on their own are examples. This also concerns `dns_name`, `public_address`,
  `public_address_ipv6` and `warning` of `routeros_ip_cloud`. `dns_name` is left out
  of the table on purpose: an unknown name would plan a new certificate in `routeros_system_certificate_acme`.

- **After an update that the router refused, the state keeps the arguments that you removed.** The next plan removes them again, also
  with `-refresh=false`. v2.24.0 forgot a removed text in this case, and also a refused change of the argument that selects the
  entry, such as `numbers` of `routeros_ip_service`.

### For data sources

The requests to the router and the entries that come back are the same as before. Only an expression that reads an
**argument** of a data source can get another value, because it is now what you configured:

- `filter` of `routeros_ip_services` no longer has an added `dynamic = "true"`.
- An argument that you set to `""` or `{}` has this value. In v2.24.0 it was null.

### For single resources

| resource | what changes |
|---|---|
| `routeros_user_manager_user_group` | On RouterOS 7.26, a change of the methods that was made on the router now shows in the plan. |
| `routeros_user_manager_user_profile` | A change of `profile` or `user` now replaces the entry. In v2.24.0 every such update failed. **The time that the user had left is lost, and an expired user gets access again.** A new `name` of the profile or of the user does the same to an entry that refers to it. To avoid that, apply the new name alone first, with `-target`. This step is not tested. |
| `routeros_user_manager_profile` | `validity = "30d"` and an empty `name_for_users` no longer show a change in every plan. |
| `routeros_system_clock` | After an import, the first `date` or `time` that you add is stored in the state with a warning, and **not written to the router**. v2.24.0 wrote it if another argument had been updated in between. To set the clock, change the value once more. |
| `routeros_routing_bgp_vpn` | A block with only `route_targets = []` now clears the list on the router, and `filter_chain = ""` in a block is now sent as an empty value. v2.24.0 sent nothing for either. |
| `routeros_routing_bgp_vpn`, `routeros_routing_bgp_evpn` | An empty list of route targets no longer shows a change in every plan. |
| `routeros_routing_table` | The state no longer gets a wrong `fib = false` after a create over REST or an update over the native API. The table on the router was always right. |
| `routeros_container` | Containers now start and stop on RouterOS 7.25 and later, see [point 2](#2-stopped-containers-the-first-apply-can-start-them). A container with a health check counts as running, also if it is unhealthy. An update or a destroy waits for a running download of the image first. A destroy waits at most for its timeout, one minute by default. |
| `routeros_container` | An image name with and without the registry of `routeros_container_config` now means the same image and no longer plans a replacement. If the URL of the registry has a path, an **imported** container can still show one. Check the first plan after such an import. |
| `routeros_container`, `routeros_container_config`, `routeros_container_mounts` | `root_dir`, `layer_dir`, `tmpdir`, `src` and `dst` mean the same path with and without a slash at the start or the end. They no longer show a change in every plan. |
| `routeros_container` | The documentation of `tmpfs` was wrong. The form is `directory:size:mode`, for example `/tmp:67108864:01777`. With the old `size@directory`, the container has no temporary file system at the wanted directory. A short form such as `/tmp:64M:01777` works too. Always write the mode, with a leading zero. |
| `routeros_ip_firewall_connection_tracking`, `routeros_ip_cloud` | `loose_tcp_tracking` and `update_time` with `yes` or `no` no longer show a change in every plan. |
| `routeros_ip_cloud` | `ddns_enabled` can be left out. In v2.24.0 every update without it failed, because RouterOS refuses an empty value. If you remove it, the router keeps its value. With `auto`, DDNS is on only while Back To Home is enabled. |
| `routeros_ip_ipsec_peer` | An `address` without a prefix length, or in another form of the same IPv6 address, no longer shows a change in every plan. |
| `routeros_ip_dhcp_relay` | `delay_threshold = "0s"` is the same as `none` and no longer shows a change in every plan. |
| `routeros_ip_hotspot_user_profile` | `add_mac_cookie = false` now works together with `mac_cookie_timeout`. RouterOS turns the cookie on when it gets a timeout, so the provider does not send the timeout together with `add_mac_cookie = false`. A new timeout without `add_mac_cookie` still turns the cookie on. |
| `routeros_ipv6_address` | Without `advertise`, the second apply no longer turns it off for a /64. If you change the address to another prefix length, the plan shows `advertise` going off, because RouterOS refuses the change otherwise. If the plan does not know the new address yet, or if the length comes from the pool, set `advertise = false` yourself. |
| `routeros_interface_ethernet_switch` (`cpu_flow_control`), `routeros_ip_dhcp_server` (`allow_dual_stack_queue`, `conflict_detection`, `use_framed_as_classless`), `routeros_ip_dhcp_server_lease` (`allow_dual_stack_queue`), `routeros_ip_dns_forwarders` (`verify_doh_cert`), `routeros_ip_hotspot_user_profile` (`add_mac_cookie`), `routeros_ip_upnp` (`show_dummy_rule`), `routeros_ipv6_dhcp_client` (`rapid_commit`), `routeros_ipv6_dhcp_server` (`allow_dual_stack_queue`), `routeros_queue_type` (`fq_codel_ecn`), `routeros_system_logging_action` (`remember`) | These are on by default. A configuration without the argument no longer turns it off, also not after `reset_removed_attributes` set it back. **If you remove `true`, the router now keeps it on.** v2.24.0 turned it off. To turn it off, set `false`. |
| `routeros_app` | A new `yaml` for an enabled App now works. RouterOS disables the App for the change, and the provider enables it again. v2.24.0 left it disabled and ended with a timeout. |
| `routeros_app` | An update sends only the settings that you configured. In v2.24.0, RouterOS refused the updates of a catalog App. |
| `routeros_app` | With `cleanup_on_destroy = true`, **a destroy now really deletes the App and its data**. In v2.24.0 it failed after 5 minutes if the App had run, and the App stayed on the router. |
| `routeros_ip_traffic_flow_ipfix` | A configuration without `nat_events` no longer shows a change in every plan. The default is now `false`. If somebody turned it on at the router, the plan shows `true` to `false` once, and the apply **turns it off**. In v2.24.0 such an apply had no effect. |
| `routeros_interface_ipip` | With an `ipsec_secret` and `reset_removed_attributes`, removing `allow_fast_path = false` now stops with an error before anything is sent. In v2.24.0 the router refused the same apply. Keep `allow_fast_path = false`. |
| `routeros_interface_ethernet_switch` | A `name` that does not exist on the router is now an error. v2.24.0 reported success and stored nothing. |
| `routeros_interface_vrrp` | With `group_master = "none"` or `group_authority = "none"`, that argument shows "(known after apply)" in every update. The router gets the same values as before, and without another change the plan is empty. |
| `routeros_ipv6_address` | With a prefix in `address` and `eui_64 = true`, a move to another interface keeps the old address in the state until the next refresh. |
| `routeros_container` | The former and the new name of an argument (`mounts` and `mountlists`, `envlist` and `envlists`, `cmd` and `cmd_args`, `entrypoint` and `entrypoint_args`) are both in the state. After an update of one, the other keeps its old value until the next refresh. |

## Values that an update can show as "(known after apply)"

An update shows the attribute as "(known after apply)" if it changes one of the arguments in the last column. The state then has
the value of the router directly after the apply, if the router reports one. A value that you configure stays known.

People most often refer to the network and the address of an IP address, the MAC address and the MTU of an interface, and
names and IDs. Check these first.

| resource | attribute | when this changes |
|---|---|---|
| `routeros_app` | `running`, `status`, `interface`, `ip_address`, `ui_url`, `default_credentials`, `variables_to_use_in_environment`, `app_size`, `data_size`, `cpu_usage`, `memory_current` | any argument except `name`, `cleanup_on_destroy` and `wait_for_running` |
| `routeros_app` | `name`, `category`, `default_network`, `description`, `project_page` | `yaml` |
| `routeros_app_cleanup`, `routeros_app_restart`, `routeros_app_update` | `result_json` | `arguments`, `numbers`, `triggers` |
| `routeros_app_settings` | `assumed_download_path` | `disk`, `download_path`, `media_path` |
| `routeros_app_settings` | `assumed_lan_bridge` | `lan_bridge` |
| `routeros_app_settings` | `assumed_media_path` | `disk`, `media_path` |
| `routeros_app_settings` | `assumed_router_ip` | `router_ip` |
| `routeros_capsman_interface` | `master` | `master_interface` |
| `routeros_container` | `status`, `healthcheck_status`, `memory_current`, `restart_count` | any argument |
| `routeros_container` | `arch`, `check_update_result`, `image_id`, `os`, `tag` | `repull_triggers` |
| `routeros_file` | `id`, `contents`, `creation_time`, `last_modified`, `package_architecture`, `package_built_time`, `package_name`, `package_version`, `size`, `type` | `name` |
| `routeros_interface_6to4`, `routeros_interface_bridge`, `routeros_interface_eoip`, `routeros_interface_eoipv6`, `routeros_interface_gre`, `routeros_interface_gre6`, `routeros_interface_ipip` | `actual_mtu` | `mtu` |
| `routeros_interface_bonding` | `mac_address` | `forced_mac_address`, `slaves` |
| `routeros_interface_bridge` | `mac_address` | `admin_mac`, `auto_mac` |
| `routeros_interface_bridge_host` | `invalid` | `bridge`, `disabled`, `interface`, `vid` |
| `routeros_interface_bridge_port` | `port_id` | `bridge`, `disabled`, `interface`, `priority` |
| `routeros_interface_bridge_port` | `designated_bridge`, `designated_bridge_id`, `designated_cost`, `designated_port_id`, `designated_port_number`, `last_topology_change`, `role` | `bridge`, `disabled`, `edge`, `interface`, `internal_path_cost`, `path_cost`, `point_to_point`, `priority`, `restricted_role` |
| `routeros_interface_bridge_port` | `forwarding` | `auto_isolate`, `bridge`, `disabled`, `edge`, `interface`, `internal_path_cost`, `path_cost`, `point_to_point`, `priority`, `restricted_role` |
| `routeros_interface_bridge_port` | `learning` | `auto_isolate`, `bridge`, `disabled`, `edge`, `interface`, `internal_path_cost`, `learn`, `path_cost`, `point_to_point`, `priority`, `restricted_role` |
| `routeros_interface_bridge_port` | `edge_port`, `edge_port_discovery` | `bridge`, `disabled`, `edge`, `interface` |
| `routeros_interface_bridge_port` | `hw_offload`, `hw_offload_group` | `bridge`, `disabled`, `horizon`, `hw`, `interface`, `tag_stacking` |
| `routeros_interface_bridge_port` | `inactive`, `sending_rstp`, `status` | `bridge`, `disabled`, `interface` |
| `routeros_interface_bridge_port` | `external_fdb_status` | `bridge`, `disabled`, `interface`, `learn` |
| `routeros_interface_bridge_port` | `actual_path_cost`, `root_path_cost` | `bridge`, `disabled`, `interface`, `path_cost` |
| `routeros_interface_bridge_port` | `point_to_point_port` | `bridge`, `disabled`, `interface`, `point_to_point` |
| `routeros_interface_bridge_port` | `hw` | `disabled` |
| `routeros_interface_bridge_settings` | `bridge_fast_path_active` | `allow_fast_path`, `use_ip_firewall` |
| `routeros_interface_bridge_vlan` | `current_tagged`, `current_untagged` | `bridge`, `disabled`, `tagged`, `untagged`, `vlan_ids` |
| `routeros_interface_eoip`, `routeros_interface_eoipv6`, `routeros_interface_ethernet`, `routeros_interface_pwr_line`, `routeros_interface_vxlan` | `loop_protect_status` | `loop_protect` |
| `routeros_interface_ethernet` | `running` | `disable_running_check`, `disabled` |
| `routeros_interface_ethernet_switch_port` | `id`, `default_vlan_id`, `invalid`, `l3_hw_offloading`, `mirror_ingress_target`, `running`, `switch`, `vlan_header`, `vlan_mode` | `name` |
| `routeros_interface_ethernet_switch_port_isolation` | `id`, `invalid`, `switch` | `name` |
| `routeros_interface_ethernet_switch_rule` | `invalid` | `disabled`, `dscp`, `dst_address`, `dst_address6`, `dst_mac_address`, `dst_port`, `flow_label`, `mac_protocol`, `ports`, `protocol`, `src_address`, `src_address6`, `src_mac_address`, `src_port`, `switch`, `traffic_class`, `vlan_header`, `vlan_id`, `vlan_priority` |
| `routeros_interface_ethernet_switch_rule_reset_counters`, `routeros_interface_ethernet_switch_rule_reset_counters_all`, `routeros_ip_cloud_back_to_home_file_settings_remove_certificate` | `result_json` | `arguments`, `triggers` |
| `routeros_interface_lte` | `id`, `allow_roaming`, `apn_profiles`, `default_name`, `disabled`, `inactive`, `mtu`, `network_mode`, `running`, `sms_protocol`, `sms_read` | `name` |
| `routeros_interface_lte_run_modem_update` | `result_json`, `status` | `arguments`, `triggers` |
| `routeros_interface_lte_settings` | `external_antenna_selected` | `external_antenna` |
| `routeros_interface_macvlan`, `routeros_interface_vxlan` | `l2mtu` | `interface` |
| `routeros_interface_vlan` | `l2mtu` | `interface`, `mtu` |
| `routeros_interface_vlan` | `mac_address` | `forced_mac_address`, `interface` |
| `routeros_interface_vrrp` | `mac_address` | `v3_protocol`, `version`, `vrid` |
| `routeros_interface_vrrp` | `mtu` | `interface` |
| `routeros_interface_vxlan` | `hw_offloaded` | `hw` |
| `routeros_interface_w60g` | `id`, `arp`, `arp_timeout`, `disabled`, `frequency`, `isolate_stations`, `l2mtu`, `mac_address`, `mode`, `mtu`, `put_stations_in_bridge`, `region`, `running`, `scan_list`, `ssid`, `tx_sector` | `name` |
| `routeros_interface_wireguard_peer` | `current_endpoint_address`, `current_endpoint_port` | `endpoint_address`, `endpoint_port` |
| `routeros_ip_address` | `network` | `address` |
| `routeros_ip_address` | `actual_interface`, `slave`, `vrf` | `interface` |
| `routeros_ip_address`, `routeros_ip_arp`, `routeros_ip_dhcp_client`, `routeros_ip_dhcp_relay`, `routeros_ip_dhcp_server`, `routeros_ip_hotspot`, `routeros_ipv6_address`, `routeros_ipv6_dhcp_client`, `routeros_ipv6_dhcp_server`, `routeros_ipv6_neighbor_discovery` | `invalid` | `disabled`, `interface` |
| `routeros_ip_arp` | `complete`, `status` | `address`, `disabled`, `interface`, `mac_address` |
| `routeros_ip_cloud` | `status` | `back_to_home_vpn`, `ddns_enabled` |
| `routeros_ip_dhcp_client` | `status` | `add_default_route`, `disabled`, `interface` |
| `routeros_ip_dhcp_client_option`, `routeros_ip_dhcp_server_option`, `routeros_ipv6_dhcp_client_option`, `routeros_ipv6_dhcp_server_option` | `raw_value` | `value` |
| `routeros_ip_dhcp_server_lease` | `blocked` | `block_access` |
| `routeros_ip_dhcp_server_lease` | `status` | `address`, `client_id`, `disabled`, `mac_address`, `server` |
| `routeros_ip_firewall_addr_list`, `routeros_ipv6_firewall_addr_list` | `dynamic` | `timeout` |
| `routeros_ip_firewall_connection_tracking` | `active_ipv4`, `active_ipv6` | `enabled` |
| `routeros_ip_firewall_filter`, `routeros_ip_firewall_mangle`, `routeros_ip_firewall_nat`, `routeros_ip_firewall_raw`, `routeros_ipv6_firewall_filter`, `routeros_ipv6_firewall_mangle`, `routeros_ipv6_firewall_nat` | `invalid` | `disabled`, `in_bridge_port`, `in_bridge_port_list`, `in_interface`, `in_interface_list`, `out_bridge_port`, `out_bridge_port_list`, `out_interface`, `out_interface_list` |
| `routeros_ip_firewall_mangle`, `routeros_ipv6_firewall_mangle` | `passthrough` | `action` |
| `routeros_ip_hotspot_service_port` | `id`, `disabled`, `ports` | `name` |
| `routeros_ip_hotspot_walled_garden_ip` | `invalid` | `disabled`, `server` |
| `routeros_ip_ipsec_peer` | `responder` | `address`, `passive` |
| `routeros_ip_ipsec_policy` | `active`, `invalid` | `disabled`, `dst_address`, `peer`, `src_address`, `template`, `tunnel` |
| `routeros_ip_route`, `routeros_ipv6_route` | `immediate_gw` | `blackhole`, `disabled`, `gateway`, `target_scope` |
| `routeros_ip_route`, `routeros_ipv6_route` | `active`, `ecmp`, `inactive` | `blackhole`, `check_gateway`, `disabled`, `distance`, `dst_address`, `gateway`, `pref_src`, `routing_table`, `scope`, `target_scope` |
| `routeros_ip_route`, `routeros_ipv6_route` | `hw_offloaded` | `blackhole`, `check_gateway`, `disabled`, `distance`, `dst_address`, `gateway`, `pref_src`, `routing_table`, `scope`, `suppress_hw_offload`, `target_scope` |
| `routeros_ip_service` | `id`, `certificate`, `disabled`, `dynamic`, `invalid`, `max_sessions`, `name`, `proto`, `tls_version`, `vrf` | `numbers` |
| `routeros_ip_service` | `invalid` | `disabled`, `port`, `vrf` |
| `routeros_ip_smb` | `status` | `enabled` |
| `routeros_ip_ssh_server` | `host_key_fingerprint` | `host_key_type` |
| `routeros_ipv6_address` | `address` | `from_pool`; `eui_64` when it is turned on; `interface` with `eui_64 = true` |
| `routeros_ipv6_address` | `global`, `link_local` | `address`, `from_pool` |
| `routeros_ipv6_address` | `actual_interface`, `slave`, `vrf` | `interface` |
| `routeros_ipv6_dhcp_client` | `duid` | `interface`, `use_interface_duid` |
| `routeros_ipv6_dhcp_client` | `status` | `disabled`, `interface` |
| `routeros_ipv6_settings` | `ipv6_fast_path_active` | `allow_fast_path` |
| `routeros_move_items` | `id` | `resource_name`, `resource_path` |
| `routeros_port` | `line_state` | `dtr`, `rts` |
| `routeros_queue_simple` | `invalid` | `dst`, `parent`, `target` |
| `routeros_queue_tree` | `invalid` | `parent` |
| `routeros_routing_bfd_configuration`, `routeros_routing_bgp_connection`, `routeros_routing_bgp_instance`, `routeros_routing_ospf_area`, `routeros_routing_ospf_instance`, `routeros_routing_ospf_interface_template`, `routeros_routing_pimsm_instance`, `routeros_routing_pimsm_interface_template`, `routeros_routing_pimsm_static_rp`, `routeros_routing_rule` | `inactive` | `disabled` |
| `routeros_routing_id` | `dynamic_id` | `router_id`, `select_dynamic_id`, `select_from_vrf` |
| `routeros_routing_id` | `inactive` | `disabled`, `router_id`, `select_dynamic_id`, `select_from_vrf` |
| `routeros_routing_table` | `invalid` | `disabled` |
| `routeros_snmp` | `engine_id` | `engine_id_suffix` |
| `routeros_system_clock` | `dst_active`, `gmt_offset` | `date`, `time`, `time_zone_autodetect`, `time_zone_name` |
| `routeros_system_package_update` | `latest_version`, `status` | `channel` |
| `routeros_system_scheduler` | `next_run` | `disabled`, `interval`, `start_date`, `start_time` |
| `routeros_system_script` | `last_started`, `run_count` | any argument, if `launch_trigger` is set |
| `routeros_system_ssh_exec` | `exit_code`, `output`, `result_json` | any argument |
| `routeros_system_user` | `expired` | `password_wo_version` |
| `routeros_tool_fetch` | `code`, `data`, `downloaded`, `duration`, `http_headers`, `result_json`, `status`, `total`, `uploaded` | any argument |
| `routeros_tool_sniffer` | `running` | `enabled` |
| `routeros_zerotier` | `identity_public` | `identity` |
| `routeros_zerotier_interface` | `mac_address`, `status` | `instance`, `network` |
| `routeros_zerotier_interface` | `mtu`, `network_name`, `type` | `network` |

v2.24.0 already showed these, and they stay: the issued values of `routeros_system_certificate_acme` on a renewal, `public_key`
of `routeros_interface_wireguard` with a new `private_key_wo_version`, `current_id` of `routeros_tool_romon` with `enabled`
or `romon_id`, and `size` and `last_modified` of `routeros_file` with new contents.

After an import, a `routeros_container` that is configured with a former name, such as `mounts`, shows that argument as
"(known after apply)" in the next update. Without another change its plan is empty.

## What stays the same

- **Names, types, blocks and import IDs of what v2.24.0 has.** No argument is removed or renamed, and no value has another type. The tests compare the
  schema of every resource and data source with v2.24.0.
- **The state.** It has the same format and version. It needs no migration.
- **`output` of `routeros_routing_bgp_connection` and `routeros_routing_bgp_template`.** You still write it as a
  block, also as a `dynamic` block.
- **Names that begin with a digit**, such as `3gpp_raw` of `routeros_wifi_interworking`, keep their name. They still need the JSON
  syntax (`.tf.json`).
- **Secrets.** An argument that was sensitive or write-only still is.
- **`mirror_ports` and `new_dst_ports` of `routeros_interface_ethernet_switch_rule`.** If you remove one of them, the router keeps its
  ports and every plan shows the removal again, as with v2.24.0. An empty `new_dst_ports = []` makes the rule **drop** the
  packets.
- **Requirements.** RouterOS 7.25 or later and Terraform 1.11 or later.

## What was tested

The tests create an object with v2.24.0 from the Terraform Registry, then plan with the new code. The plan must be empty. Where an
import works, the same is checked for an object that v2.24.0 has imported and applied. After that the new code changes most
objects and destroys all of them. The tests run over the native API and over REST, on virtual routers (CHR) with
**RouterOS 7.25.3 and 7.26rc4**. The final RouterOS 7.26 was not available for these tests.

A virtual router has no special hardware. For the following, the new code was only compared with the old one without a router.
Check the first plan with extra care if you use them:

- **Switch chips:** all `routeros_interface_ethernet_switch*` resources
- **PoE and PON:** `routeros_interface_ethernet_poe`, `routeros_interface_ethernet_pon`, and the data source
  `routeros_interface_ethernet_poe_monitor`
- **LTE:** `routeros_interface_lte`, `routeros_interface_lte_run_modem_update`, and the data source
  `routeros_interface_lte_show_capabilities`
- **60 GHz:** `routeros_interface_w60g`, `routeros_interface_w60g_station`
- **ZeroTier:** `routeros_zerotier`, `routeros_zerotier_controller`, `routeros_zerotier_interface`
- **Radios:** `routeros_interface_wireless`, `routeros_interface_wireless_connect_list`, `routeros_interface_wifi_radio_settings`,
  and the data source `routeros_capsman_actual_interface_configuration`. The other Wi-Fi and CAPsMAN resources were tested, but
  without a real radio.
- **RouterBOARD and PTP:** `routeros_system_routerboard_*`, `routeros_system_led`, a change of
  `routeros_system_led_settings`, `routeros_system_ptp`, `routeros_system_ptp_port`, and the data source
  `routeros_system_routerboard`
- **Other interfaces:** `routeros_interface_veth`, `routeros_interface_pwr_line`
- **Services outside the router:** `routeros_system_certificate_acme`, `routeros_ip_cloud_back_to_home_user`,
  `routeros_ip_cloud_back_to_home_file_settings_remove_certificate`

The upgrade of these was not tested on a router either: `routeros_mac_bootstrap`, which has its own live test, and a
`routeros_container` that runs, because v2.24.0 cannot start one on these versions. The new code itself was tested with running
containers.

Of the attributes that are new in this release, those of `routeros_interface_ethernet_pon` were never tried on a router with a PON
module. `batman_adv` and `datapath_batman_adv` were only tested with the
value `none`.

If your first plan is not empty and this page does not explain it, do not apply it. Please
[open an issue](https://github.com/TohaUA/terraform-provider-routeros/issues) with the resource, its configuration without secrets,
and the plan.
