package routeros

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

// systemRead is a case for a data source. value is what an output takes from it, without anything that changes on its own:
// a plan does not show another result of a read in any other way.
func systemRead(name, arguments, value string, fixtures ...string) upgradeCase {
	return upgradeCase{name: name, config: strings.Join(fixtures, "") + fmt.Sprintf(`
data %q "test" {
%s
}

output "test" {
  sensitive = true
  value     = %s
}
`, name, arguments, value)}
}

const systemFile = `
resource "routeros_file" "test" {
  name     = "upgrade-fixture.txt"
  contents = "upgrade"
}
`

var systemUpgrades = []upgradeCase{
	systemRead("routeros_apps", "", "[for a in data.routeros_apps.test.data : a.name]"),
	systemRead("routeros_system_script_environment", "", "data.routeros_system_script_environment.test.data"),
	systemRead("routeros_capsman_actual_interface_configuration", "", "data.routeros_capsman_actual_interface_configuration.test.data"),
	systemRead("routeros_interface_ethernet_poe_monitor", `  arguments = { numbers = "ether1" }`,
		"data.routeros_interface_ethernet_poe_monitor.test.data"),
	systemRead("routeros_interface_lte_show_capabilities", `  arguments = { numbers = "lte1" }`,
		"data.routeros_interface_lte_show_capabilities.test.data"),
	systemRead("routeros_interface_wifi_radios", "", "data.routeros_interface_wifi_radios.test.data"),
	systemRead("routeros_interface_wifi_monitor", `  arguments = { numbers = routeros_wifi.test.id }`,
		"data.routeros_interface_wifi_monitor.test.data", `
resource "routeros_wifi" "test" {
  name          = "wifi-upgrade"
  mac_address   = "02:00:00:72:51:0A"
  disabled      = true
  configuration = { ssid = "upgrade", mode = "ap" }
}
`),
	systemRead("routeros_interface_wifi_registration_table", "", "data.routeros_interface_wifi_registration_table.test.data"),
	systemRead("routeros_routing_pimsm_interface", "", "data.routeros_routing_pimsm_interface.test.data"),
	systemRead("routeros_routing_pimsm_neighbor", "", "data.routeros_routing_pimsm_neighbor.test.data"),
	systemRead("routeros_routing_pimsm_uib_g", "", "data.routeros_routing_pimsm_uib_g.test.data"),
	systemRead("routeros_routing_bgp_session", "", "data.routeros_routing_bgp_session.test.sessions"),
	systemRead("routeros_interface_wireguard_peers", "  filter = { interface = routeros_interface_wireguard_peer.test.interface }",
		"data.routeros_interface_wireguard_peers.test.peers", `
resource "routeros_interface_wireguard_peer" "test" {
  interface       = "wg1"
  public_key      = "QxC+CTcrDdU5+ny0+2ChUH3NegTrwoVCv53TllI5T0I="
  allowed_address = ["10.200.0.2/32"]
}
`),
	systemRead("routeros_system_resource_hardware", "", "data.routeros_system_resource_hardware.test.data"),
	systemRead("routeros_files", "  filter = { name = routeros_file.test.name }", "data.routeros_files.test.files", systemFile),
	systemRead("routeros_files", "  include_contents = false\n  filter           = { name = routeros_file.test.name }",
		"data.routeros_files.test.files", systemFile),
	systemRead("routeros_interfaces", "",
		"[for i in data.routeros_interfaces.test.interfaces : [i.name, i.type, i.mac_address, i.disabled]]"),
	systemRead("routeros_interface_bridge_filter", "  filter = { comment = routeros_interface_bridge_filter.test.comment }",
		"data.routeros_interface_bridge_filter.test.filters", `
resource "routeros_interface_bridge_filter" "test" {
  chain    = "forward"
  action   = "accept"
  comment  = "upgrade"
  disabled = true
}
`),
	systemRead("routeros_interface_bridge_host", `  filter = { "mac-address" = routeros_interface_bridge_host.test.mac_address }`,
		"[for h in data.routeros_interface_bridge_host.test.hosts : [h.id, h.bridge, h.interface, h.mac_address]]", `
resource "routeros_interface_bridge_port" "test" {
  bridge    = "bridge"
  interface = "ether3"
}

resource "routeros_interface_bridge_host" "test" {
  bridge      = "bridge"
  interface   = routeros_interface_bridge_port.test.interface
  mac_address = "02:00:00:72:51:0B"
}
`),
	systemRead("routeros_ip_arp", "  filter = { address = routeros_ip_arp.test.address }", "data.routeros_ip_arp.test.data", `
resource "routeros_ip_arp" "test" {
  address     = "192.0.2.79"
  interface   = "bridge"
  mac_address = "00:11:22:33:44:79"
}
`),
	systemRead("routeros_ip_dhcp_server_leases", "  filter = { address = routeros_ip_dhcp_server_lease.test.address }",
		"data.routeros_ip_dhcp_server_leases.test.data", `
resource "routeros_ip_dhcp_server_lease" "test" {
  address     = "192.168.88.34"
  mac_address = "AA:BB:CC:DD:EE:34"
}
`),
	systemRead("routeros_ip_firewall", `  address_list {}
  mangle {}
  nat {}
  rules {
    filter = { comment = routeros_ip_firewall_filter.test.comment }
  }`, "data.routeros_ip_firewall.test.rules", `
resource "routeros_ip_firewall_filter" "test" {
  chain    = "forward"
  action   = "accept"
  comment  = "upgrade"
  disabled = true
}
`),
	systemRead("routeros_ip_neighbor", "", "[for n in data.routeros_ip_neighbor.test.neighbors : n.mac_address]"),
	// The runner has the interface of Docker, but no router answers there. The layer-2 job finds one with this data source.
	systemRead("routeros_mndp_neighbors", "  interface = \"docker0\"\n  timeout   = \"1s\"", "data.routeros_mndp_neighbors.test.neighbors"),
	systemRead("routeros_ip_routes", "  filter = { \"dst-address\" = routeros_ip_route.test.dst_address }", "data.routeros_ip_routes.test.routes", `
resource "routeros_ip_route" "test" {
  dst_address = "198.51.100.0/24"
  gateway     = ""
  blackhole   = true
}
`),
	systemRead("routeros_ip_services", "", "[for s in data.routeros_ip_services.test.services : [s.name, s.port, s.disabled]]"),
	systemRead("routeros_ipv6_addresses", "", "data.routeros_ipv6_addresses.test.addresses"),
	systemRead("routeros_ipv6_firewall", `  mangle {
    filter = { comment = routeros_ipv6_firewall_mangle.test.comment }
  }
  nat {}
  rules {}`, "[data.routeros_ipv6_firewall.test.mangle, data.routeros_ipv6_firewall.test.nat]", `
resource "routeros_ipv6_firewall_mangle" "test" {
  chain           = "prerouting"
  action          = "mark-packet"
  new_packet_mark = "upgrade"
  comment         = "upgrade"
  dscp            = 10
  disabled        = true
}
`),
	systemRead("routeros_system_device_mode", "", "data.routeros_system_device_mode.test"),
	systemRead("routeros_system_resource", "", "data.routeros_system_resource.test"),
	systemRead("routeros_system_routerboard", "", "data.routeros_system_routerboard.test"),
	systemRead("routeros_wifi_easy_connect", "  type     = \"WPA2\"\n  ssid     = \"test\"\n  password = \"password12345\"",
		"data.routeros_wifi_easy_connect.test.qr_code"),
	systemRead("routeros_x509", "  data = "+systemPEM, "data.routeros_x509.test"),
	{
		name: "routeros_disk_settings",
		config: `
resource "routeros_disk_settings" "test" {
  auto_smb_sharing             = false
  auto_smb_user                = "guest"
  auto_media_sharing           = false
  auto_media_interface         = "lo"
  default_mount_point_template = "[slot]"
}
`,
		importOf: "routeros_disk_settings.test", importID: ".",
		change: [2]string{`"[slot]"`, `"[slot]-new"`},
	},
	{
		name: "routeros_system_clock",
		config: `
resource "routeros_system_clock" "test" {
  time_zone_autodetect = false
  time_zone_name       = "Etc/GMT-1"
}
`,
		importOf: "routeros_system_clock.test", importID: ".",
		change: [2]string{"Etc/GMT-1", "Etc/GMT-3"},
	},
	{
		name: "routeros_system_identity",
		config: `
resource "routeros_system_identity" "test" {
  name = "upgrade"
}
`,
		importOf: "routeros_system_identity.test", importID: ".",
		change: [2]string{`"upgrade"`, `"upgrade-new"`},
	},
	{
		name: "routeros_system_led",
		config: `
resource "routeros_system_led" "test" {
  leds     = ["user-led"]
  type     = "on"
  disabled = false
}
`,
		importOf: "routeros_system_led.test", importID: "leds=user-led",
		change: [2]string{`"on"`, `"off"`},
	},
	{
		name: "routeros_system_led_settings",
		config: `
resource "routeros_system_led_settings" "test" {
  all_leds_off = "never"
}
`,
		importOf: "routeros_system_led_settings.test", importID: ".",
		change: [2]string{`"never"`, `"immediate"`},
	},
	{
		name: "routeros_system_logging",
		config: `
resource "routeros_system_logging" "test" {
  action   = "echo"
  prefix   = "upgrade"
  regex    = ""
  topics   = ["info", "!wireguard"]
  disabled = false
}
`,
		importOf: "routeros_system_logging.test", importID: "prefix=upgrade",
		change: [2]string{`["info", "!wireguard"]`, `["snmp"]`},
	},
	{
		name: "routeros_system_logging",
		config: `
resource "routeros_system_logging" "minimal" {
  action = "echo"
  prefix = ""
  topics = ["gsm"]
}
`,
		change: [2]string{`prefix = ""`, `prefix = "changed"`},
	},
	{
		name: "routeros_system_logging_action",
		config: `
resource "routeros_system_logging_action" "test" {
  name                = "actionupgrade"
  target              = "remote"
  remote              = "192.0.2.1"
  remote_log_format   = "syslog"
  syslog_facility     = "user"
  syslog_severity     = "notice"
  syslog_time_format  = "iso8601"
  email_to            = ""
  remember            = false
  memory_stop_on_full = false
}
`,
		importOf: "routeros_system_logging_action.test", importID: "name=actionupgrade",
		change: [2]string{`"notice"`, `"debug"`},
	},
	{
		// The router always has this one.
		name: "routeros_system_logging_action",
		config: `
resource "routeros_system_logging_action" "builtin" {
  name         = "memory"
  target       = "memory"
  memory_lines = 999
}
`,
		importOf: "routeros_system_logging_action.builtin", importID: "name=memory",
		change: [2]string{"= 999", "= 1000"},
	},
	{
		name: "routeros_system_note",
		config: `
resource "routeros_system_note" "test" {
  note              = "upgrade"
  show_at_login     = false
  show_at_cli_login = false
}
`,
		importOf: "routeros_system_note.test", importID: ".",
		change: [2]string{`"upgrade"`, `"changed"`},
	},
	{
		name: "routeros_system_ntp_server",
		config: `
resource "routeros_system_ntp_server" "test" {
  enabled             = true
  broadcast           = false
  broadcast_addresses = ""
  manycast            = false
  use_local_clock     = true
  local_clock_stratum = 5
}
`,
		importOf: "routeros_system_ntp_server.test", importID: ".",
		change: [2]string{"= 5", "= 6"},
	},
	{
		name: "routeros_system_package_local_update_source",
		config: `
resource "routeros_system_package_local_update_source" "test" {
  address             = "192.0.2.1"
  user                = "upgrade"
  password            = "package-source-secret"
  password_wo_version = 1
}
`,
		change: [2]string{`"upgrade"`, `"upgrade-new"`},
	},
	{
		name: "routeros_system_package_local_update_source",
		config: `
resource "routeros_system_package_local_update_source" "minimal" {
  address = "192.0.2.2"
  user    = "upgrade"
}
`,
		importOf: "routeros_system_package_local_update_source.minimal", importID: "address=192.0.2.2",
	},
	{
		name: "routeros_system_package_update",
		config: `
resource "routeros_system_package_update" "test" {
  channel = "stable"
}
`,
		importOf: "routeros_system_package_update.test", importID: ".",
		change: [2]string{`"stable"`, `"testing"`},
	},
	{
		name: "routeros_system_scheduler",
		config: `
resource "routeros_system_scheduler" "test" {
  name     = "upgrade"
  on_event = "script1"
  interval = "1h"
  comment  = ""
  disabled = true
  policy   = ["ftp", "read", "write"]
}
`,
		importOf: "routeros_system_scheduler.test", importID: "name=upgrade",
		change: [2]string{`"script1"`, `"script2"`},
	},
	{
		name: "routeros_system_scheduler",
		config: `
resource "routeros_system_scheduler" "minimal" {
  name     = "upgrade-min"
  on_event = ":delay 1s"
  interval = "20h"
}
`,
		importOf: "routeros_system_scheduler.minimal", importID: "name=upgrade-min",
		change: [2]string{`"20h"`, `"30h"`},
	},
	{
		name: "routeros_system_script",
		config: `
resource "routeros_system_script" "test" {
  name                     = "upgrade"
  comment                  = ""
  dont_require_permissions = false
  source                   = <<-EOF
    :log info "upgrade"
  EOF
  policy                   = ["read", "write", "test", "policy"]
}
`,
		importOf: "routeros_system_script.test", importID: "name=upgrade",
		change: [2]string{`info "upgrade"`, `info "changed"`},
	},
	{
		name: "routeros_system_script",
		config: `
resource "routeros_system_script" "launched" {
  name           = "upgrade-launched"
  source         = ":log info launched"
  launch_trigger = "1"
}
`,
		change: [2]string{`"1"`, `"2"`},
	},
}

