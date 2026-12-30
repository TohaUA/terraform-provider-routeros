package routeros

var frameworkLanePilot = servedNames{
	resources: []string{
		"routeros_interface_vlan",
		"routeros_interface_wireguard",
		"routeros_ppp_secret",
		"routeros_routing_bgp_vpn",
		"routeros_system_ntp_client",
	},
	dataSources: []string{
		"routeros_ip_addresses",
	},
}
