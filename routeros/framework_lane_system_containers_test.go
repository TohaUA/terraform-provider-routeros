package routeros

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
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

func testAccContainersPreCheck(t *testing.T) {
	t.Helper()
	testAccPreCheck(t)
	if os.Getenv("ROS_CONTAINER_TESTS") != "1" || os.Getenv("ROS_APP_RUN_TESTS") != "1" {
		t.Skip("set ROS_CONTAINER_TESTS=1 and ROS_APP_RUN_TESTS=1 on a disposable router with the container package, see containerUpgrades")
	}
}

func TestAccUpgradeSystemContainers(t *testing.T) {
	testAccContainersPreCheck(t)
	testUpgrades(t, containerUpgrades())
}

// An import reads the lists of a container into mountlists and envlists. If the configuration has the former names, an update
// has to save them, so that their later removal clears the lists on the router.
func TestAccContainerFormerNamesAfterImport(t *testing.T) {
	testAccContainersPreCheck(t)
	cases := containerUpgrades()
	tc := cases[slices.IndexFunc(cases, func(tc upgradeCase) bool { return tc.name == "routeros_container" })]
	none := strings.NewReplacer(
		"  mountlists   = [routeros_container_mounts.test.list]\n", "",
		"  envlists     = [routeros_container_envs.test.name]\n", "",
	).Replace(tc.config)
	former := strings.Replace(none, "  running      = false\n", `  running      = false
  mounts       = [routeros_container_mounts.test.list]
  envlist      = routeros_container_envs.test.name
`, 1)
	update := func(config string) string { return strings.Replace(config, tc.change[0], tc.change[1], 1) }

	lists := func(want string) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			client, err := testAccActionClient()
			if err != nil {
				return err
			}
			rows, err := ReadItems(&ItemId{Type: Id, Value: s.RootModule().Resources[tc.importOf].Primary.ID}, "/container", client)
			if err != nil {
				return err
			}
			if len(*rows) != 1 || (*rows)[0]["mountlists"] != want || (*rows)[0]["envlists"] != want {
				return fmt.Errorf("the router has %d containers, want one with the lists %q", len(*rows), want)
			}
			return nil
		}
	}
	step := func(config, want string, action plancheck.ResourceActionType) resource.TestStep {
		return resource.TestStep{
			Config: providerConfig + config, Check: lists(want),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(tc.importOf, action)}},
		}
	}
	for name, steps := range map[string][]resource.TestStep{
		"update with the import": {
			step(importing(update(former), tc), "upgrade", plancheck.ResourceActionUpdate),
			step(update(none), "", plancheck.ResourceActionUpdate),
		},
		"update after the import": {
			step(importing(former, tc), "upgrade", plancheck.ResourceActionNoop),
			step(update(former), "upgrade", plancheck.ResourceActionUpdate),
			step(update(none), "", plancheck.ResourceActionUpdate),
		},
	} {
		for _, transport := range testNames {
			t.Run(name+"/"+transport, func(t *testing.T) {
				resource.Test(t, resource.TestCase{
					PreCheck:                 func() { testSetTransportEnv(t, transport) },
					ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
					Steps: append([]resource.TestStep{
						step(tc.config, "upgrade", plancheck.ResourceActionCreate),
						{Config: providerConfig + forget(tc)},
					}, steps...),
				})
			})
		}
	}
}
