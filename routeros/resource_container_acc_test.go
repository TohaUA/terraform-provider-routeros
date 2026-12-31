package routeros

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

func testAccContainerPreCheck(t *testing.T) {
	t.Helper()
	testAccPreCheck(t)
	host := reHost.FindStringSubmatch(os.Getenv("ROS_HOSTURL"))[1]
	client, err := newApiClient(context.Background(), host+":8728", os.Getenv("ROS_USERNAME"), os.Getenv("ROS_PASSWORD"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if session, err := client.pool.acquire(); err == nil {
			client.pool.release(session, false)
		}
	})
	if err := client.SendRequest(crudRead, &URL{Path: "/container/mounts"}, nil, &[]MikrotikItem{}); err != nil {
		if strings.Contains(err.Error(), "no such command") {
			t.Skip("the container package is not installed on this RouterOS device")
		}
		t.Fatal(err)
	}
}

var emptyPlan = resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}

const testAccContainerLists = `
resource "routeros_container_mounts" "a" {
  list = "tf-acc"
  src  = "tf-acc-a"
  dst  = "/mnt/a"
  mode = "ro"
}

resource "routeros_container_mounts" "b" {
  %s     = "tf-acc"
  src      = "tf-acc-b"
  dst      = "/mnt/b"
  mode     = "rw,noexec"
  disabled = %t
}

resource "routeros_container_envs" "a" {
  name     = "tf-acc"
  key      = "A"
  value    = "1"
  disabled = false
}

resource "routeros_container_config" "test" {
  memory_max = "512M"
}
`

// Needs the container package, but not the container device mode.
func TestAccContainerLists(t *testing.T) {
	testAccContainerPreCheck(t)
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			list := fmt.Sprintf(testAccContainerLists, "list", false)
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testSetTransportEnv(t, name) },
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/container/mounts", mountsType),
				Steps: []resource.TestStep{
					{
						Config: providerConfig + fmt.Sprintf(testAccContainerLists, "name", true),
						Check: resource.ComposeTestCheckFunc(
							resource.TestMatchResourceAttr(mountsType+".a", "id", reRouterOSId),
							resource.TestCheckResourceAttr(mountsType+".b", "list", "tf-acc"),
							resource.TestCheckResourceAttr(mountsType+".b", "mode", "rw,noexec"),
							resource.TestCheckResourceAttr(mountsType+".b", "disabled", "true"),
						),
					},
					{Config: providerConfig + list},
					{Config: providerConfig + list, ConfigPlanChecks: emptyPlan},
					{ResourceName: mountsType + ".a", ImportState: true, ImportStateVerify: true},
					{
						ResourceName: mountsType + ".a", ImportState: true, ImportStateId: "tf-acc",
						ExpectError: regexp.MustCompile("more than one resource found"),
					},
				},
			})
		})
	}
}

func testAccContainerRunPreCheck(t *testing.T) {
	t.Helper()
	testAccContainerPreCheck(t)
	if os.Getenv("ROS_CONTAINER_TESTS") != "1" {
		t.Skip("set ROS_CONTAINER_TESTS=1 on a disposable router with container device mode enabled, internet access and an ext4 disk in the slot tfacc; downloads a container image")
	}
}

// Needs the container package, the container device mode, and access to the registry through veth-tf-acc.
func TestAccContainerRun(t *testing.T) {
	testAccContainerRunPreCheck(t)
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			config := func(trigger, env string) string {
				tmpfs := map[string]string{"1": "/scratch:16M", "2": "/scratch:16777216:01777"}[trigger] // the short form gets another mode
				return providerConfig + fmt.Sprintf(testAccContainerLists, "list", false) + fmt.Sprintf(`
resource "routeros_interface_veth" "test" {
  name    = "veth-tf-acc"
  address = ["192.0.2.2/24"]
  gateway = "192.0.2.1"
}

resource "routeros_container" "test" {
  remote_image      = "library/alpine:3.22"
  interface         = routeros_interface_veth.test.name
  root_dir          = "tfacc/tf-acc-root"
  dns               = "192.0.2.1"
  cmd_args          = ["sh", "-c", "sleep 1000; echo 'two words'"]
  mountlists        = [routeros_container_mounts.a.list]
  envlists          = [routeros_container_envs.a.name]
  %s
  hosts             = { db = "192.0.2.9" }
  tmpfs             = [%q]
  memory_max        = "256M"
  shm_size          = "32M"
  restart_policy    = "on-failure"
  restart_max_count = 2
  restart_interval  = "1m"
  stop_time         = "5s"
  repull_triggers   = { run = %q }

  healthcheck_cmd      = "true"
  healthcheck_interval = "20s"
  healthcheck_retries  = 2

  depends_on = [routeros_container_mounts.b]
}
`, env, tmpfs, trigger)
			}
			const env, envWo = `env = { B = "x=y", C = "two words" }`, "env_wo = \"B=tf-acc-secret,C=two words\"\n  env_wo_version = 1"
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testSetTransportEnv(t, name) },
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
				CheckDestroy:             testCheckResourceDestroy("/container", containerType),
				Steps: []resource.TestStep{
					{Config: config("1", env), Check: resource.TestCheckResourceAttr(containerType+".test", "running", "true")},
					{Config: config("1", env), ConfigPlanChecks: emptyPlan},
					{Config: config("2", env), Check: resource.ComposeTestCheckFunc(
						resource.TestCheckResourceAttr(containerType+".test", "running", "true"),
						resource.TestCheckResourceAttr(containerType+".test", "repull_triggers.run", "2"),
						resource.TestCheckResourceAttrSet(containerType+".test", "image_id"),
					)},
					{Config: config("2", env), ConfigPlanChecks: emptyPlan},
					{Config: config("2", envWo), Check: resource.TestCheckNoResourceAttr(containerType+".test", "env.B")},
					{Config: config("2", envWo), ConfigPlanChecks: emptyPlan},
				},
			})
		})
	}
}

