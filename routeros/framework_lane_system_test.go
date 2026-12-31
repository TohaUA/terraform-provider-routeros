package routeros

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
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

// firewallRead reads one disabled entry of every section: the counter of an active one changes. The id is new in every read.
// v2.24.0 could not save what is in newSinceRelease, so an output of that changes with the upgrade.
func firewallRead(name, fixtures string, sections ...string) upgradeCase {
	arguments := fmt.Sprintf("  depends_on = [%[1]s_mangle.test, %[1]s_nat.test, %[1]s_filter.test]", name)
	if name == "routeros_ip_firewall" {
		arguments = strings.Replace(arguments, "]", ", routeros_ip_firewall_addr_list.test]", 1)
	}
	var values []string
	for _, section := range sections {
		added := []string{`""`}
		for _, path := range slices.Sorted(maps.Keys(newSinceRelease)) {
			if attribute, ok := strings.CutPrefix(path, name+"."+section+"."); ok {
				added = append(added, strconv.Quote(attribute))
			}
		}
		values = append(values, fmt.Sprintf("[for entry in data.%s.test.%s : {for name, value in entry : name => value if !contains([%s], name)}]",
			name, section, strings.Join(added, ", ")))
		arguments += "\n  " + section + " {\n    filter = { comment = \"upgrade\" }\n  }"
	}
	return systemRead(name, arguments, "["+strings.Join(values, ", ")+"]", fixtures, fmt.Sprintf(`
resource "%[1]s_nat" "test" {
  chain    = "srcnat"
  action   = "accept"
  comment  = "upgrade"
  disabled = true
}

resource "%[1]s_filter" "test" {
  chain    = "forward"
  action   = "accept"
  comment  = "upgrade"
  disabled = true
}
`, name))
}

const systemFile = `
resource "routeros_file" "test" {
  name     = "upgrade-fixture.txt"
  contents = "upgrade"
}
`

