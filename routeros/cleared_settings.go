package routeros

import (
	"maps"
	"slices"
	"strings"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// clearedWhenMissing lists, for each menu, the attributes that a read takes out of the state if the router does not print them,
// so that the plan offers to restore what was unset outside Terraform. Any other attribute keeps its old value then: RouterOS also
// leaves out some defaults, and the plan would never become empty.
//
// A probe on 7.25.3 and 7.26rc4, over the API and REST, has set each of these to one or more values, mostly with the default among
// them. RouterOS printed every value it accepted, and nothing after an unset. Add an attribute only after the same check.
// The keys of inline maps use the same lists. protectWifi7Inputs already clears some of these attributes, but not the keys.
var clearedWhenMissing = map[string][]string{
	"/interface/wifi": {"aaa", "arp", "channel", "configuration", "datapath", "disable_running_check", "interworking", "l2mtu", "mtu",
		"security", "steering"},
	"/interface/wifi/channel": {"afc", "band", "deprioritize_unii_3_4", "frequency", "preamble_puncturing", "reselect_interval",
		"reselect_time", "secondary_frequency", "skip_dfs_channels", "width"},
	"/interface/wifi/configuration": {"aaa", "antenna_gain", "beacon_interval", "chains", "channel", "country", "datapath", "distance",
		"dtim_period", "hide_ssid", "hw_protection_mode", "installation", "interworking", "manager", "max_clients", "mode",
		"multicast_enhance", "qos_classifier", "security", "ssid", "station_roaming", "steering", "tx_chains", "tx_power"},
	"/interface/wifi/datapath": {"batman_adv", "bridge", "bridge_cost", "bridge_horizon", "client_isolation", "interface_list",
		"traffic_processing", "vlan_id"},
	"/interface/wifi/security": {"authentication_types", "beacon_protection", "connect_group", "connect_priority", "dh_groups",
		"disable_pmkid", "eap_accounting", "eap_anonymous_identity", "eap_certificate_mode", "eap_methods", "eap_username", "encryption",
		"ft", "ft_mobility_domain", "ft_nas_identifier", "ft_over_ds", "ft_preserve_vlanid", "ft_r0_key_lifetime",
		"ft_reassociation_deadline", "group_encryption", "group_key_update", "management_encryption", "management_protection",
		"sae_anti_clogging_threshold", "sae_max_failure_rate", "sae_pwe", "wps"},
	"/interface/wifi/steering": {"neighbor_group", "probe_delay_2g", "rrm", "transition_request_count", "transition_request_period",
		"transition_threshold", "transition_threshold_time", "transition_time", "wnm"},

	// RouterOS prints the distance and the scopes of an enabled route also after an unset, then with the default.
	// normalizeRouteBlackholeRead takes care of blackhole.
	"/ip/route":                  {"check_gateway", "distance", "gateway", "pref_src", "scope", "target_scope", "vrf_interface"},
	"/ipv6/route":                {"check_gateway", "distance", "gateway", "pref_src", "scope", "target_scope", "vrf_interface"},
	"/routing/bfd/configuration": {"address_list", "addresses", "forbid_bfd", "interfaces", "min_rx", "min_tx", "multiplier", "vrf"},
	// RouterOS always prints local.role, so a read already notices what is missing in local.
	"/routing/bgp/connection": append([]string{"remote", "remote.address", "remote.allowed_as",
		"remote.as", "remote.port"}, clearedBGP...),
	"/routing/bgp/evpn":        {"export", "export.route_targets", "import", "import.route_targets", "rd", "vni", "vrf"},
	"/routing/bgp/instance":    {"always_compare_med", "as", "cluster_id", "ignore_as_path_len", "router_id", "routing_table", "vrf"},
	"/routing/bgp/template":    append([]string{"as", "routing_table"}, clearedBGP...),
	"/routing/id":              {"router_id", "select_dynamic_id", "select_from_vrf"},
	"/routing/ospf/area":       {"default_cost", "no_summaries", "nssa_translate"},
	"/routing/ospf/area/range": {"cost"},
	"/routing/ospf/instance": {"domain_id", "domain_tag", "in_filter_chain", "mpls_te_address", "mpls_te_area", "originate_default", "out_filter_chain",
		"out_filter_select", "redistribute", "routing_table"},
	"/routing/ospf/interface-template":       {"auth", "auth_id", "interfaces", "networks", "passive", "prefix_list", "use_bfd"},
	"/routing/pimsm/igmp-interface-template": {"interfaces"},
	"/routing/pimsm/interface-template":      {"interfaces", "source_addresses"},
	"/routing/rule":                          {"dst_address", "interface", "min_prefix", "routing_mark", "src_address"},
}

// clearedBGP is what connections and templates have in common. A setting in a block has the name of the block first.
var clearedBGP = []string{"address_families", "cisco_vpls_nlri_len_fmt", "hold_time", "keepalive_time", "multihop", "nexthop_choice",
	"save_to", "templates", "use_bfd", "vrf",
	"input", "input.accept_communities", "input.accept_ext_communities", "input.accept_large_communities", "input.accept_nlri",
	"input.affinity", "input.allow_as", "input.filter", "input.filter_communities", "input.filter_ext_communities",
	"input.filter_large_communities", "input.filter_nlri", "input.filter_unknown", "input.limit_process_routes_ipv4",
	"input.limit_process_routes_ipv6",
	"output", "output.add_path", "output.affinity", "output.as_override", "output.default_originate", "output.default_prepend",
	"output.filter_chain", "output.filter_select", "output.keep_sent_attributes", "output.network",
	"output.no_client_to_client_reflection", "output.no_early_cut", "output.redistribute", "output.remove_private_as"}

// clearMissing takes the attributes of clearedWhenMissing that row does not have out of the state. row is the whole entry, as
// print returns it. A map or a block that still has one element needs nothing: a read fills it only with what the router prints.
func clearMissing(s map[string]*schema.Schema, row MikrotikItem, d *schema.ResourceData, m any) diag.Diagnostics {
	menu := s[MetaResourcePath].Default.(string)
	if clearedWhenMissing[menu] == nil || beforeProbed(m) {
		return nil
	}
	printed := map[string]bool{}
	for wire := range row {
		name, element, _ := strings.Cut(wire, ".")
		printed[wire] = true
		if attribute := s[name]; attribute != nil {
			// A read cannot use a setting that the block does not have.
			if block, ok := attribute.Elem.(*schema.Resource); ok && block.Schema[KebabToSnake(element)] == nil {
				continue
			}
		}
		printed[name] = true
	}

	var diags diag.Diagnostics
	for _, name := range clearedWhenMissing[menu] {
		if s[name] == nil || printed[wireName(s, name)] || !provesClearing(menu, name, d.Get(name)) {
			continue
		}
		if err := d.Set(name, nil); err != nil {
			diags = append(diags, diag.FromErr(err)...)
		}
	}
	return diags
}

// restoresOSPFAuth says that an update turns the authentication of an OSPF interface template on. RouterOS refuses that without the
// key, and a key that was removed together with auth does not show in the state.
func restoresOSPFAuth(s map[string]*schema.Schema, name string, d *schema.ResourceData) bool {
	if name != "auth_key" || s[MetaResourcePath].Default != "/routing/ospf/interface-template" {
		return false
	}
	before, now := d.GetChange("auth")
	return before == "" && now != ""
}

// beforeProbed says that the router is known to be older than the versions of the probe.
func beforeProbed(m any) bool {
	vc, ok := m.(versionedClient)
	if !ok {
		return false
	}
	version, err := parseRouterOSVersion(vc.GetRouterOSVersion())
	minimum, _ := parseRouterOSVersion("7.25")
	return err == nil && version < minimum
}

// provesClearing says that RouterOS would print the old value if it still had it. An empty value can be an unset, and the plan takes
// a false or a 0 for the same as nothing. An element of an inline map needs the proof of its own menu, and every setting of a block that is not empty needs its own proof.
func provesClearing(menu, name string, old any) bool {
	switch old := old.(type) {
	case map[string]any:
		for key := range old {
			if key == "2g_probe_delay" {
				key = "probe_delay_2g"
			}
			if key != "config" && !slices.Contains(clearedWhenMissing["/interface/wifi/"+name], key) {
				return false
			}
		}
		return isFilled(slices.Collect(maps.Values(old)))
	case []any:
		if len(old) == 1 {
			if block, ok := old[0].(map[string]any); ok {
				proof := false
				for key, value := range block {
					if !isFilled(value) {
						continue
					}
					if !slices.Contains(clearedWhenMissing[menu], name+"."+key) {
						return false
					}
					proof = true
				}
				return proof
			}
		}
		return isFilled(old)
	default:
		return isFilled(old)
	}
}

func isFilled(value any) bool {
	switch value := value.(type) {
	case []any:
		return slices.ContainsFunc(value, func(element any) bool { return element != "" })
	case *schema.Set:
		return isFilled(value.List())
	default:
		return value != nil && value != "" && value != false && value != 0 && value != 0.0
	}
}