var userAndBoardUpgrades = []upgradeCase{
	{
		name: "routeros_system_user",
		config: `
resource "routeros_system_user" "test" {
  name                = "upgrade"
  address             = "0.0.0.0/0"
  group               = "read"
  password            = "upgrade-user-secret"
  password_wo_version = 1
  comment             = ""
  disabled            = false
  inactivity_policy   = "none"
}
`,
		change: [2]string{`password_wo_version = 1`, `password_wo_version = 2`},
	},
	{
		name: "routeros_system_user",
		config: `
resource "routeros_system_user" "minimal" {
  name    = "upgrade-min"
  group   = "read"
  address = ""
}
`,
		importOf: "routeros_system_user.minimal", importID: "name=upgrade-min",
		change: [2]string{`"read"`, `"write"`},
	},
	{
		name: "routeros_system_user_sshkeys",
		config: `
resource "routeros_system_user" "keys" {
  name  = "upgrade-keys"
  group = "read"
}

resource "routeros_system_user_sshkeys" "test" {
  user    = routeros_system_user.keys.name
  key     = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIJ+a6XP3Bpt/sc7xoCxbGQUmFwwXNf5iYfCo+TTGHJ2n"
  comment = "upgrade"
}
`,
		change: [2]string{`comment = "upgrade"`, `comment = "changed"`},
	},
	{
		name: "routeros_system_user_aaa",
		config: `
resource "routeros_system_user_aaa" "test" {
  use_radius     = false
  exclude_groups = []
}
`,
		importOf: "routeros_system_user_aaa.test", importID: ".",
		change: [2]string{"[]", `["full"]`},
	},
	{
		name: "routeros_system_user_group",
		config: `
resource "routeros_system_user_group" "test" {
  name    = "upgrade"
  comment = ""
  policy  = ["api", "!ftp", "!local", "password", "policy", "read", "!reboot", "!rest-api", "!romon", "sensitive", "!sniff", "!ssh", "!telnet", "!test", "!web", "!winbox", "write"]
}
`,
		importOf: "routeros_system_user_group.test", importID: "name=upgrade",
		change: [2]string{`"!ftp"`, `"ftp"`},
	},
	{
		name: "routeros_system_user_group",
		config: `
resource "routeros_system_user_group" "minimal" {
  name   = "upgrade-min"
  policy = ["read", "write"]
}
`,
		importOf: "routeros_system_user_group.minimal", importID: "name=upgrade-min",
	},
	{
		name: "routeros_system_user_settings",
		config: `
resource "routeros_system_user_settings" "test" {
  minimum_categories      = 0
  minimum_password_length = 0
}
`,
		importOf: "routeros_system_user_settings.test", importID: ".",
		change: [2]string{"minimum_categories      = 0", "minimum_categories      = 1"},
	},
	{
		name: "routeros_port",
		config: `
resource "routeros_port" "test" {
  name      = "serial0"
  baud_rate = "57600"
}
`,
		importOf: "routeros_port.test", importID: "name=serial0",
		change: [2]string{`"57600"`, `"115200"`},
	},
	{
		name: "routeros_system_ptp",
		config: `
resource "routeros_system_ptp" "test" {
  name      = "upgrade"
  comment   = ""
  priority1 = "128"
  disabled  = true
}
`,
		importOf: "routeros_system_ptp.test", importID: "name=upgrade",
		change: [2]string{`"128"`, `"127"`},
	},
	{
		name: "routeros_system_ptp_port",
		config: `
resource "routeros_system_ptp" "port" {
  name     = "upgrade-port"
  disabled = true
}

resource "routeros_system_ptp_port" "test" {
  ptp       = routeros_system_ptp.port.name
  interface = "ether3"
  comment   = ""
  disabled  = true
}
`,
		importOf: "routeros_system_ptp_port.test", importID: "ptp=upgrade-port",
		change: [2]string{`comment   = ""`, `comment   = "changed"`},
	},
	{
		name: "routeros_system_routerboard_button_mode",
		config: `
resource "routeros_system_routerboard_button_mode" "test" {
  enabled   = false
  hold_time = "0s..1m"
  on_event  = ""
}
`,
		importOf: "routeros_system_routerboard_button_mode.test", importID: ".",
		change: [2]string{`"0s..1m"`, `"0s..2m"`},
	},
	{
		name: "routeros_system_routerboard_button_reset",
		config: `
resource "routeros_system_routerboard_button_reset" "test" {
  enabled   = false
  hold_time = "0s..1m"
  on_event  = ""
}
`,
		importOf: "routeros_system_routerboard_button_reset.test", importID: ".",
		change: [2]string{`"0s..1m"`, `"0s..2m"`},
	},
	{
		name: "routeros_system_routerboard_button_wps",
		config: `
resource "routeros_system_routerboard_button_wps" "test" {
  enabled   = false
  hold_time = "0s..1m"
  on_event  = ""
}
`,
		importOf: "routeros_system_routerboard_button_wps.test", importID: ".",
		change: [2]string{`"0s..1m"`, `"0s..2m"`},
	},
	{
		name: "routeros_system_routerboard_settings",
		config: `
resource "routeros_system_routerboard_settings" "test" {
  auto_upgrade = false
  silent_boot  = false
}
`,
		importOf: "routeros_system_routerboard_settings.test", importID: ".",
		change: [2]string{"silent_boot  = false", "silent_boot  = true"},
	},
	{
		name: "routeros_system_routerboard_usb",
		config: `
resource "routeros_system_routerboard_usb" "test" {
  usb_mode = "automatic"
}
`,
		importOf: "routeros_system_routerboard_usb.test", importID: ".",
		change: [2]string{`"automatic"`, `"force-host"`},
	},
}