var systemUpgrades = []upgradeCase{
	systemRead("routeros_system_script_environment", "  depends_on = [routeros_system_script.test]",
		`[for v in data.routeros_system_script_environment.test.data : v if v.name == "upgradeFixture"]`, `
resource "routeros_system_script" "test" {
  name           = "upgrade-environment"
  source         = ":global upgradeFixture \"upgrade\""
  launch_trigger = "1"
}
`),
	systemRead("routeros_interface_wifi_radios", "", "data.routeros_interface_wifi_radios.test.data"),
	systemRead("routeros_interface_wifi_monitor", `  arguments = { numbers = routeros_wifi.test.id }`,
		"data.routeros_interface_wifi_monitor.test.data", `
resource "routeros_wifi" "test" {
  name          = "wifi-upgrade"
  mld_name      = "wifi-upgrade"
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
	systemRead("routeros_interface_bridge_host", `  filter = { mac_address = routeros_interface_bridge_host.test.mac_address }`,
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
	firewallRead("routeros_ip_firewall", `
resource "routeros_ip_firewall_addr_list" "test" {
  address  = "192.0.2.72"
  list     = "upgrade"
  comment  = "upgrade"
  disabled = true
}

resource "routeros_ip_firewall_mangle" "test" {
  chain           = "prerouting"
  action          = "mark-packet"
  new_packet_mark = "upgrade"
  comment         = "upgrade"
  disabled        = true
}
`, "address_list", "mangle", "nat", "rules"),
	systemRead("routeros_ip_neighbor", "", "[for n in data.routeros_ip_neighbor.test.neighbors : n.mac_address]"),
	// The test router is in the network of Docker. It does not answer every time within a second.
	systemRead("routeros_mndp_neighbors", "  interface = \"docker0\"\n  timeout   = \"5s\"", "[for n in data.routeros_mndp_neighbors.test.neighbors : n.mac_address]"),
	systemRead("routeros_ip_routes", "  filter = { dst_address = routeros_ip_route.test.dst_address }", "data.routeros_ip_routes.test.routes", `
resource "routeros_ip_route" "test" {
  dst_address = "198.51.100.0/24"
  gateway     = ""
  blackhole   = true
}
`),
	systemRead("routeros_ip_services", "", "[for s in data.routeros_ip_services.test.services : [s.name, s.port, s.disabled]]"),
	systemRead("routeros_ipv6_addresses", "  filter = { address = routeros_ipv6_address.test.address }",
		"data.routeros_ipv6_addresses.test.addresses", `
resource "routeros_ipv6_address" "test" {
  address   = "2001:db8:72::1/64"
  interface = "bridge"
  advertise = false
}
`),
	firewallRead("routeros_ipv6_firewall", `
resource "routeros_ipv6_firewall_mangle" "test" {
  chain           = "prerouting"
  action          = "mark-packet"
  new_packet_mark = "upgrade"
  comment         = "upgrade"
  dscp            = 10
  disabled        = true
}
`, "mangle", "nat", "rules"),
	systemRead("routeros_system_device_mode", "", "data.routeros_system_device_mode.test"),
	systemRead("routeros_system_resource", "", "[data.routeros_system_resource.test.board_name, data.routeros_system_resource.test.version]"),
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
		name: "routeros_system_led_settings",
		config: `
resource "routeros_system_led_settings" "test" {
  all_leds_off = "never"
}
`,
		importOf: "routeros_system_led_settings.test", importID: ".",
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
  address  = "192.0.2.2"
  user     = "upgrade"
  password = "package-source-secret"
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
		change: [2]string{"disabled = true", "disabled = false"},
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
		change: [2]string{`"20h"`, `"10h"`},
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
	{
		name: "routeros_system_ssh_exec", // the router runs a command on itself
		config: `
resource "routeros_system_user" "ssh" {
  name     = "upgrade-ssh"
  group    = "full"
  password = "upgrade-user-secret"
}

resource "routeros_system_ssh_exec" "test" {
  address            = "127.0.0.1"
  user               = routeros_system_user.ssh.name
  password           = "upgrade-user-secret"
  command            = ":put upgrade"
  known_hosts_ignore = true
  triggers           = { run = "one" }
}
`,
		change: [2]string{`"one"`, `"two"`},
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
  name     = "upgrade-min"
  group    = "read"
  address  = ""
  password = "upgrade-user-secret"
}
`,
		importOf: "routeros_system_user.minimal", importID: "name=upgrade-min",
		change: [2]string{`"read"`, `"write"`},
	},
	{
		name: "routeros_system_user_sshkeys",
		config: `
resource "routeros_system_user" "keys" {
  name     = "upgrade-keys"
  group    = "read"
  password = "upgrade-user-secret"
}

resource "routeros_system_user_sshkeys" "test" {
  user    = routeros_system_user.keys.name
  key     = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIJ+a6XP3Bpt/sc7xoCxbGQUmFwwXNf5iYfCo+TTGHJ2n"
  comment = "upgrade"
}
`,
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
		// The change above stays on the router after the destroy, and a filtered run has the other tests on the same router.
		name: "routeros_system_user_aaa",
		config: `
resource "routeros_system_user_aaa" "test" {
  exclude_groups = []
}
`,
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
		name: "routeros_port",
		config: `
resource "routeros_port" "signals" {
  name = "serial0"
  dtr  = "on"
  rts  = "on"
}
`,
		change: [2]string{`dtr  = "on"`, `dtr  = "off"`},
	},
}

