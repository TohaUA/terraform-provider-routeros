package routeros

import (
	"slices"
	"strings"
)

// neverReset names, by menu, the properties whose documented default destroys data, revokes something, or takes away a
// login, a protection or a limit on who gets access. They keep their values, and the warning names them. A * at the end
// stands for all names that begin with the text before it.
//
// The address of /ip/service is not here: its schema has always had an empty default, so a removal already opens the
// service, and the plan shows it.
var neverReset = map[string][]string{
	// Destroys or hides data.
	"/ip/cloud":              {"back-to-home-vpn"}, // the default deletes the interface, its peers and users
	"/user-manager/database": {"db-path"},          // another database, without the users of this one

	// Logins and sessions of users.
	"/user":                            {"inactivity-policy"},
	"/user/aaa":                        {"default-group", "use-radius"},
	"/user/group":                      {"skin"},
	"/user/settings":                   {"minimum-categories", "minimum-password-length"},
	"/user-manager":                    {"certificate", "radsec-certificate", "require-message-auth", "use-profiles"},
	"/user-manager/profile-limitation": {"from-time", "till-time"},
	"/user-manager/router":             {"protocol"},
	"/user-manager/user":               {"group"},
	"/ip/cloud/back-to-home-user":      {"expires"},
	"/ip/hotspot/ip-binding":           {"server"},
	"/ip/hotspot/profile":              {"login-by", "ssl-certificate", "trial-user-profile", "use-radius"},
	"/ip/hotspot/user":                 {"profile", "server"},
	"/ppp/aaa":                         {"use-radius"},
	"/ppp/profile":                     {"only-one", "use-encryption"},
	"/ppp/secret":                      {"profile", "service"},
	"/radius":                          {"called-id", "certificate", "domain", "protocol", "realm", "require-message-auth"},

	// Services of the router, and the checks of a peer.
	"/caps-man/manager":               {"ca-certificate", "certificate", "require-peer-certificate"},
	"/caps-man/manager/interface":     {"forbid"},
	"/certificate":                    {"trust-store"},
	"/interface/wifi/cap":             {"caps-man-addresses", "caps-man-certificate-common-names", "certificate", "lock-to-caps-man"},
	"/interface/wifi/capsman":         {"ca-certificate", "certificate", "require-peer-certificate"},
	"/ip/dns":                         {"verify-doh-cert"},
	"/ip/neighbor/discovery-settings": {"discover-interface-list"},
	"/ip/service":                     {"certificate", "tls-version", "vrf"},
	"/ip/smb":                         {"enabled", "interfaces"},
	"/ip/tftp":                        {"allow", "ip-addresses"},
	"/snmp":                           {"trap-community"},
	"/snmp/community":                 {"authentication-protocol", "encryption-protocol", "read-access", "security"},
	"/system/logging/action":          {"check-certificate", "email-start-tls", "remote-protocol"},
	"/tool/bandwidth-server":          {"allowed-addresses4", "allowed-addresses6", "enabled"},
	"/tool/e-mail":                    {"certificate-verification", "tls"},
	"/tool/graphing/queue":            {"allow-target"},
	"/tool/mac-server":                {"allowed-interface-list"},
	"/tool/mac-server/mac-winbox":     {"allowed-interface-list"},
	"/tool/mac-server/ping":           {"enabled"},
	"/tool/netwatch":                  {"check-certificate"},

	// Wireless security, and the lists of clients: a rule without its condition matches every client.
	"/caps-man/access-list":                     {"*"},
	"/caps-man/configuration":                   {"security*"},
	"/caps-man/interface":                       {"security*"},
	"/caps-man/security":                        {"*"},
	"/interface/wifi/access-list":               {"*"},
	"/interface/wifi/network":                   {"security*"},
	"/interface/wifi/network/radio":             {"security*"},
	"/interface/wifi/security":                  {"*"},
	"/interface/wifi/security/multi-passphrase": {"*"},
	"/interface/wireless/cap":                   {"certificate"},
	"/interface/wireless":                       {"default-authentication", "default-forwarding", "nv2-security", "security-profile"},
	"/interface/wireless/access-list":           {"*"},
	"/interface/wireless/connect-list":          {"*"},
	"/interface/wireless/security-profiles":     {"*"},

	// Filters, and the authentication of links and routing peers.
	"/interface/bridge":                 {"vlan-filtering"},
	"/interface/bridge/filter":          {"action"},
	"/interface/bridge/settings":        {"use-ip-firewall*"},
	"/interface/dot1x/client":           {"certificate"},
	"/interface/ethernet/switch/host":   {"drop"},
	"/interface/ethernet/switch/port":   {"vlan-mode"},
	"/interface/vrrp":                   {"authentication"},
	"/ip/dhcp-server":                   {"use-radius"},
	"/ip/dhcp-server/lease":             {"block-access"},
	"/ipv6/dhcp-server":                 {"use-radius"},
	"/routing/bgp/connection":           {"input.accept-*", "input.filter*", "input.limit-*", "output.filter-*", "remote.*", "tcp-md5-key"},
	"/routing/bgp/template":             {"input.accept-*", "input.filter*", "input.limit-*", "output.filter-*"},
	"/routing/bgp/vpn":                  {"export.filter-*", "import.filter-*"},
	"/routing/ospf/instance":            {"in-filter-chain", "out-filter-*"},
	"/routing/ospf/interface-template":  {"auth*"},
	"/routing/pimsm/interface-template": {"source-addresses"},
	"/routing/rule":                     {"*"},
}

func neverResets(menu, wire string) bool {
	return slices.ContainsFunc(neverReset[menu], func(pattern string) bool { return matchesReset(pattern, wire) })
}

func matchesReset(pattern, wire string) bool {
	prefix, isPrefix := strings.CutSuffix(pattern, "*")
	return wire == pattern || isPrefix && strings.HasPrefix(wire, prefix)
}
