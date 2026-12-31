package routeros

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	tfstate "github.com/hashicorp/terraform-plugin-testing/terraform"
)

// testAppRouter is a fake router with one catalog App and one App from an App store.
type testAppRouter struct {
	*fakeRouter
	url   string
	stuck string // an enabled App stays in this status
	polls int    // reads until an enabled App runs, or a cleanup ends
	early bool   // an App was removed during its cleanup
	// Where a cleanup stays: "ignored" changes nothing, "cleanup" never ends.
	cleanup string
}

func newTestAppRouter(t *testing.T, transport string) *testAppRouter {
	t.Helper()
	testClearProviderEnv(t)
	previous := appPollInterval
	appPollInterval = 20 * time.Millisecond
	t.Cleanup(func() { appPollInterval = previous })

	r := &testAppRouter{fakeRouter: newFakeRouter(t), polls: 3}
	r.apps = []MikrotikItem{
		{".id": "*1", "name": "pihole", "custom": "false", "from-app-store": "false", "disabled": "true", "running": "false", "status": "", "yaml": "name: pihole\nservices: {web: {image: pihole}}", "network": "internal", "use-https": "true"},
		{".id": "*2", "name": "store-app", "custom": "true", "from-app-store": "true", "disabled": "true", "running": "false", "status": "", "yaml": "name: store-app\nservices: {web: {image: store}}", "network": "lan", "use-https": "true"},
	}
	set := func(id string, args map[string]string) fakeReply {
		app := r.app(id)
		if app == nil {
			return fakeReply{trap: "no such item"}
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		changed, running := false, app["running"] == "true"
		if app["status"] == "stopping" {
			return fakeReply{trap: "failure: the App is stopping"}
		}
		for name, value := range args {
			switch name {
			case ".id":
			case "disabled":
				app["disabled"] = BoolFromMikrotikJSONStr(value)
				app["running"], app["status"] = "false", ""
				if app["disabled"] == "false" {
					go r.start(app)
				}
			case "name", "cleanup-on-destroy", "check-certificate":
				return fakeReply{trap: "unknown parameter " + name}
			case "firewall-redirects":
				return fakeReply{trap: "input does not match any value of proto"}
			case "yaml":
				changed = changed || app["yaml"] != "" && app["yaml"] != value
				app["yaml"] = value
				if definition, err := decodeAppYAML(value); err == nil {
					app["name"] = definition["name"].(string)
				}
			default:
				app[name] = value
			}
		}
		if changed { // measured on 7.25.3 and 7.26rc4, also with disabled=no in the same command
			go r.stop(app, r.reads, running)
		}
		return fakeReply{rows: []MikrotikItem{maps.Clone(app)}}
	}
	add := func(args map[string]string) fakeReply {
		value, err := decodeAppYAML(args["yaml"])
		if err != nil {
			return fakeReply{trap: "bad yaml"}
		}
		r.mu.Lock()
		r.apps = append(r.apps, MikrotikItem{".id": "*A", "name": value["name"].(string), "custom": "true", "from-app-store": "false"})
		r.mu.Unlock()
		return set("*A", args)
	}
	r.handle("/app", add) // REST: PUT
	r.handle("/app/add", func(args map[string]string) fakeReply {
		if reply := add(args); reply.trap != "" {
			return reply
		}
		return fakeReply{rows: []MikrotikItem{{"ret": "*A"}}}
	})
	r.handle("/app/set", func(args map[string]string) fakeReply {
		reply := set(args[".id"], args)
		reply.rows = nil
		return reply
	})
	r.handle("/app/remove", func(args map[string]string) fakeReply { return r.remove(args[".id"]) })
	for _, id := range []string{"*1", "*2", "*A"} {
		r.handle("/app/"+id, func(args map[string]string) fakeReply { // REST: PATCH and DELETE
			if len(args) == 0 {
				return r.remove(id)
			}
			return set(id, args)
		})
	}
	r.handle("/app/cleanup", func(args map[string]string) fakeReply {
		app := r.app(args["numbers"])
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.cleanup == "ignored" {
			return fakeReply{}
		}
		app["cleaning"] = "yes"
		if app["running"] == "true" {
			app["running"], app["status"] = "false", "stopping"
		} else {
			app["disabled"], app["status"], app["container-command-lines"] = "true", "cleanup", "web:none:docker.io/test/web:app-1.2,db:none:app-db:1"
		}
		go r.finishCleanup(app, r.reads)
		return fakeReply{}
	})
	r.url = r.hostURL(t, transport)
	return r
}

func (r *testAppRouter) app(id string) MikrotikItem {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, app := range r.apps {
		if app[".id"] == id {
			return app
		}
	}
	return nil
}

func (r *testAppRouter) remove(id string) fakeReply {
	r.mu.Lock()
	defer r.mu.Unlock()
	if id != "*A" {
		return fakeReply{trap: "cannot remove built-in app"}
	}
	for _, app := range r.apps {
		if app[".id"] == id {
			r.early = r.early || app["cleaning"] == "yes"
			app["disabled"] = "true" // ends start
		}
	}
	r.apps = slices.DeleteFunc(r.apps, func(app MikrotikItem) bool { return app[".id"] == id })
	return fakeReply{}
}

// finishCleanup does what 7.25.3 and 7.26rc4 do: a running App stops first, and the sizes keep their last value.
func (r *testAppRouter) finishCleanup(app MikrotikItem, first int) {
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		r.mu.Lock()
		if app["status"] == "stopping" && r.reads >= first+r.polls {
			app["disabled"], app["status"], app["container-command-lines"] = "true", "cleanup", "web:none:docker.io/test/web:app-1.2,db:none:app-db:1"
		}
		done := app["status"] == "cleanup" && r.reads >= first+2*r.polls && r.cleanup != "cleanup"
		if done {
			app["status"] = ""
			delete(app, "cleaning")
		}
		r.mu.Unlock()
		if done {
			return
		}
	}
}