// The names of the image and the paths are not the ones that RouterOS reports.
const testAccContainerStates = `
resource "routeros_interface_veth" "test" {
  name    = "veth-tf-acc"
  address = ["192.0.2.2/24"]
  gateway = "192.0.2.1"
}

resource "routeros_container_config" "test" {
  tmpdir    = "tfacc/tf-acc-tmp"
  layer_dir = "tfacc/tf-acc-layers/"
}

resource "routeros_container_mounts" "test" {
  list = "tf-acc"
  src  = "tfacc/tf-acc-mount"
  dst  = "mnt/a"
}

resource "routeros_container" "test" {
  remote_image = %q
  interface    = routeros_interface_veth.test.name
  root_dir     = "tfacc/tf-acc-root"
  layer_dir    = "tfacc/tf-acc-own-layers"
  dns          = "192.0.2.1"
  cmd          = "sleep 1000"
  stop_time    = "5s"
  mountlists   = [routeros_container_mounts.test.list]
  %s

  depends_on = [routeros_container_config.test]
}
`

func TestAccContainerStates(t *testing.T) {
	testAccContainerRunPreCheck(t)
	const short, hub, full = "library/alpine:3.22", "docker.io/library/alpine:3.22", "registry-1.docker.io/library/alpine:3.22"
	const failing = "healthcheck_cmd = \"false\"\n  healthcheck_interval = \"5s\"\n  healthcheck_retries = 2"
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			step := func(image, more string, running bool, action plancheck.ResourceActionType) resource.TestStep {
				return resource.TestStep{
					Config:           providerConfig + fmt.Sprintf(testAccContainerStates, image, more),
					Check:            resource.TestCheckResourceAttr(containerType+".test", "running", fmt.Sprint(running)),
					ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(containerType+".test", action)}},
				}
			}
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testSetTransportEnv(t, name) },
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/container", containerType),
				Steps: []resource.TestStep{
					step(short, "", true, plancheck.ResourceActionCreate),
					step(hub, "", true, plancheck.ResourceActionNoop),
					step(full, "", true, plancheck.ResourceActionNoop),
					step(short, "running = false", false, plancheck.ResourceActionUpdate),
					step(short, "", true, plancheck.ResourceActionUpdate),
					step(short, failing, true, plancheck.ResourceActionUpdate),
					{
						PreConfig: func() { time.Sleep(20 * time.Second) }, // the health check has failed for good by now
						Config:    providerConfig + fmt.Sprintf(testAccContainerStates, short, failing), ConfigPlanChecks: emptyPlan,
						Check: testAccContainerIsUnhealthy,
					},
					step(short, failing+"\n  running = false", false, plancheck.ResourceActionUpdate),
					step(short, failing, true, plancheck.ResourceActionUpdate),
					step("library/alpine:3.21", "", true, plancheck.ResourceActionReplace),
				},
			})
		})
	}
}

// testAccContainerIsUnhealthy makes sure that the test really had an unhealthy container.
func testAccContainerIsUnhealthy(s *terraform.State) error {
	client, err := testAccActionClient()
	if err != nil {
		return err
	}
	rows, err := ReadItems(&ItemId{Id, s.RootModule().Resources[containerType+".test"].Primary.ID}, "/container", client)
	if err != nil {
		return err
	}
	if len(*rows) != 1 || (*rows)[0]["unhealthy"] != "true" {
		return fmt.Errorf("the container is not unhealthy: %v", *rows)
	}
	return nil
}

// v2.24.0 plans a change of these objects again and again. With the new code the plan is empty.
func TestAccUpgradeContainerNames(t *testing.T) {
	testAccContainerRunPreCheck(t)
	released := map[string]resource.ExternalProvider{"routeros": {Source: "TohaUA/routeros", VersionConstraint: releasedVersion}}
	config := providerConfig + fmt.Sprintf(testAccContainerStates, "library/alpine:3.22", "running = false")
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "tohaua")
			resource.Test(t, resource.TestCase{
				PreCheck: func() { testSetTransportEnv(t, name) },
				Steps: []resource.TestStep{
					{ExternalProviders: released, Config: config, ExpectNonEmptyPlan: true},
					{
						// RouterOS reports the image after the download. From then on v2.24.0 has the full name in the state.
						PreConfig:         func() { testAccWaitForImage(t) },
						ExternalProviders: released, RefreshState: true, ExpectNonEmptyPlan: true,
						Check: resource.TestCheckResourceAttr(containerType+".test", "remote_image", "registry-1.docker.io/library/alpine:3.22"),
					},
					{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories, Config: config, ConfigPlanChecks: emptyPlan},
				},
			})
		})
	}
}

func testAccWaitForImage(t *testing.T) {
	t.Helper()
	// The provider of this process is not configured yet: v2.24.0 runs in its own.
	host := reHost.FindStringSubmatch(os.Getenv("ROS_HOSTURL"))[1]
	client, err := newApiClient(context.Background(), host+":8728", os.Getenv("ROS_USERNAME"), os.Getenv("ROS_PASSWORD"), false)
	if err != nil {
		t.Fatal(err)
	}
	for range 60 {
		rows, err := ReadItems(nil, "/container", client)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range *rows {
			if row["interface"] == "veth-tf-acc" && row["tag"] != "" && containerState(row) == "stopped" {
				return
			}
		}
		time.Sleep(2 * time.Second)
	}
	t.Fatal("the image was not downloaded")
}