// The manual: "setting a new password clears the flag" expired.
func TestNewPasswordClearsExpired(t *testing.T) {
	l := newLife(t, "routeros_system_user", "REST", true)
	l.router.hook = func(_ string, arguments map[string]string) (string, bool) {
		if arguments["password"] == "second" {
			for _, row := range l.router.rows {
				row["expired"] = "false"
			}
			arguments["expired"] = "false"
		}
		return "", false
	}
	for version, password := range []string{"first", "second"} {
		config := l.config(map[string]cty.Value{
			"name": cty.StringVal("a"), "group": cty.StringVal("read"),
			"password": cty.StringVal(password), "password_wo_version": cty.NumberIntVal(int64(version + 1)),
		})
		_, planned, private, err := l.plan(config)
		if err == nil {
			err = l.apply(planned, private, config)
		}
		if err != nil {
			t.Fatal(err)
		}
		if version == 0 { // the password expires
			for _, row := range l.router.rows {
				row["expired"] = "true"
			}
			if err := l.read(); err != nil {
				t.Fatal(err)
			}
		}
	}
	if expired := l.state.GetAttr("expired"); !expired.RawEquals(cty.False) {
		t.Errorf("expired is %#v after a new password", expired)
	}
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
	testLaneIsCovered(t, frameworkLaneSystem, slices.Concat(allSystemUpgrades(), containerUpgrades()), map[string]string{
		"routeros_capsman_actual_interface_configuration": "the test router does not have the wireless package",
		"routeros_interface_ethernet_poe_monitor":         "a virtual router has no PoE port",
		"routeros_interface_lte_show_capabilities":        "a virtual router has no LTE interface",
		"routeros_system_led":                             "a virtual router has no LEDs",
		"routeros_system_led_settings change":             "a virtual router refuses every change: this feature is not supported on this board",
		"routeros_system_routerboard":                     "a virtual router does not have this menu",
		"routeros_system_ssh_exec import":                 "it is a command, so it has no import",
		"routeros_system_ptp":                             "a virtual router does not have this menu",
		"routeros_system_ptp_port":                        "a virtual router does not have this menu",
		"routeros_system_routerboard_button_mode":         "a virtual router does not have this menu",
		"routeros_system_routerboard_button_reset":        "a virtual router does not have this menu",
		"routeros_system_routerboard_button_wps":          "a virtual router does not have this menu",
		"routeros_system_routerboard_settings":            "a virtual router does not have this menu",
		"routeros_system_routerboard_usb":                 "a virtual router does not have this menu",
		"routeros_app_cleanup import":                     "it is a command, so it has no import",
		"routeros_app_restart import":                     "it is a command, so it has no import",
		"routeros_app_update import":                      "it is a command, so it has no import",
		"routeros_mac_bootstrap":                          "it needs a layer-2 segment, which only the layer-2 job has: see TestAccMacBootstrap, and TestResourceMacBootstrapChanges for the plans",
		"routeros_move_items import":                      "it has no import",
		"routeros_system_certificate_acme":                "it needs an ACME server that can reach the router",
		"routeros_system_user_sshkeys change":             "the menu has no set command, so an update fails in v2.24.0 too",
		"routeros_system_user_sshkeys import":             "the router does not show the key, so v2.24.0 replaces the object after its import",
	})
}

// Only a script with a launch_trigger runs in an update.
func TestScriptRunIsInThePlan(t *testing.T) {
	forEachUnsetTransport(t, "routeros_system_script", func(t *testing.T, core *unsetCore) {
		core.router.always = MikrotikItem{"run-count": "3", "last-started": "2026-12-30 10:00:00"}
		config := func(comment, trigger string) unsetConfig {
			c := unsetConfig{"name": cty.StringVal("a"), "source": cty.StringVal("b"), "comment": cty.StringVal(comment)}
			if trigger != "" {
				c["launch_trigger"] = cty.StringVal(trigger)
			}
			return c
		}
		unknown := func(name, trigger string) unsetConfig {
			c := config("a", trigger)
			c[name] = cty.UnknownVal(cty.String)
			return c
		}
		noComment := config("a", "1")
		delete(noComment, "comment")
		with := func(name string, value cty.Value) unsetConfig {
			c := config("a", "1")
			c[name] = value
			return c
		}
		for _, tc := range []struct {
			name          string
			before, after unsetConfig
			runs          bool
		}{
			{"source changed", config("a", "1"), with("source", cty.StringVal("c")), true},
			{"name changed", config("a", "1"), with("name", cty.StringVal("c")), true},
			{"policy changed", with("policy", textSet("read")), with("policy", textSet("write")), true},
			{"permissions changed", config("a", "1"), with("dont_require_permissions", cty.True), true},
			{"first trigger is unknown", config("a", ""), unknown("launch_trigger", ""), true},
			{"first comment is unknown", noComment, unknown("comment", "1"), true},
			{"no trigger", config("a", ""), config("b", ""), false},
			{"trigger removed", config("a", "1"), config("a", ""), false},
			{"trigger changed", config("a", "1"), config("a", "2"), true},
			{"comment changed", config("a", "1"), config("b", "1"), true},
			{"nothing changed", config("a", "1"), config("a", "1"), false},
		} {
			if _, err := core.tryApply(tc.before); err != nil {
				t.Fatal(err)
			}
			planned, _ := core.plan(tc.after)
			for _, name := range []string{"last_started", "run_count"} {
				if known := planned.GetAttr(name).IsKnown(); known == tc.runs {
					t.Errorf("%s: %s is known in the plan: %t", tc.name, name, known)
				}
			}
		}
	})
}