// start brings an App up while Terraform reads it.
func (r *testAppRouter) start(app MikrotikItem) {
	r.mu.Lock()
	first := r.reads
	r.mu.Unlock()
	for {
		r.mu.Lock()
		enabled := app["disabled"] == "false"
		switch {
		case !enabled:
		case r.stuck != "":
			app["status"] = r.stuck
		case r.reads < first+r.polls:
			app["status"] = "downloading/extracting"
		default:
			app["status"], app["running"], app["app-size"], app["data-size"] = "", "true", "8297575", "4096"
			app["container-command-lines"] = "web:app-" + app["name"] + "-web:docker.io/test/web:app-1.2,db:app-" + app["name"] + "-db:app-db:1"
		}
		ready := app["running"] == "true"
		r.mu.Unlock()
		if !enabled || ready || r.stuck != "" {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

// stop disables an App after a change of its composition. A running one is stopping for some reads before.
func (r *testAppRouter) stop(app MikrotikItem, first int, running bool) {
	for {
		r.mu.Lock()
		done := !running || r.reads > first+r.polls
		switch {
		case done:
			app["disabled"], app["running"], app["status"] = "true", "false", ""
		case r.reads > first:
			app["running"], app["status"] = "false", "stopping"
		}
		r.mu.Unlock()
		if done {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

// commandsOf returns the names of the /app commands, the same for both transports.
func (r *testAppRouter) commandsOf() []string {
	var names []string
	for _, command := range r.sent() {
		name := strings.TrimPrefix(command.path, "/app/")
		switch {
		case command.path == "/app":
			name = "add"
		case strings.HasPrefix(name, "*") && len(command.args) == 0:
			name = "remove"
		case strings.HasPrefix(name, "*"):
			name = "set"
		}
		names = append(names, name)
	}
	return names
}

func (r *testAppRouter) config(body string) string {
	return fmt.Sprintf(`
provider "routeros" {
  hosturl  = %q
  username = "admin"
  password = "secret"
}

resource "routeros_app" "test" {
%s
}
`, r.url, body)
}

func testAppSteps(t *testing.T, steps ...resource.TestStep) {
	t.Helper()
	sdkProvider := NewProvider()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: map[string]func() (tfprotov6.ProviderServer, error){
			"routeros": func() (tfprotov6.ProviderServer, error) { return NewMuxServer(context.Background(), sdkProvider) },
		},
		Steps: steps,
	})
}

func testAppTransports(t *testing.T, test func(t *testing.T, r *testAppRouter)) {
	t.Helper()
	// Without this check resource.UnitTest would download Terraform.
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("needs the terraform binary")
	}
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) { test(t, newTestAppRouter(t, transport)) })
	}
}

