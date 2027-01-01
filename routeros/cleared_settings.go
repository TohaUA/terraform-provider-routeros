package routeros

import (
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
}

// unprovenElements are the keys of inline maps without such a proof. RouterOS can hide the two secrets.
var unprovenElements = []string{"passphrase", "eap_password", "multi_passphrase_group", "owe_transition_interface", "hw_protection_threshold"}

// clearMissing takes the attributes of clearedWhenMissing that row does not have out of the state. row is the whole entry, as
// print returns it. A map that still has one element needs nothing: a read fills it only with what the router prints.
func clearMissing(s map[string]*schema.Schema, row MikrotikItem, d *schema.ResourceData) diag.Diagnostics {
	printed := map[string]bool{}
	for wire := range row {
		name, _, _ := strings.Cut(wire, ".")
		printed[wire], printed[name] = true, true
	}

	var diags diag.Diagnostics
	for _, name := range clearedWhenMissing[s[MetaResourcePath].Default.(string)] {
		if s[name] == nil || printed[wireName(s, name)] || s[name].Type == schema.TypeMap && !provenMap(name, d.Get(name)) {
			continue
		}
		if err := d.Set(name, nil); err != nil {
			diags = append(diags, diag.FromErr(err)...)
		}
	}
	return diags
}

func provenMap(name string, value any) bool {
	for key := range value.(map[string]any) {
		if slices.Contains(unprovenElements, key) || (name == "aaa" || name == "interworking") && key != "config" {
			return false
		}
	}
	return true
}
