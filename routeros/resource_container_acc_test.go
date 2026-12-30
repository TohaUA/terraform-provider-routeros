package routeros

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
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

// Needs the container package, the container device mode, and access to the registry through veth-tf-acc.
func TestAccContainerRun(t *testing.T) {
	testAccContainerPreCheck(t)
	if os.Getenv("ROS_CONTAINER_TESTS") != "1" {
		t.Skip("set ROS_CONTAINER_TESTS=1 on a disposable router with container device mode enabled and internet access; downloads a container image")
	}
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			config := func(trigger, env string) string {
				return providerConfig + fmt.Sprintf(testAccContainerLists, "list", false) + fmt.Sprintf(`
resource "routeros_interface_veth" "test" {
  name    = "veth-tf-acc"
  address = ["192.0.2.2/24"]
  gateway = "192.0.2.1"
}

resource "routeros_container" "test" {
  remote_image      = "library/alpine:3.22"
  interface         = routeros_interface_veth.test.name
  root_dir          = "tf-acc-root"
  dns               = "192.0.2.1"
  cmd_args          = ["sh", "-c", "sleep 1000; echo 'two words'"]
  mountlists        = [routeros_container_mounts.a.list]
  envlists          = [routeros_container_envs.a.name]
  %s
  hosts             = { db = "192.0.2.9" }
  tmpfs             = ["16M@/scratch"]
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
`, env, trigger)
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