func wantAppCommands(t *testing.T, r *testAppRouter, want ...string) {
	t.Helper()
	if got := r.commandsOf(); !slices.Equal(got, want) {
		t.Errorf("commands = %v, want %v", got, want)
	}
}

const testAppCustom = `yaml = "name: tf-test\nservices: {web: {image: alpine}}"` + "\n"

func TestAppCustomRunsAndCleansUp(t *testing.T) {
	testAppTransports(t, func(t *testing.T, r *testAppRouter) {
		testAppSteps(t,
			resource.TestStep{
				Config: r.config(testAppCustom + "disabled = false\nwait_for_running = true"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("routeros_app.test", "running", "true"),
					resource.TestCheckResourceAttr("routeros_app.test", "status", ""),
					resource.TestCheckResourceAttr("routeros_app.test", "name", "tf-test"),
					resource.TestCheckNoResourceAttr("routeros_app.test", "cleanup_on_destroy"),
				),
			},
			// Only the provider uses the switch, so it does not touch the running App.
			resource.TestStep{Config: r.config(testAppCustom + "disabled = false\ncleanup_on_destroy = false")},
			resource.TestStep{Config: r.config(testAppCustom + "disabled = false\ncleanup_on_destroy = true\ntimeouts {\n delete = \"5s\"\n}")},
		)
		wantAppCommands(t, r, "add", "cleanup", "remove")
		if r.early {
			t.Error("the App was removed before its cleanup ended")
		}
	})
}

func TestAppCustomKeepsDataByDefault(t *testing.T) {
	testAppTransports(t, func(t *testing.T, r *testAppRouter) {
		testAppSteps(t, resource.TestStep{Config: r.config(testAppCustom)})
		wantAppCommands(t, r, "add", "remove")
	})
}

func TestAppFailedCleanupKeepsTheApp(t *testing.T) {
	testAppTransports(t, func(t *testing.T, r *testAppRouter) {
		works := r.handlers["/app/cleanup"]
		config := r.config(testAppCustom + "cleanup_on_destroy = true")
		testAppSteps(t,
			resource.TestStep{Config: config},
			resource.TestStep{
				PreConfig:   func() { r.handle("/app/cleanup", func(map[string]string) fakeReply { return fakeReply{trap: "busy"} }) },
				Config:      config,
				Destroy:     true,
				ExpectError: regexp.MustCompile(`/app/cleanup failed`),
			},
			resource.TestStep{PreConfig: func() {
				wantAppCommands(t, r, "add", "cleanup")
				r.handle("/app/cleanup", works)
			}, Config: config},
		)
	})
}

func TestAppReportsStatus(t *testing.T) {
	const status = "waiting for router ip to be configured"
	testAppTransports(t, func(t *testing.T, r *testAppRouter) {
		r.stuck = status
		testAppSteps(t,
			resource.TestStep{
				Config:      r.config(testAppCustom + "disabled = false\nwait_for_running = true\ntimeouts {\n create = \"1s\"\n}"),
				ExpectError: regexp.MustCompile(strings.ReplaceAll(status, " ", `\s+`)),
			},
			resource.TestStep{Config: r.config(testAppCustom)},
			resource.TestStep{
				Config:      r.config(testAppCustom + "disabled = false\nwait_for_running = true\ntimeouts {\n update = \"1s\"\n}"),
				ExpectError: regexp.MustCompile(strings.ReplaceAll(status, " ", `\s+`)),
			},
		)
	})
}