const systemPEM = `<<-EOT
    -----BEGIN CERTIFICATE-----
    MIIBlTCCATugAwIBAgIINLsws71B5zIwCgYIKoZIzj0EAwIwHzEdMBsGA1UEAwwU
    RXh0ZXJuYWwgQ2VydGlmaWNhdGUwHhcNMjQwNTE3MjEyOTUzWhcNMjUwNTE3MjEy
    OTUzWjAfMR0wGwYDVQQDDBRFeHRlcm5hbCBDZXJ0aWZpY2F0ZTBZMBMGByqGSM49
    AgEGCCqGSM49AwEHA0IABKE1g0Qj4ujIold9tklu2z4BUu/K7xDFF5YmedtOfJyM
    1/80APNboqn71y4m4XNE1JNtQuR2bSZPHVrzODkR16ujYTBfMA8GA1UdEwEB/wQF
    MAMBAf8wDgYDVR0PAQH/BAQDAgG2MB0GA1UdJQQWMBQGCCsGAQUFBwMBBggrBgEF
    BQcDAjAdBgNVHQ4EFgQUNXd5bvluIV9YAhGc5yMHc6OzXpMwCgYIKoZIzj0EAwID
    SAAwRQIhAODte/qS6CE30cvnQpxP/ObWBPIPZnHtkFHIIC1AOSXwAiBGCGQE+aJY
    W72Rw0Y1ckvlt6sU0urkzGuj5wxVF/gSYA==
    -----END CERTIFICATE-----
  EOT`

