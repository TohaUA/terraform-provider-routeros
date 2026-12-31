package routeros

import (
	"slices"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// unsetOnRemoval lists, for each menu, the attributes that an update unsets when they are removed from the configuration.
// These are the properties with the mark "( unset )" in MikroTik's CLI reference, for example
// https://manual.mikrotik.com/docs/7.25/cli-reference/interface/wifi/configuration/
var unsetOnRemoval = map[string][]string{
	"/interface/wifi": {"aaa", "arp", "channel", "configuration", "datapath", "disable_running_check", "interworking",
		"l2mtu", "master_interface", "mld_interface", "mld_name", "mtu", "security", "steering"},
	"/interface/wifi/channel": {"afc", "band", "deprioritize_unii_3_4", "frequency", "preamble_puncturing", "reselect_interval",
		"reselect_time", "secondary_frequency", "skip_dfs_channels", "width"},
	"/interface/wifi/configuration": {"aaa", "antenna_gain", "beacon_interval", "chains", "channel", "country", "datapath",
		"distance", "dtim_period", "hide_ssid", "hw_protection_mode", "hw_protection_threshold", "installation",
		"interworking", "max_clients", "mode", "multicast_enhance", "qos_classifier", "security", "ssid", "station_roaming",
		"steering", "tx_chains", "tx_power"},
	"/interface/wifi/datapath": {"bridge", "bridge_cost", "bridge_horizon", "client_isolation", "interface_list",
		"traffic_processing", "vlan_id", "batman_adv"},

	// These are not marked there. They came later than their resources, so a router can have a value that no configuration
	// knows, and the plan has to hide it. Most other attributes of these menus plan their removal themselves.
	"/ipv6/firewall/mangle": {"hop_limit", "jump_target", "new_hop_limit"},
	"/ipv6/firewall/nat":    {"hop_limit"},
	"/tool/netwatch":        {"http_codes"},
	"/interface/ethernet": {"equipment_id", "hw_version", "loid", "omcc_version", "registration_id",
		"serial_number", "sw_version", "vendor_id"},
	"/interface/ethernet/pon": {"equipment_id", "hw_version", "loid", "omcc_version", "registration_id",
		"serial_number", "sw_version", "vendor_id"},
	"/interface/wifi/access-list":    {"days", "multi_passphrase_group"},
	"/interface/wifi/network":        {"datapath_batman_adv"},
	"/interface/wifi/radio/settings": {"default_country"},
	"/interface/wifi/steering": {"probe_delay_2g", "transition_request_count", "transition_request_period",
		"transition_threshold", "transition_threshold_time", "transition_time"},
}

// unsetNeeds726 has the attributes of unsetOnRemoval that RouterOS 7.25 does not know. It refuses their unset too, and without a
// refresh the state still has them after a downgrade.
var unsetNeeds726 = map[string][]string{
	"/interface/wifi/datapath":       {"batman_adv"},
	"/interface/wifi/network":        {"datapath_batman_adv"},
	"/interface/wifi/radio/settings": {"default_country"},
}

// removedWithRecord is unsetOnRemoval in the description of a single attribute.
const removedWithRecord = removedWithoutEmpty + ": set `\"\"` to unset it."

// removedWithoutEmpty is the same for a type that has no empty value. The caller adds the end of the sentence.
const removedWithoutEmpty = " Removing it from the configuration unsets it on the router, and the plan shows it. An imported " +
	"value, or one that the router already had when you added it, can stay on the router"

// wifiDescription explains to the user what unsetOnRemoval does. notUnset names the attributes it leaves out.
func wifiDescription(removed, notUnset string) string {
	return "Removing " + removed + " from the configuration unsets it on the router, and the plan shows it. For this the " +
		"provider remembers what the configuration has set, at every successful apply that changes the resource. An attribute " +
		"has no such record after an import, after an upgrade from a provider version without this feature, or if the router " +
		"already had the value when you added it. Removing it can then give an empty plan, and the value stays on the router. " +
		"To avoid this, first apply another change, for example of `comment`, while the attribute is still in the " +
		"configuration. Not unset: " + notUnset + "."
}

const (
	wifiRemovedAttribute = "an attribute"
	wifiRemovedInlineKey = "an attribute or a key of an inline map"
)

// unsetWifiInputs is for a resource whose unsetOnRemoval attributes all came later than the resource. A request has them only
// if the configuration does, and a value that is gone from the router leaves the state. So a RouterOS version without them,
// also after a downgrade, never gets one of them.
func unsetWifiInputs(r *schema.Resource) *schema.Resource {
	return unsetRemoved(protectWifi7Inputs(r, unsetOnRemoval[r.Schema[MetaResourcePath].Default.(string)]))
}

// batmanAdv is new in RouterOS 7.26.
func batmanAdv() *schema.Schema {
	return &schema.Schema{
		Type:     schema.TypeString,
		Optional: true,
		Description: "The batman-adv interface to add the WiFi interface to, or `none`. Requires RouterOS 7.26 or later." +
			removedWithRecord,
		DiffSuppressFunc: AlwaysPresentNotUserProvided,
	}
}

// addTransforms adds renamed properties ("terraform_name:router-name") to a schema that can have some already.
func addTransforms(s map[string]*schema.Schema, transforms ...string) {
	if old := s[MetaTransformSet]; old != nil {
		for from, to := range loadTransformSet(old.Default.(string), false) {
			transforms = append(transforms, from+":"+to)
		}
	}
	slices.Sort(transforms)
	s[MetaTransformSet] = PropTransformSet(transforms...)
}