func TestAppAdoptsCatalogEntry(t *testing.T) {
	for name, id := range map[string]string{"pihole": "*1", "store-app": "*2"} {
		t.Run(name, func(t *testing.T) {
			testAppTransports(t, func(t *testing.T, r *testAppRouter) {
				base := fmt.Sprintf("name = %q\n", name)
				var ignored []string
				if name == "store-app" {
					ignored = []string{"adopted"} // the next plan sets it, see TestAppImportedStoreApp
				}
				testAppSteps(t,
					resource.TestStep{
						Config: r.config(base + "disabled = false"),
						Check: resource.ComposeTestCheckFunc(
							resource.TestCheckResourceAttr("routeros_app.test", "id", id),
							resource.TestCheckResourceAttr("routeros_app.test", "running", "true"),
						),
					},
					resource.TestStep{Config: r.config(base + "disabled = false\nuse_https = false")},
					resource.TestStep{ResourceName: "routeros_app.test", ImportState: true, ImportStateId: name, ImportStateVerify: true, ImportStateVerifyIgnore: ignored},
				)
				wantAppCommands(t, r, "set", "set")
				for _, command := range r.sent() {
					if _, ok := command.args["yaml"]; ok {
						t.Error("the YAML of a catalog App was written")
					}
				}
				if app := r.app(id); app == nil || app["running"] != "true" {
					t.Errorf("App after destroy = %v, want it untouched", app)
				}
			})
		})
	}
}

func TestAppCatalogCleanupKeepsTheEntry(t *testing.T) {
	testAppTransports(t, func(t *testing.T, r *testAppRouter) {
		testAppSteps(t, resource.TestStep{Config: r.config("name = \"pihole\"\ndisabled = false\ncleanup_on_destroy = true")})
		wantAppCommands(t, r, "set", "cleanup")
		if r.app("*1") == nil {
			t.Error("the catalog entry is gone")
		}
	})
}

// A tainted resource would be destroyed before the next attempt, with the data that the App had before the adoption.
func TestAppFailedAdoptionCleansNothing(t *testing.T) {
	testAppTransports(t, func(t *testing.T, r *testAppRouter) {
		r.stuck = "wait for reverse proxy"
		config := "name = \"pihole\"\ndisabled = false\ncleanup_on_destroy = true\n"
		testAppSteps(t,
			resource.TestStep{
				Config:      r.config(config + "timeouts {\n create = \"1s\"\n}"),
				ExpectError: regexp.MustCompile(`wait\s+for\s+reverse\s+proxy`),
			},
			resource.TestStep{PreConfig: func() { r.stuck = "" }, Config: r.config(config), Check: func(*tfstate.State) error {
				if got := r.commandsOf(); !slices.Equal(got, []string{"set", "set"}) {
					return fmt.Errorf("commands = %v", got)
				}
				return nil
			}},
		)
	})
}

// The catalog belongs to the router, so another App can get the ID.
func TestAppCatalogEntryIsFoundByName(t *testing.T) {
	testAppTransports(t, func(t *testing.T, r *testAppRouter) {
		config := r.config(`name = "pihole"`)
		testAppSteps(t,
			resource.TestStep{Config: config},
			resource.TestStep{
				PreConfig: func() {
					r.mu.Lock()
					defer r.mu.Unlock()
					r.apps[0][".id"], r.apps[1][".id"] = "*2", "*1"
				},
				Config: config,
				Check:  resource.TestCheckResourceAttr("routeros_app.test", "id", "*2"),
			},
		)
	})
}