const systemCA = `
resource "routeros_system_certificate" "ca" {
  name        = "upgrade-ca"
  common_name = "Upgrade CA"
  key_size    = "prime256v1"
  key_usage   = ["key-cert-sign", "crl-sign"]
  trusted     = true
  sign {
  }
}
`

var fileAndCertificateUpgrades = []upgradeCase{
	{
		name: "routeros_system_certificate", // a CA, and a certificate that it has signed
		config: systemCA + `
resource "routeros_system_certificate" "signed" {
  name             = "upgrade-signed"
  common_name      = "upgrade.example.com"
  key_size         = "prime256v1"
  key_usage        = ["digital-signature", "tls-server"]
  subject_alt_name = "DNS:upgrade.example.com"
  sign {
    ca = routeros_system_certificate.ca.name
  }
}
`,
		change: [2]string{"trusted     = true", "trusted     = false"},
	},
	{
		name: "routeros_system_certificate", // not signed yet
		config: `
resource "routeros_system_certificate" "template" {
  name        = "upgrade-template"
  common_name = "template.example.com"
  days_valid  = 100
  key_size    = "prime256v1"
}
`,
		importOf: "routeros_system_certificate.template", importID: "name=upgrade-template",
		change: [2]string{`"upgrade-template"`, `"upgrade-renamed"`},
	},
	{
		name: "routeros_system_certificate", // from a file
		config: `
resource "routeros_system_certificate" "external" {
  name        = "upgrade-external"
  common_name = "External Certificate"
  trusted     = true
  import {
    cert_file_content = ` + systemPEM + `
  }
}
`,
		change: [2]string{"trusted     = true", "trusted     = false"},
	},
	{
		name: "routeros_system_certificate_scep_server",
		config: systemCA + `
resource "routeros_system_certificate_scep_server" "test" {
  ca_cert          = routeros_system_certificate.ca.name
  path             = "/scep/upgrade"
  days_valid       = 30
  request_lifetime = "2h"
  disabled         = false
}
`,
		importOf: "routeros_system_certificate_scep_server.test", importID: "path=/scep/upgrade",
		change: [2]string{"= 30", "= 31"},
	},
	{
		name: "routeros_ovpn_server",
		config: systemCA + `
resource "routeros_ovpn_server" "test" {
  name             = "upgrade"
  comment          = ""
  disabled         = true
  port             = 1195
  certificate      = routeros_system_certificate.ca.name
  auth             = ["sha256", "sha512"]
  redirect_gateway = ["def1", "ipv6"]
  tls_version      = "only-1.2"
}
`,
		importOf: "routeros_ovpn_server.test", importID: "name=upgrade",
		change: [2]string{"= 1195", "= 1196"},
	},
	{
		name: "routeros_file",
		config: `
resource "routeros_file" "test" {
  name     = "upgrade.txt"
  contents = "upgrade"
}
`,
		importOf: "routeros_file.test", importID: "name=upgrade.txt",
		change:        [2]string{`"upgrade.txt"`, `"upgrade-renamed.txt"`},
		importUpdates: []string{"contents", "last_modified", "size"}, // an import does not read the contents
	},
	{
		name: "routeros_file",
		config: `
resource "routeros_file" "empty" {
  name = "upgrade-empty.txt"
}
`,
		importOf: "routeros_file.empty", importID: "name=upgrade-empty.txt",
		change: [2]string{`"upgrade-empty.txt"`, `"upgrade-empty-renamed.txt"`},
	},
	{
		name: "routeros_file",
		config: `
resource "routeros_file" "secret" {
  name                = "upgrade-secret.txt"
  contents_wo         = "upgrade-file-secret"
  contents_wo_version = 1
}
`,
		change: [2]string{"contents_wo_version = 1", "contents_wo_version = 2"},
	},
	{
		name: "routeros_move_items",
		config: `
resource "routeros_ip_firewall_filter" "one" {
  chain    = "forward"
  action   = "accept"
  comment  = "upgrade-one"
  disabled = true
}

resource "routeros_ip_firewall_filter" "two" {
  chain    = "forward"
  action   = "accept"
  comment  = "upgrade-two"
  disabled = true
}

resource "routeros_move_items" "test" {
  resource_name = "routeros_ip_firewall_filter"
  sequence      = [routeros_ip_firewall_filter.two.id, routeros_ip_firewall_filter.one.id]
}
`,
		change: [2]string{
			"[routeros_ip_firewall_filter.two.id, routeros_ip_firewall_filter.one.id]",
			"[routeros_ip_firewall_filter.one.id, routeros_ip_firewall_filter.two.id]",
		},
	},
}

