package routeros

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// userManagerUpgrades need the optional user-manager package.
var userManagerUpgrades = []upgradeCase{
	{
		name: "routeros_user_manager_settings",
		config: `
resource "routeros_user_manager_settings" "test" {
  enabled             = true
  accounting_port     = 1813
  authentication_port = 1812
  certificate         = "none"
  use_profiles        = false
}
`,
		importOf: "routeros_user_manager_settings.test", importID: ".",
		change: [2]string{"use_profiles        = false", "use_profiles        = true"},
	},
	{
		name: "routeros_user_manager_advanced",
		config: `
resource "routeros_user_manager_advanced" "test" {
  paypal_allow                    = false
  paypal_currency                 = "USD"
  paypal_signature                = ""
  paypal_user                     = ""
  web_private_username            = "um-upgrade"
  web_private_password            = "upgrade"
  web_private_password_wo_version = 1
}
`,
		change: [2]string{`"um-upgrade"`, `"um-upgraded"`},
	},
	{
		name: "routeros_user_manager_advanced",
		config: `
resource "routeros_user_manager_advanced" "minimal" {
  paypal_use_sandbox   = false
  web_private_username = "" # the router keeps the one of the case above
}
`,
		importOf: "routeros_user_manager_advanced.minimal", importID: ".",
		change: [2]string{"paypal_use_sandbox   = false", "paypal_use_sandbox   = true"},
	},
	{
		name: "routeros_user_manager_attribute",
		config: `
resource "routeros_user_manager_attribute" "test" {
  name         = "Upgrade-Test"
  packet_types = ["access-accept"]
  type_id      = 250
  value_type   = "string"
}
`,
		importOf: "routeros_user_manager_attribute.test", importID: "name=Upgrade-Test",
		change: [2]string{`["access-accept"]`, `["access-accept", "access-challenge"]`},
	},
	{
		name: "routeros_user_manager_limitation",
		config: `
resource "routeros_user_manager_limitation" "test" {
  name                      = "um-upgrade"
  download_limit            = 1024
  upload_limit              = 0
  uptime_limit              = "10d"
  rate_limit_rx             = 1000000
  rate_limit_tx             = 1000000
  rate_limit_burst_time_rx  = "10s"
  reset_counters_interval   = "daily"
  reset_counters_start_time = "2026-01-01 00:00:00"
}
`,
		importOf: "routeros_user_manager_limitation.test", importID: "name=um-upgrade",
		change: [2]string{"download_limit            = 1024", "download_limit            = 2048"},
	},
	{
		name: "routeros_user_manager_limitation",
		config: `
resource "routeros_user_manager_limitation" "minimal" {
  name = "um-upgrade-min"
}
`,
		importOf: "routeros_user_manager_limitation.minimal", importID: "name=um-upgrade-min",
		change: [2]string{`"um-upgrade-min"`, `"um-upgraded-min"`},
	},
	{
		name: "routeros_user_manager_profile",
		config: `
resource "routeros_user_manager_profile" "test" {
  name                  = "um-upgrade"
  name_for_users        = "Upgrade"
  override_shared_users = "off"
  price                 = 0.02
  starts_when           = "first-auth"
  validity              = "4w2d"
}
`,
		importOf: "routeros_user_manager_profile.test", importID: "name=um-upgrade",
		change: [2]string{"price                 = 0.02", "price                 = 1.5"},
	},
	{
		name: "routeros_user_manager_profile_limitation",
		config: `
resource "routeros_user_manager_limitation" "limitation" {
  name = "um-upgrade"
}

resource "routeros_user_manager_profile" "limitation" {
  name = "um-upgrade"
}

resource "routeros_user_manager_profile_limitation" "test" {
  limitation = routeros_user_manager_limitation.limitation.name
  profile    = routeros_user_manager_profile.limitation.name
  from_time  = "0s"
  till_time  = "6h"
  weekdays   = ["sunday", "saturday"]
}
`,
		importOf: "routeros_user_manager_profile_limitation.test", importID: "profile=um-upgrade",
		change: [2]string{`"6h"`, `"7h"`},
	},
	{
		name: "routeros_user_manager_router",
		config: `
resource "routeros_user_manager_router" "test" {
  address                  = "192.0.2.7"
  name                     = "um-upgrade"
  coa_port                 = 3799
  disabled                 = false
  shared_secret            = "upgrade"
  shared_secret_wo_version = 1
}
`,
		change: [2]string{"disabled                 = false", "disabled                 = true"},
	},
	{
		name: "routeros_user_manager_router",
		config: `
resource "routeros_user_manager_router" "minimal" {
  address = "192.0.2.8"
  name    = "um-upgrade-min"
}
`,
		importOf: "routeros_user_manager_router.minimal", importID: "name=um-upgrade-min",
		change: [2]string{`"192.0.2.8"`, `"192.0.2.9"`},
	},
	{
		name: "routeros_user_manager_user_group",
		config: `
resource "routeros_user_manager_user_group" "test" {
  name        = "um-upgrade"
  attributes  = ["Mikrotik-Wireless-Comment:Test Group", "Mikrotik-Wireless-VLANID:100"]
  inner_auths = ["ttls-chap", "ttls-pap"]
  outer_auths = ["chap", "pap"]
}
`,
		importOf: "routeros_user_manager_user_group.test", importID: "name=um-upgrade",
		change: [2]string{`"Mikrotik-Wireless-VLANID:100"`, `"Mikrotik-Wireless-VLANID:101"`},
	},
	{
		name: "routeros_user_manager_user_group",
		config: `
resource "routeros_user_manager_user_group" "minimal" {
  name        = "um-upgrade-min"
  attributes  = []
  inner_auths = []
  outer_auths = ["pap"]
}
`,
		change: [2]string{`["pap"]`, `["pap", "chap"]`},
	},
	{
		name: "routeros_user_manager_user",
		config: `
resource "routeros_user_manager_user_group" "user" {
  name = "um-upgrade-user"
}

resource "routeros_user_manager_user" "test" {
  attributes          = ["Mikrotik-Wireless-VLANID:100"]
  caller_id           = ""
  comment             = ""
  disabled            = false
  group               = routeros_user_manager_user_group.user.name
  name                = "um-upgrade"
  password            = "upgrade"
  password_wo_version = 1
  shared_users        = "unlimited"
}
`,
		change: [2]string{`"unlimited"`, `"2"`},
	},
	{
		name: "routeros_user_manager_user",
		config: `
resource "routeros_user_manager_user" "minimal" {
  name = "um-upgrade-min"
}
`,
		importOf: "routeros_user_manager_user.minimal", importID: "name=um-upgrade-min",
		change: [2]string{`name = "um-upgrade-min"`, "name = \"um-upgrade-min\"\n  caller_id = \"02:00:5E:00:53:01\""},
	},
	{
		name: "routeros_user_manager_user_profile",
		config: `
resource "routeros_user_manager_profile" "first" {
  name = "um-upgrade-first"
}

resource "routeros_user_manager_user" "profile" {
  name = "um-upgrade-profile"
}

resource "routeros_user_manager_user_profile" "test" {
  profile = routeros_user_manager_profile.first.name
  user    = routeros_user_manager_user.profile.name
}
`,
		importOf: "routeros_user_manager_user_profile.test", importID: "user=um-upgrade-profile",
	},
	{
		name: "routeros_user_manager_database",
		config: `
resource "routeros_user_manager_database" "test" {
  db_path = "/user-manager5"
}
`,
		importOf: "routeros_user_manager_database.test", importID: ".",
		change: [2]string{`"/user-manager5"`, `"/user-manager5-upgrade"`},
	},
}

func TestAccUpgradeInterfacesUserManager(t *testing.T) {
	testAccPreCheck(t)
	if os.Getenv("ROS_USER_MANAGER_TESTS") != "1" {
		t.Skip("set ROS_USER_MANAGER_TESTS=1 on a disposable router with the user-manager package installed")
	}
	cases := slices.Clone(userManagerUpgrades)
	if strings.HasPrefix(os.Getenv("ROS_VERSION"), "7.26") {
		// RouterOS 7.26 prints allowed-auth-methods and offered-eap-methods instead, which v2.24.0 does not know.
		for i := range cases {
			if cases[i].importOf == "routeros_user_manager_user_group.test" {
				cases[i].importUpdates = []string{"inner_auths", "outer_auths"}
			}
		}
	}
	testUpgrades(t, cases)
}