func TestAppSourceErrors(t *testing.T) {
	testAppTransports(t, func(t *testing.T, r *testAppRouter) {
		refused := func(body, want string) resource.TestStep {
			return resource.TestStep{Config: r.config(body), ExpectError: regexp.MustCompile(want)}
		}
		replaced := func(body string) resource.TestStep {
			return resource.TestStep{Config: r.config(body), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction("routeros_app.test", plancheck.ResourceActionReplace),
			}}}
		}
		testAppSteps(t,
			refused("", "one of `name,yaml` must be specified"),
			refused(testAppCustom+`name = "pihole"`, "only one of `name,yaml`"),
			refused(`name = "missing"`, `Found 0 Apps`),
			resource.TestStep{Config: r.config(testAppCustom)},
			refused(`name = "tf-test"`, `is a custom App`),
			replaced(`name = "pihole"`),
			refused(`yaml = "name: pihole\nservices: {web: {image: pihole}}"`, `is a catalog App`),
			replaced(`name = "store-app"`),
			replaced(testAppCustom),
		)
		wantAppCommands(t, r, "add", "remove", "set", "set", "add", "remove")
	})
}

func TestAppRefusesToAdoptCustomApp(t *testing.T) {
	testAppTransports(t, func(t *testing.T, r *testAppRouter) {
		r.apps = append(r.apps, MikrotikItem{".id": "*A", "name": "by-hand", "custom": "true"})
		testAppSteps(t, resource.TestStep{Config: r.config(`name = "by-hand"`), ExpectError: regexp.MustCompile(`is a custom App`)})
		wantAppCommands(t, r)
	})
}

func TestAppCustomWaitsByDefault(t *testing.T) {
	testAppTransports(t, func(t *testing.T, r *testAppRouter) {
		short := "disabled = false\ntimeouts {\n update = \"1s\"\n}\n"
		testAppSteps(t,
			resource.TestStep{
				Config: r.config(testAppCustom + short),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("routeros_app.test", "running", "true"),
					resource.TestCheckNoResourceAttr("routeros_app.test", "wait_for_running"),
				),
			},
			resource.TestStep{
				PreConfig: func() {
					r.mu.Lock()
					defer r.mu.Unlock()
					r.stuck = "waiting for router ip to be configured"
				},
				Config:      r.config(testAppCustom + short + `network = "lan"`),
				ExpectError: regexp.MustCompile("waiting for router ip to be configured"),
			},
		)
	})
}

func TestAppCustomCanSkipTheWait(t *testing.T) {
	testAppTransports(t, func(t *testing.T, r *testAppRouter) {
		r.stuck = "waiting for router ip to be configured"
		short := "disabled = false\nwait_for_running = false\ntimeouts {\n create = \"2s\"\n update = \"2s\"\n}\n"
		testAppSteps(t,
			resource.TestStep{Config: r.config(testAppCustom + short)},
			resource.TestStep{Config: r.config(testAppCustom + short + `network = "lan"`)},
		)
		wantAppCommands(t, r, "add", "set", "remove")
	})
}

func TestAppDisabledNeverWaits(t *testing.T) {
	testAppTransports(t, func(t *testing.T, r *testAppRouter) {
		short := "wait_for_running = true\ntimeouts {\n create = \"2s\"\n update = \"2s\"\n}\n"
		testAppSteps(t,
			resource.TestStep{Config: r.config(testAppCustom + short)},
			resource.TestStep{Config: r.config(testAppCustom + short + `network = "lan"`)},
		)
		wantAppCommands(t, r, "add", "set", "remove")
	})
}

func TestAppCatalogCanSkipTheWait(t *testing.T) {
	testAppTransports(t, func(t *testing.T, r *testAppRouter) {
		r.stuck = "wait for reverse proxy"
		testAppSteps(t, resource.TestStep{Config: r.config("name = \"pihole\"\ndisabled = false\nwait_for_running = false\ntimeouts {\n create = \"2s\"\n}")})
		wantAppCommands(t, r, "set")
	})
}