func allSystemUpgrades() []upgradeCase {
	return slices.Concat(systemUpgrades, userAndBoardUpgrades, fileAndCertificateUpgrades)
}

func TestAccUpgradeSystem(t *testing.T) { testUpgrades(t, allSystemUpgrades()) }

func TestLaneSystemIsCovered(t *testing.T) {
	const noContainers = "the test router does not have the container package"
	testLaneIsCovered(t, frameworkLaneSystem, allSystemUpgrades(), map[string]string{
		"routeros_app": noContainers, "routeros_app_settings": noContainers,
		"routeros_container": noContainers, "routeros_container_config": noContainers,
		"routeros_container_envs": noContainers, "routeros_container_mounts": noContainers,
		"routeros_mac_bootstrap":              "it needs a layer-2 segment, which only the layer-2 job has: see TestAccMacBootstrap",
		"routeros_move_items import":          "it has no import",
		"routeros_system_certificate_acme":    "it needs an ACME server that can reach the router",
		"routeros_system_user_sshkeys import": "the router does not show the key, so v2.24.0 replaces the object after its import",
	})
}

// systemLife is a life with a client instead of a router.
func systemLife(t *testing.T, name string, client any) *life {
	t.Helper()
	testClearProviderEnv(t)
	p := NewProvider()
	p.SetMeta(client)
	server, err := newRouterServer(context.Background(), p, servedNames{resources: []string{name}})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := server.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	r := p.ResourcesMap[name]
	return &life{
		t: t, server: server, name: name, r: r, announced: resp.ResourceSchemas[name].Block, state: cty.NullVal(r.ImpliedType()),
	}
}

