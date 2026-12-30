package routeros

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
		"traffic_processing", "vlan_id"},

	// These are not marked there. They came later than their resources, so a router can have a value that no configuration
	// knows, and the plan has to hide it. Most other attributes of these menus plan their removal themselves.
	"/ipv6/firewall/mangle": {"hop_limit", "jump_target", "new_hop_limit"},
	"/ipv6/firewall/nat":    {"hop_limit"},
	"/tool/netwatch":        {"http_codes"},
}

// removedWithRecord is unsetOnRemoval in the description of a single attribute.
const removedWithRecord = " Removing it from the configuration unsets it on the router, and the plan shows it. An imported " +
	"value, or one that the router already had when you added it, can stay on the router: set `\"\"` to unset it."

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
