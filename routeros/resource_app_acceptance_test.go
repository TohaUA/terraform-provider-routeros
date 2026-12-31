package routeros

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestAccApp7251(t *testing.T) {
	testAccPreCheck(t)
	if os.Getenv("ROS_APP_TESTS") != "1" {
		t.Skip("set ROS_APP_TESTS=1 on a disposable router with container package and container device mode enabled")
	}
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			config := func(description string, privileged bool) string {
				return providerConfig + fmt.Sprintf(`
resource "routeros_app_settings" "test" {
  auto_update = false
  show_in_webfig = false
  lan_bridge = "bridge"
}

resource "routeros_app" "test" {
  network = "lan"
  use_https = false
  yaml = <<-YAML
name: tf-acc-app7251
descr: %s
services:
  web:
    image: docker.io/library/alpine:3.22
    privileged: %t
    environment:
      ROUTER: "[networkRouterIP]"
      TOKEN: acceptance-secret
YAML
}
data "routeros_apps" "test" {
  filter = { name = routeros_app.test.name }
}
`, description, privileged)
			}
			resource.Test(t, resource.TestCase{
				PreCheck: func() { testSetTransportEnv(t, transport) }, ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy: testCheckResourceDestroy("/app", "routeros_app"),
				Steps: []resource.TestStep{
					{Config: config("created", true), Check: resource.ComposeTestCheckFunc(
						resource.TestCheckResourceAttr("routeros_app.test", "name", "tf-acc-app7251"),
						resource.TestCheckResourceAttr("routeros_app.test", "disabled", "true"),
						resource.TestCheckResourceAttr("routeros_app.test", "custom", "true"),
						resource.TestCheckResourceAttr("data.routeros_apps.test", "data.#", "1"),
					)},
					{Config: config("updated", false), Check: resource.TestCheckResourceAttr("routeros_app.test", "description", "updated")},
					{Config: config("updated", false), PlanOnly: true, ExpectNonEmptyPlan: false},
					{ResourceName: "routeros_app.test", ImportState: true, ImportStateVerify: true},
					{ResourceName: "routeros_app_settings.test", ImportState: true, ImportStateVerify: true},
				},
			})
		})
	}
}

func TestAccApp7251Deployment(t *testing.T) {
	testAccPreCheck(t)
	if os.Getenv("ROS_APP_RUN_TESTS") != "1" {
		t.Skip("set ROS_APP_RUN_TESTS=1 with container mode and App storage configured; downloads a container image")
	}
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			config := func(disabled bool, description string) string {
				return providerConfig + fmt.Sprintf(`
resource "routeros_app_settings" "test" {
  router_ip = "192.0.2.1"
}
resource "routeros_app" "test" {
  network = "internal"
  disabled = %t
  use_https = false
  wait_for_running = true
  cleanup_on_destroy = true
  yaml = <<-YAML
name: tf-acc-app-running7251
descr: %s
services:
  worker:
    image: docker.io/library/alpine:3.22
    privileged: true
    command: ["/bin/sh", "-c", "echo test > /data/file; while true; do sleep 60; done"]
    environment:
      ROUTER: "[networkRouterIP]"
    volumes:
      - data:/data
YAML
}
`, disabled, description)
			}
			base := func(disabled bool) string { return config(disabled, "created") }
			// Logs how the state changes from just before an update, to see how long the old one stays.
			stopWatch := func() {}
			watch := func() {
				client := testAccProvider.Meta().(Client)
				stop, stopped, start := make(chan struct{}), make(chan struct{}), time.Now()
				stopWatch = sync.OnceFunc(func() { close(stop); <-stopped })
				t.Cleanup(stopWatch)
				go func() {
					defer close(stopped)
					last := ""
					for {
						state := "no answer"
						if rows, err := ReadItems(&ItemId{Name, "tf-acc-app-running7251"}, "/app", client); err == nil && len(*rows) == 1 {
							row := (*rows)[0]
							state = fmt.Sprintf("running=%q status=%q disabled=%q app-size=%q data-size=%q", row["running"], row["status"], row["disabled"], row["app-size"], row["data-size"])
						}
						if state != last {
							t.Logf("%s after %s: %s", transport, time.Since(start).Round(time.Millisecond), state)
							last = state
						}
						select {
						case <-stop:
							return
						case <-time.After(100 * time.Millisecond):
						}
					}
				}()
			}
			waitRunning := func(_ *terraform.State) error {
				deadline := time.Now().Add(5 * time.Minute)
				for time.Now().Before(deadline) {
					rows, err := ReadItems(&ItemId{Name, "tf-acc-app-running7251"}, "/app", testAccProvider.Meta().(Client))
					if err != nil {
						return err
					}
					if len(*rows) == 1 && (*rows)[0]["running"] == "true" {
						return nil
					}
					time.Sleep(2 * time.Second)
				}
				return fmt.Errorf("App did not reach running state within five minutes")
			}
			// dataFiles counts the files of the App on the disk. The list can be some seconds late.
			dataFiles := func(want int) resource.TestCheckFunc {
				return func(*terraform.State) error {
					found := -1
					for range 15 {
						rows, err := ReadItems(nil, "/file", testAccProvider.Meta().(Client))
						if err != nil {
							return err
						}
						found = 0
						for _, row := range *rows {
							if strings.HasSuffix(row["name"], "/tf-acc-app-running7251/data/file") {
								found++
							}
						}
						if found == want {
							return nil
						}
						time.Sleep(time.Second)
					}
					return fmt.Errorf("the App has %d data files, not %d", found, want)
				}
			}
			action := func(name string) string {
				return fmt.Sprintf(`
resource "routeros_app_%s" "%s" {
  numbers = routeros_app.test.id
}
`, name, name)
			}
			resource.Test(t, resource.TestCase{
				PreCheck: func() { testSetTransportEnv(t, transport) }, ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy: resource.ComposeTestCheckFunc(testCheckResourceDestroy("/app", "routeros_app"), dataFiles(0)),
				Steps: []resource.TestStep{
					{Config: base(false), Check: resource.ComposeTestCheckFunc(
						resource.TestCheckResourceAttr("routeros_app.test", "running", "true"),
						resource.TestCheckResourceAttr("routeros_app.test", "status", ""),
					)},
					{PreConfig: watch, Config: config(false, "updated"), Check: resource.ComposeTestCheckFunc(
						resource.TestCheckResourceAttr("routeros_app.test", "running", "true"),
						func(*terraform.State) error {
							time.Sleep(10 * time.Second)
							stopWatch()
							return nil
						},
						waitRunning,
					)},
					{Config: base(false) + action("restart"), Check: waitRunning},
					{Config: base(false) + action("restart") + action("update"), Check: waitRunning},
					{Config: base(true)},
					{Config: base(true) + action("cleanup")},
					// The destroy cleans up an App that runs and has data.
					{Config: base(false), Check: resource.ComposeTestCheckFunc(waitRunning, dataFiles(1))},
				},
			})
		})
	}
}