// The ID of routeros_move_items is the path, so another path gives another ID.
func TestMoveItemsToAnotherPath(t *testing.T) {
	const filter, nat = "/ip/firewall/filter", "/ip/firewall/nat"
	client := &mockMoveTableClient{transport: TransportAPI, items: map[string][]MikrotikItem{
		filter: {{".id": "*2"}, {".id": "*1"}}, nat: {{".id": "*2"}, {".id": "*1"}},
	}}
	l := systemLife(t, "routeros_move_items", client)
	for _, path := range []string{filter, nat} {
		config := l.config(map[string]cty.Value{"resource_path": cty.StringVal(path), "sequence": textList("*1", "*2")})
		_, planned, private, err := l.plan(config)
		if err == nil {
			err = l.apply(planned, private, config)
		}
		if err != nil {
			t.Fatal(err)
		}
		if id, want := l.state.GetAttr("id").AsString(), strings.ReplaceAll(path[1:], "/", "."); id != want {
			t.Errorf("id = %q after a move in %s, want %q", id, path, want)
		}
	}
}

// Without an unknown value in the plan, these keep the one from before the update until the next refresh.
func TestPlanDoesNotPromiseOldValues(t *testing.T) {
	text := cty.StringVal
	for name, tc := range map[string]struct {
		resource     string
		prior        map[string]cty.Value
		changed      map[string]cty.Value
		unknown, old []string
	}{
		"deployed App": {
			"routeros_app", map[string]cty.Value{"yaml": text("name: a\nservices: {a: {image: a}}"), "disabled": cty.True},
			map[string]cty.Value{"disabled": cty.False}, []string{"running", "status", "ui_url", "ip_address"}, []string{"adopted", "name"},
		},
		"App with another switch": {
			"routeros_app", map[string]cty.Value{"yaml": text("name: a\nservices: {a: {image: a}}"), "disabled": cty.True},
			map[string]cty.Value{"cleanup_on_destroy": cty.True}, nil, []string{"running", "status", "ui_url", "name"},
		},
		"App settings": {
			"routeros_app_settings", map[string]cty.Value{"router_ip": text("192.0.2.1")},
			map[string]cty.Value{"router_ip": text("192.0.2.2")}, []string{"assumed_router_ip"}, []string{"assumed_lan_bridge"},
		},
		"new image": {
			"routeros_container", map[string]cty.Value{"interface": text("veth1"), "remote_image": text("a:1"), "repull_triggers": stringMap(map[string]string{"a": "1"})},
			map[string]cty.Value{"repull_triggers": stringMap(map[string]string{"a": "2"})}, []string{"image_id", "tag", "healthcheck_status"}, []string{"name"},
		},
		"stopped container": {
			"routeros_container", map[string]cty.Value{"interface": text("veth1"), "remote_image": text("a:1"), "running": cty.True},
			map[string]cty.Value{"running": cty.False}, []string{"status", "healthcheck_status"}, []string{"image_id"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := systemLife(t, tc.resource, device726())
			prior := maps.Clone(tc.prior)
			prior["id"] = text("*1")
			for attribute, s := range l.r.Schema {
				if s.ReadOnly() || s.Computed && prior[attribute] == cty.NilVal {
					_, prior[attribute], _ = samples(s, s.AttributeType())
				}
			}
			if tc.resource == "routeros_app" {
				prior["custom"], prior["adopted"], prior["from_app_store"] = cty.True, cty.False, cty.False
			}
			l.state = l.config(prior)
			config := maps.Clone(tc.prior)
			maps.Copy(config, tc.changed)
			_, planned, _, err := l.plan(l.config(config))
			if err != nil {
				t.Fatal(err)
			}
			for _, attribute := range tc.unknown {
				if planned.GetAttr(attribute).IsKnown() {
					t.Errorf("the plan promises the old %s", attribute)
				}
			}
			for _, attribute := range tc.old {
				if !planned.GetAttr(attribute).RawEquals(l.state.GetAttr(attribute)) {
					t.Errorf("the plan changes %s", attribute)
				}
			}
		})
	}
}