// The App runs and collects data after the timeout, and the next apply replaces the tainted resource.
func TestAppFailedCreateDoesNotTurnOnCleanup(t *testing.T) {
	testAppTransports(t, func(t *testing.T, r *testAppRouter) {
		r.stuck = "downloading/extracting"
		body := testAppCustom + "disabled = false\nwait_for_running = true\ncleanup_on_destroy = true\n"
		testAppSteps(t,
			resource.TestStep{Config: r.config(body + "timeouts {\n create = \"1s\"\n}"), ExpectError: regexp.MustCompile("did not reach")},
			resource.TestStep{
				PreConfig: func() {
					app := r.app("*A")
					r.mu.Lock()
					defer r.mu.Unlock()
					r.stuck = ""
					app["running"], app["status"], app["data-size"] = "true", "", "1.0MiB"
				},
				Config: r.config(body),
				Check:  resource.TestCheckResourceAttr("routeros_app.test", "cleanup_on_destroy", "true"),
			},
		)
		wantAppCommands(t, r, "add", "remove", "add", "cleanup", "remove")
	})
}

func TestAppFailedUpdateDoesNotTurnOnCleanup(t *testing.T) {
	for _, again := range []bool{false, true} {
		t.Run(fmt.Sprintf("applied again %t", again), func(t *testing.T) {
			testAppTransports(t, func(t *testing.T, r *testAppRouter) {
				r.stuck = "downloading/extracting"
				config := r.config(testAppCustom + "disabled = false\nwait_for_running = true\ncleanup_on_destroy = true\ntimeouts {\n update = \"1s\"\n}")
				steps := []resource.TestStep{
					{Config: r.config(testAppCustom)},
					{Config: config, ExpectError: regexp.MustCompile("did not reach")},
				}
				want := []string{"add", "set", "remove"}
				if again {
					steps = append(steps, resource.TestStep{Config: config, Check: resource.TestCheckResourceAttr("routeros_app.test", "cleanup_on_destroy", "true")})
					want = []string{"add", "set", "cleanup", "remove"}
				}
				testAppSteps(t, steps...)
				wantAppCommands(t, r, want...)
			})
		})
	}
}

// The flags of a disabled App do not change during its cleanup.
func TestAppCleanupOfDisabledAppEndsBeforeRemove(t *testing.T) {
	testAppTransports(t, func(t *testing.T, r *testAppRouter) {
		testAppSteps(t, resource.TestStep{Config: r.config(testAppCustom + "cleanup_on_destroy = true")})
		wantAppCommands(t, r, "add", "cleanup", "remove")
		if r.early {
			t.Error("the App was removed before its cleanup ended")
		}
	})
}

// The router can ignore a cleanup or never end it. The entry stays then, as nothing else leads to the data.
func TestAppUnfinishedCleanupKeepsTheApp(t *testing.T) {
	for _, state := range []string{"ignored", "cleanup"} {
		t.Run(state, func(t *testing.T) {
			testAppTransports(t, func(t *testing.T, r *testAppRouter) {
				running := testAppCustom + "disabled = false\nwait_for_running = true\ncleanup_on_destroy = true\ntimeouts {\n delete = \"2s\"\n}"
				// A disabled App has the flags of a cleaned one, but it still has its containers.
				disabled := r.config(strings.Replace(running, "disabled = false", "disabled = true", 1))
				testAppSteps(t,
					resource.TestStep{Config: r.config(running)},
					resource.TestStep{Config: disabled},
					resource.TestStep{
						PreConfig: func() { r.set(state) },
						Config:    disabled, Destroy: true, ExpectError: regexp.MustCompile(`did not\s+finish\s+/app/cleanup`),
					},
					resource.TestStep{
						PreConfig: func() { wantAppCommands(t, r, "add", "set", "cleanup"); r.set("") },
						Config:    disabled,
					},
				)
				wantAppCommands(t, r, "add", "set", "cleanup", "cleanup", "remove")
				if r.early {
					t.Error("the App was removed before its cleanup ended")
				}
			})
		})
	}
}

func (r *testAppRouter) set(cleanup string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cleanup = cleanup
}

func TestAppDuplicateNameIsRefused(t *testing.T) {
	testAppTransports(t, func(t *testing.T, r *testAppRouter) {
		config := r.config("name = \"store-app\"\ncleanup_on_destroy = true")
		rename := func(name string) func() {
			return func() {
				r.mu.Lock()
				defer r.mu.Unlock()
				r.apps[0]["name"] = name
			}
		}
		testAppSteps(t,
			resource.TestStep{Config: config},
			resource.TestStep{PreConfig: rename("store-app"), Config: config, Destroy: true, ExpectError: regexp.MustCompile(`found 2 Apps`)},
			resource.TestStep{PreConfig: rename("pihole"), Config: config},
		)
		wantAppCommands(t, r, "set", "cleanup")
	})
}