// The App stays disabled, so nothing is downloaded.
func TestAccAppCatalog(t *testing.T) {
	testAccPreCheck(t)
	if os.Getenv("ROS_APP_TESTS") != "1" {
		t.Skip("set ROS_APP_TESTS=1 on a disposable router with container package and container device mode enabled")
	}
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			config := func(name string, value bool) string {
				return providerConfig + fmt.Sprintf(`
data "routeros_apps" "catalog" {
  filter = { custom = "false" }
}
resource "routeros_app" "test" {
  name = nonsensitive(data.routeros_apps.catalog.data[0].name)
  %s = %t
}
`, name, value)
			}
			var name string
			resource.Test(t, resource.TestCase{
				PreCheck: func() { testSetTransportEnv(t, transport) }, ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy: func(*terraform.State) error {
					rows, err := ReadItems(&ItemId{Name, name}, "/app", testAccProvider.Meta().(Client))
					if err != nil {
						return err
					}
					if len(*rows) != 1 {
						return fmt.Errorf("found %d catalog Apps %q after the destroy, want 1", len(*rows), name)
					}
					return nil
				},
				Steps: []resource.TestStep{
					{Config: config("network_outgoing_access", false), Check: resource.ComposeTestCheckFunc(
						resource.TestCheckResourceAttr("routeros_app.test", "custom", "false"),
						resource.TestCheckResourceAttr("routeros_app.test", "disabled", "true"),
						resource.TestCheckResourceAttrWith("routeros_app.test", "name", func(value string) error {
							name = value
							return nil
						}),
					)},
					{Config: config("network_outgoing_access", true), Check: resource.TestCheckResourceAttr("routeros_app.test", "network_outgoing_access", "true")},
					{Config: config("auto_update", true), Check: resource.TestCheckResourceAttr("routeros_app.test", "auto_update", "true")},
					{Config: config("auto_update", false), Check: resource.TestCheckResourceAttr("routeros_app.test", "auto_update", "false")},
					{Config: config("use_https", true), Check: resource.TestCheckResourceAttr("routeros_app.test", "use_https", "true")},
					{Config: config("use_https", false), Check: resource.TestCheckResourceAttr("routeros_app.test", "use_https", "false")},
					{ResourceName: "routeros_app.test", ImportState: true, ImportStateVerify: true},
				},
			})
		})
	}
}