// An imported clock has no applied time. With the Framework it stays so after an update of another attribute, and the first
// configured time is not written. SDKv2, as in v2.24.0, takes the time of the router for the applied one in that update, so it
// writes the configured one later.
func TestImportedClockKeepsItsTimeAfterAnUpdate(t *testing.T) {
	forEachUnsetTransport(t, "routeros_system_clock", func(t *testing.T, core *unsetCore) {
		core.router.rows = map[string]MikrotikItem{"*1": {"time-zone-name": "UTC", "date": "2026-12-30", "time": "10:00:00"}}
		core.upgradeState(map[string]any{"id": "system.clock", "time_zone_name": "UTC"})
		zone := unsetConfig{"time_zone_name": cty.StringVal("Etc/GMT-1")}
		core.apply(zone)
		zone["time"] = cty.StringVal("12:00:00")
		core.apply(zone)
		var written []string
		for _, sent := range core.router.sets {
			if value, ok := sent["time"]; ok {
				written = append(written, value)
			}
		}
		if framework := !core.server.onSDK; framework && len(written) != 0 || !framework && !slices.Equal(written, []string{"12:00:00"}) {
			t.Errorf("Framework %t: the times %v were written", framework, written)
		}
		core.wantText("time", "12:00:00")
		core.wantNoChange(zone)
	})
}

// After an import the state has no value where the router prints none. An empty configured value is sent once at most, and not
// again with each change of an argument that only the provider uses: a needless set can restart the App.
func TestImportedAppGetsNoNeedlessSet(t *testing.T) {
	forEachUnsetTransport(t, "routeros_app", func(t *testing.T, core *unsetCore) {
		row := MikrotikItem{".id": "*1", "name": "a", "custom": "true", "disabled": "true", "yaml": "name: a\nservices: {web: {image: b}}"}
		core.router.rows = map[string]MikrotikItem{"*1": maps.Clone(row)}
		core.router.hook = func(command string, args map[string]string) (string, bool) {
			maps.DeleteFunc(args, func(_, value string) bool { return command == "set" && value == "" })
			return "", false
		}
		core.upgradeState(map[string]any{"id": "*1", "name": "a", "custom": true, "disabled": true, "yaml": row["yaml"]})
		for i, cleanup := range []bool{true, false, true} {
			core.apply(unsetConfig{"yaml": cty.StringVal(row["yaml"]), "environment": cty.StringVal(""), "cleanup_on_destroy": cty.BoolVal(cleanup)})
			if sets := core.router.setCount(); sets > 1 {
				t.Fatalf("%d set commands after %d changes of cleanup_on_destroy", sets, i+1)
			}
		}
	})
}

// systemLife is a life with a client instead of a router.
func systemLife(t *testing.T, name string, client any) *life {
	t.Helper()
	testClearProviderEnv(t)
	p := NewProvider()
	p.SetMeta(client)
	server := newRouterServer(p)
	resp, err := server.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	r := p.ResourcesMap[name]
	return &life{
		t: t, server: server, name: name, r: r, announced: resp.ResourceSchemas[name].Block, state: cty.NullVal(r.ImpliedType()),
	}
}