// The refresh before the destroy must not take over the name of the other App.
func TestAppReusedIDIsNotRemoved(t *testing.T) {
	testAppTransports(t, func(t *testing.T, r *testAppRouter) {
		config := r.config(testAppCustom + "cleanup_on_destroy = true")
		var original MikrotikItem
		testAppSteps(t,
			resource.TestStep{Config: config},
			resource.TestStep{
				PreConfig: func() {
					app := r.app("*A")
					r.mu.Lock()
					defer r.mu.Unlock()
					original = maps.Clone(app)
					app["name"], app["yaml"] = "other", "name: other\nservices: {db: {image: postgres}}"
				},
				Config: config, Destroy: true, ExpectError: regexp.MustCompile(`now belongs to the App "other"`),
			},
			resource.TestStep{
				PreConfig: func() {
					wantAppCommands(t, r, "add")
					app := r.app("*A")
					r.mu.Lock()
					defer r.mu.Unlock()
					maps.Copy(app, original)
				},
				Config: config,
			},
		)
		wantAppCommands(t, r, "add", "cleanup", "remove")
	})
}

func TestAppCustomRename(t *testing.T) {
	testAppTransports(t, func(t *testing.T, r *testAppRouter) {
		testAppSteps(t,
			resource.TestStep{Config: r.config(testAppCustom)},
			resource.TestStep{
				Config: r.config(strings.Replace(testAppCustom, "tf-test", "tf-renamed", 1)),
				Check:  resource.TestCheckResourceAttr("routeros_app.test", "name", "tf-renamed"),
			},
		)
		wantAppCommands(t, r, "add", "set", "remove")
	})
}

func TestAppRunsAfterAChangeOfTheYAML(t *testing.T) {
	for _, wait := range []bool{true, false} {
		t.Run(fmt.Sprintf("wait=%t", wait), func(t *testing.T) {
			testAppTransports(t, func(t *testing.T, r *testAppRouter) {
				config := testAppCustom + fmt.Sprintf("wait_for_running = %t\ntimeouts {\n create = \"5s\"\n update = \"5s\"\n}\n", wait)
				other := strings.Replace(config, "alpine", "busybox", 1)
				testAppSteps(t,
					resource.TestStep{Config: r.config(config + "disabled = false")},
					resource.TestStep{
						Config: r.config(other + "disabled = false"),
						Check:  resource.TestCheckResourceAttr("routeros_app.test", "disabled", "false"),
					},
					resource.TestStep{Config: r.config(config + "disabled = true")},
					resource.TestStep{
						Config: r.config(other + "disabled = true"),
						Check:  resource.TestCheckResourceAttr("routeros_app.test", "disabled", "true"),
					},
				)
				wantAppCommands(t, r, "add", "set", "set", "set", "set", "remove")
			})
		})
	}
}

func TestAppSendsOnlyWhatIsConfigured(t *testing.T) {
	for _, base := range []string{"name = \"pihole\"\n", testAppCustom} {
		testAppTransports(t, func(t *testing.T, r *testAppRouter) {
			report := func() {
				r.mu.Lock()
				defer r.mu.Unlock()
				for _, app := range r.apps {
					app["firewall-redirects"], app["required-mounts"], app["network"] = "8080:80:tcp:web", "/data", "internal"
				}
			}
			report()
			steps := []resource.TestStep{{Config: r.config(base)}}
			for _, name := range []string{"network_outgoing_access", "auto_update", "use_https"} {
				for _, value := range []string{"true", "false"} {
					steps = append(steps, resource.TestStep{PreConfig: report, Config: r.config(base + name + " = " + value)})
				}
			}
			testAppSteps(t, steps...)
			for _, command := range r.sent() {
				for _, name := range []string{"firewall-redirects", "required-mounts", "network"} {
					if value, ok := command.args[name]; ok {
						t.Errorf("sent %s=%s, which only the router has set", name, value)
					}
				}
			}
		})
	}
}

