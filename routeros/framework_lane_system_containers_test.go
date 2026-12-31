package routeros

import (
	"os"
	"testing"
)

// containerUpgrades need the optional container package, the container device mode, internet access, and an empty ext4 disk
// in the slot tfacc. They download an image.
func containerUpgrades() []upgradeCase {
	app := func(name, disabled string) string {
		return `
resource "routeros_app" "test" {
  network          = "internal"
  use_https        = false
  disabled         = ` + disabled + `
  yaml             = <<-YAML
name: ` + name + `
descr: upgrade
services:
  worker:
    image: docker.io/library/alpine:3.22
    command: ["/bin/sh", "-c", "while true; do sleep 60; done"]
YAML

  timeouts {
    create = "4m"
    update = "4m"
  }
}
`
	}
	command := func(name string) string {
		return `
resource "routeros_app_` + name + `" "test" {
  numbers  = routeros_app.test.id
  triggers = { request = "first" }
}
`
	}
	again := [2]string{`request = "first"`, `request = "second"`}
	lists := `
resource "routeros_container_mounts" "test" {
  list = "upgrade"
  src  = "/upgrade-a"
  dst  = "/mnt/a"
  mode = "ro"
}

resource "routeros_container_envs" "test" {
  name  = "upgrade"
  key   = "A"
  value = "1"
}
`
	return []upgradeCase{
		{
			name:     "routeros_container_config",
			config:   "\nresource \"routeros_container_config\" \"test\" {\n  memory_max = \"512M\"\n  tmpdir     = \"/tfacc/tmp\"\n}\n",
			importOf: "routeros_container_config.test", importID: ".",
			change: [2]string{`"512M"`, `"256M"`},
		},
		{name: "routeros_container_config", config: "\nresource \"routeros_container_config\" \"test\" {\n  memory_max = \"512M\"\n  tmpdir     = \"\"\n}\n"},
		{
			name: "routeros_container_mounts", config: lists,
			importOf: "routeros_container_mounts.test", importID: "list=upgrade",
			change: [2]string{`"ro"`, `"rw,noexec"`},
		},
		{
			name: "routeros_container_envs", config: lists,
			importOf: "routeros_container_envs.test", importID: "list=upgrade",
			change: [2]string{`value = "1"`, `value = "2"`},
		},
		{
			// v2.24.0 cannot start a container on these versions: the router does not know the argument "number". So this one
			// never runs. The router prints the registry too, and v2.24.0 replaces a container whose image lacks it.
			name: "routeros_container",
			config: lists + `
resource "routeros_interface_veth" "test" {
  name    = "veth-upgrade"
  address = ["192.0.2.2/24"]
  gateway = "192.0.2.1"
}

resource "routeros_container" "test" {
  remote_image = "registry-1.docker.io/library/alpine:3.22"
  interface    = routeros_interface_veth.test.name
  root_dir     = "/tfacc/upgrade-root"
  dns          = "192.0.2.1"
  comment      = ""
  cmd          = "sleep 1000"
  running      = false
  mountlists   = [routeros_container_mounts.test.list]
  envlists     = [routeros_container_envs.test.name]
}
`,
			importOf: "routeros_container.test", importID: "interface=veth-upgrade",
			change: [2]string{`"sleep 1000"`, `"sleep 2000"`},
		},
		{
			name: "routeros_app_settings",
			config: `
resource "routeros_app_settings" "test" {
  disk           = "tfacc"
  router_ip      = "192.0.2.1"
  lan_bridge     = "bridge"
  auto_update    = false
  show_in_webfig = false
}
`,
			importOf: "routeros_app_settings.test", importID: ".",
			change: [2]string{`"192.0.2.1"`, `"192.0.2.3"`},
		},
		{
			name: "routeros_app", config: app("upgrade-off", "true"),
			importOf: "routeros_app.test", importID: "name=upgrade-off",
			change: [2]string{"descr: upgrade", "descr: other"},
		},
		{
			name: "routeros_app", config: app("upgrade-on", "false"),
			change: [2]string{"disabled         = false", "disabled         = true"},
		},
		{name: "routeros_app_restart", config: app("upgrade-restart", "false") + command("restart"), change: again},
		{name: "routeros_app_update", config: app("upgrade-update", "false") + command("update"), change: again},
		{name: "routeros_app_cleanup", config: app("upgrade-cleanup", "true") + command("cleanup"), change: again},
		{
			name: "routeros_apps",
			config: app("upgrade-data", "true") + `
data "routeros_apps" "test" {
  filter = { name = routeros_app.test.name }
}

output "app" {
  value = nonsensitive(data.routeros_apps.test.data[0].name)
}
`,
		},
	}
}

func TestAccUpgradeSystemContainers(t *testing.T) {
	testAccPreCheck(t)
	if os.Getenv("ROS_CONTAINER_TESTS") != "1" || os.Getenv("ROS_APP_RUN_TESTS") != "1" {
		t.Skip("set ROS_CONTAINER_TESTS=1 and ROS_APP_RUN_TESTS=1 on a disposable router with the container package, see containerUpgrades")
	}
	testUpgrades(t, containerUpgrades())
}