// The ID of routeros_move_items is the path, so another path gives another ID, also after a move that failed.
func TestMoveItemsToAnotherPath(t *testing.T) {
	for attribute, paths := range map[string][2]string{
		"resource_path": {"/ip/firewall/filter", "/ip/firewall/nat"},
		"resource_name": {"routeros_ip_firewall_filter", "routeros_ip_firewall_nat"},
	} {
		for name, failure := range map[string][]string{
			"moved": nil, "missing entry before": {"*9", "*2"}, "anchor in sequence before": {"*1", "*2", "anchor"}, "one entry before": {"*1"},
		} {
			t.Run(attribute+"/"+name, func(t *testing.T) {
				client := &mockMoveTableClient{transport: TransportAPI, items: map[string][]MikrotikItem{
					"/ip/firewall/filter": {{".id": "*2"}, {".id": "*1"}}, "/ip/firewall/nat": {{".id": "*2"}, {".id": "*1"}},
				}}
				l := systemLife(t, "routeros_move_items", client)
				move := func(path string, sequence ...string) error {
					t.Helper()
					values := map[string]cty.Value{attribute: cty.StringVal(path)}
					if len(sequence) == 3 {
						values["anchor_rule"], sequence = cty.StringVal(sequence[0]), sequence[:2]
					}
					values["sequence"] = textList(sequence...)
					config := l.config(values)
					_, planned, private, err := l.plan(config)
					if err != nil {
						t.Fatal(err)
					}
					return l.apply(planned, private, config)
				}
				if err := move(paths[0], "*1", "*2"); err != nil {
					t.Fatal(err)
				}
				if failure != nil {
					if err := move(paths[1], failure...); err == nil {
						t.Fatal("the wrong move worked")
					}
				}
				if err := move(paths[1], "*1", "*2"); err != nil {
					t.Fatal(err)
				}
				if id := l.state.GetAttr("id").AsString(); id != "ip.firewall.nat" {
					t.Errorf("id = %q", id)
				}
			})
		}
	}
}