func TestAppAdoptionDoesNotStopAnApp(t *testing.T) {
	testAppTransports(t, func(t *testing.T, r *testAppRouter) {
		r.apps[0]["disabled"], r.apps[0]["running"] = "false", "true"
		testAppSteps(t,
			resource.TestStep{Config: r.config(`name = "pihole"`), ExpectError: regexp.MustCompile(`is enabled`)},
			resource.TestStep{PreConfig: func() { wantAppCommands(t, r) }, Config: r.config("name = \"pihole\"\ndisabled = true")},
		)
		wantAppCommands(t, r, "set")
	})
}

// Before adoption existed, yaml could manage an imported App from an App store.
func TestAppImportedStoreApp(t *testing.T) {
	const definition = `name: old-store\nservices: {web: {image: store}}`
	for body, want := range map[string][]string{
		`yaml = "` + definition + `"`: {"remove"},
		`name = "old-store"`:          nil,
	} {
		t.Run(body[:4], func(t *testing.T) {
			testAppTransports(t, func(t *testing.T, r *testAppRouter) {
				r.apps = append(r.apps, MikrotikItem{
					".id": "*A", "name": "old-store", "custom": "true", "from-app-store": "true", "disabled": "true", "running": "false",
					"yaml": strings.ReplaceAll(definition, `\n`, "\n"),
				})
				testAppSteps(t,
					resource.TestStep{Config: r.config(body), ResourceName: "routeros_app.test", ImportState: true, ImportStateId: "old-store", ImportStatePersist: true},
					resource.TestStep{Config: r.config(body)},
				)
				wantAppCommands(t, r, want...)
			})
		})
	}
}

// flakyAppClient fails the first requests.
type flakyAppClient struct {
	appTestClient
	failures int
}

func (c *flakyAppClient) SendRequest(method crudMethod, url *URL, body MikrotikItem, out interface{}) error {
	if c.failures > 0 {
		c.failures--
		return errors.New("connection reset")
	}
	return c.appTestClient.SendRequest(method, url, body, out)
}

func TestAppWaitRetriesOnlyReadErrors(t *testing.T) {
	previous := appPollInterval
	appPollInterval = time.Millisecond
	t.Cleanup(func() { appPollInterval = previous })

	for name, custom := range map[string]string{"read errors": "false", "conflict": "true"} {
		t.Run(name, func(t *testing.T) {
			d := resourceDataWithRawConfig(ResourceApp(), "*1", map[string]cty.Value{"name": cty.StringVal("pihole")})
			c := &flakyAppClient{failures: 3, appTestClient: appTestClient{row: MikrotikItem{".id": "*1", "name": "pihole", "custom": custom}}}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, err := waitForApp(ctx, d, c, "answer", func(MikrotikItem) bool { return true })
			var conflict appConflict
			if errors.As(err, &conflict) != (name == "conflict") || (name == "read errors" && err != nil) {
				t.Errorf("error = %v", err)
			}
			if c.failures != 0 || ctx.Err() != nil {
				t.Errorf("%d read errors left, context: %v", c.failures, ctx.Err())
			}
		})
	}
}

// The state of a release without name, adopted, cleanup_on_destroy, wait_for_running and timeouts.
func TestAppUpgradePlansNothing(t *testing.T) {
	for _, store := range []bool{false, true} {
		forEachUnsetTransport(t, "routeros_app", func(t *testing.T, core *unsetCore) {
			core.upgradeState(map[string]any{
				"id": "*A", "yaml": appTestYAML, "disabled": false, "name": "tf-test", "custom": true, "from_app_store": store, "network": "lan", "status": "starting",
			})
			core.wantEmptyPlan(unsetConfig{"yaml": cty.StringVal(appTestYAML), "disabled": cty.False})
		})
	}
}