// v2.24.0 leaves the ID of the old path in the state if the move to another one fails.
func TestMoveItemsRepairsTheID(t *testing.T) {
	l := systemLife(t, "routeros_move_items", &mockMoveTableClient{transport: TransportAPI, items: map[string][]MikrotikItem{
		"/ip/firewall/nat": {{".id": "*1"}, {".id": "*2"}},
	}})
	l.state = l.config(map[string]cty.Value{
		"id": cty.StringVal("ip.firewall.filter"), "resource_path": cty.StringVal("/ip/firewall/nat"), "sequence": textList("*1", "*2"),
	})
	if err := l.read(); err != nil {
		t.Fatal(err)
	}
	if id := l.state.GetAttr("id").AsString(); id != "ip.firewall.nat" {
		t.Errorf("id = %q after a read", id)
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
			map[string]cty.Value{"disabled": cty.False}, []string{"running", "status", "ui_url", "ip_address"}, []string{"adopted", "name", "description", "default_network"},
		},
		"App that updates itself": { // the update waits until the App runs
			"routeros_app", map[string]cty.Value{"yaml": text("name: a\nservices: {a: {image: a}}"), "disabled": cty.False},
			map[string]cty.Value{"auto_update": cty.True}, []string{"running", "status", "ui_url"}, []string{"description", "app_store_url"},
		},
		"App with another switch": {
			"routeros_app", map[string]cty.Value{"yaml": text("name: a\nservices: {a: {image: a}}"), "disabled": cty.True},
			map[string]cty.Value{"cleanup_on_destroy": cty.True}, nil, []string{"running", "status", "ui_url", "name"},
		},
		"App settings": {
			"routeros_app_settings", map[string]cty.Value{"router_ip": text("192.0.2.1")},
			map[string]cty.Value{"router_ip": text("192.0.2.2")}, []string{"assumed_router_ip"}, []string{"assumed_lan_bridge"},
		},
		"App media path": {
			"routeros_app_settings", map[string]cty.Value{"media_path": text("a")},
			map[string]cty.Value{"media_path": text("b")}, []string{"assumed_media_path", "assumed_download_path"}, []string{"assumed_router_ip"},
		},
		"port signals": {
			"routeros_port", map[string]cty.Value{"name": text("serial0"), "rts": text("on")},
			map[string]cty.Value{"rts": text("off")}, []string{"line_state"}, nil,
		},
		"port speed": {
			"routeros_port", map[string]cty.Value{"name": text("serial0"), "baud_rate": text("57600")},
			map[string]cty.Value{"baud_rate": text("115200")}, nil, []string{"line_state"},
		},
		"new image": {
			"routeros_container", map[string]cty.Value{"interface": text("veth1"), "remote_image": text("a:1"), "repull_triggers": stringMap(map[string]string{"a": "1"})},
			map[string]cty.Value{"repull_triggers": stringMap(map[string]string{"a": "2"})}, []string{"image_id", "tag", "healthcheck_status"}, []string{"name"},
		},
		"other command": {
			"routeros_container", map[string]cty.Value{"interface": text("veth1"), "remote_image": text("a:1"), "cmd": text("a")},
			map[string]cty.Value{"cmd": text("b")}, []string{"status", "healthcheck_status", "restart_count"}, []string{"image_id", "workdir"},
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

// The reset of a removed setting is an update too: it restarts a container, and moves the paths of the Apps.
func TestResetReadsWhatItChanges(t *testing.T) {
	for _, tc := range []struct {
		resource, removed string
		config            unsetConfig
		reported          map[string]string
	}{
		{"routeros_container", "restart_policy", containerConfig(unsetConfig{"restart_policy": cty.StringVal("always")}),
			map[string]string{"healthcheck_status": "healthcheck-status", "memory_current": "memory-current"}},
		{"routeros_app_settings", "disk", unsetConfig{"disk": cty.StringVal("disk1")},
			map[string]string{"assumed_media_path": "assumed-media-path", "assumed_download_path": "assumed-download-path"}},
	} {
		t.Run(tc.resource, func(t *testing.T) {
			var row MikrotikItem
			if tc.resource == "routeros_app_settings" {
				row = MikrotikItem{}
			}
			forEachResetTransport(t, tc.resource, resetRemoved, row, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
				if row == nil {
					containerRow(core, new([]string))
				}
				report := func(value string) {
					core.router.always = MikrotikItem{}
					for _, name := range tc.reported {
						core.router.always[name] = value
					}
				}
				report("before")
				core.apply(tc.config)
				execute := core.router.hook
				core.router.hook = func(command string, args map[string]string) (string, bool) {
					if command == "set" {
						report("after") // not before the plan
					}
					if execute == nil {
						return "", false
					}
					return execute(command, args)
				}
				config := maps.Clone(tc.config)
				delete(config, tc.removed)
				core.apply(config)
				for attribute := range tc.reported {
					core.wantText(attribute, "after")
				}
			})
		})
	}
}

// A removed argument of a certificate leads to the same action and the same commands as with SDKv2.
func TestCertificateRemovalsAreTheSame(t *testing.T) {
	testClearProviderEnv(t)
	text := cty.StringVal
	values := map[string]cty.Value{
		"country": text("UA"), "key_size": text("4096"), "key_usage": textSet("crl-sign", "tls-server"), "trust_store": text("www"),
		"days_valid": cty.NumberIntVal(30), "trusted": cty.True, "import_wo_version": cty.NumberIntVal(1),
	}
	block := func(r *schema.Resource, name string, set map[string]cty.Value) cty.Value {
		all := map[string]cty.Value{}
		for attribute, s := range r.Schema[name].Elem.(*schema.Resource).Schema {
			all[attribute] = cty.NullVal(s.AttributeType())
		}
		maps.Copy(all, set)
		if name == "import" {
			return cty.ListVal([]cty.Value{cty.ObjectVal(all)})
		}
		return cty.SetVal([]cty.Value{cty.ObjectVal(all)})
	}
	type input struct {
		Attribute string         `json:"attribute"`
		Transport string         `json:"transport"`
		Reset     bool           `json:"reset"`
		Renamed   bool           `json:"renamed"` // an update sends the other attributes too
		With      recordedObject `json:"with"`
		Without   recordedObject `json:"without"`
	}
	const name = "routeros_system_certificate"
	if !isCompared(name) {
		return
	}
	life := func(in input, framework bool) (got []string) {
		l := newComparedLife(t, name, in.Transport, framework)
		if in.Reset {
			l.resetRemoved()
		}
		note := func(format string, arguments ...any) { got = append(got, fmt.Sprintf(format, arguments...)) }
		l.router.hook = func(command string, arguments map[string]string) (string, bool) {
			if command == "print" {
				return "", false
			}
			_, sent := l.withoutNew(nil, []MikrotikItem{arguments})
			if len(sent[0]) > 1 || len(sent[0]) == len(arguments) { // or it had only new ones in it
				note("%s %v", command, map[string]string(sent[0]))
			}
			if command == "import" || command == "add-scep" {
				l.router.rows["*9"] = MikrotikItem{".id": "*9", "name": "a", "common-name": "b"}
			}
			return "", command != "add" && command != "set" && command != "remove"
		}
		with, without := argumentsOf(t, l.name, l.r, in.With), argumentsOf(t, l.name, l.r, in.Without)
		_, planned, private, err := l.plan(with)
		if err == nil {
			err = l.apply(planned, private, with)
		}
		if err == nil {
			err = l.read()
		}
		if err != nil {
			t.Fatalf("%s, framework %t: %v", in.Attribute, framework, err)
		}
		note("removed")
		action, planned, private, err := l.plan(without)
		note("%s, error %s", action, errorText(err))
		switch {
		case err != nil || action == "nothing":
			return got
		case action == "replace": // Terraform plans the new object again
			l.state = cty.NullVal(l.state.Type())
			if _, planned, private, err = l.plan(without); err != nil {
				t.Fatal(err)
			}
		}
		note("apply error %s", errorText(l.apply(planned, private, without)))
		if err := l.read(); err != nil {
			t.Fatal(err)
		}
		action, _, _, err = l.plan(without)
		note("%s, error %s", action, errorText(err))
		return got
	}
	cases := sdkCases(t, "certificate removals", name, func(in input) []string { return life(in, false) }, func(run func(input) []string) {
		l := newComparedLife(t, name, "REST", true).asRecorded()
		for _, attribute := range slices.Sorted(maps.Keys(l.r.Schema)) {
			s := l.r.Schema[attribute]
			if !s.Optional || strings.HasPrefix(attribute, "___") {
				continue
			}
			required := map[string]cty.Value{"name": text("a"), "common_name": text("b")}
			with := maps.Clone(required)
			switch value, ok := values[attribute]; {
			case ok:
				with[attribute] = value
			case attribute == "sign":
				with[attribute] = block(l.r, attribute, map[string]cty.Value{"ca": text("ca")})
			case attribute == "sign_via_scep":
				with[attribute] = block(l.r, attribute, map[string]cty.Value{"scep_url": text("http://192.0.2.1/scep")})
			case attribute == "import":
				with[attribute] = block(l.r, attribute, map[string]cty.Value{"cert_file_name": text("a.crt")})
			default:
				with[attribute], _, _ = samples(s, s.AttributeType())
			}
			for _, transport := range testNames {
				for i := range 4 {
					in := input{Attribute: attribute, Transport: transport, Reset: i&1 != 0, Renamed: i&2 != 0, With: toRecord(l.config(with))}
					if required["name"] = text("a"); in.Renamed {
						required["name"] = text("c")
					}
					in.Without = toRecord(l.config(required))
					run(in)
				}
			}
		}
	})
	for _, c := range cases {
		if got := life(c.In, true); !slices.Equal(got, c.Out) {
			t.Errorf("%s over %s, reset %t, renamed %t\nFramework:\n%s\nSDK:\n%s", c.In.Attribute, c.In.Transport, c.In.Reset, c.In.Renamed,
				strings.Join(got, "\n"), strings.Join(c.Out, "\n"))
		}
	}
	if len(cases) == 0 {
		t.Error("nothing compared")
	}
}
