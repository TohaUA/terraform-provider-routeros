package routeros

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func policyList(policies ...string) cty.Value {
	var values []cty.Value
	for _, policy := range policies {
		values = append(values, cty.StringVal(policy))
	}
	return cty.ListVal(values)
}

// RouterOS prints 1w for 7d, and the policies in its own order.
func TestSchedulerAcceptsTheFormOfRouterOS(t *testing.T) {
	forEachUnsetTransport(t, "routeros_system_scheduler", func(t *testing.T, core *unsetCore) {
		config := func(interval string, policies ...string) unsetConfig {
			return unsetConfig{"name": cty.StringVal("a"), "on_event": cty.StringVal("b"), "interval": cty.StringVal(interval), "policy": policyList(policies...)}
		}
		core.apply(config("7d", "read", "write", "ftp"))
		changeRows(core, MikrotikItem{"interval": "1w", "policy": "ftp,read,write"})
		core.read()
		core.wantNoChange(config("7d", "read", "write", "ftp"))
		core.wantNoChange(config("168h", "write", "read", "ftp", "read"))
		for _, changed := range []unsetConfig{
			config("8d", "read", "write", "ftp"), config("7d", "read", "write"), config("7d", "read", "write", "test"), config("7d", "read", "write", "ftp", "test"),
		} {
			if planned, _ := core.plan(changed); planned.RawEquals(core.state) {
				t.Errorf("no change for %v", changed)
			}
		}
		none := config("7d", "read")
		none["policy"] = cty.ListValEmpty(cty.String)
		core.plan(none) // does not crash
		core.apply(config("7d", "test", "read"))
		if policy := core.router.row()["policy"]; policy != "test,read" {
			t.Errorf("the router has the policies %s", policy)
		}

		for printed, same := range map[string][]string{
			"0s": {"0s", "0", "00:00:00"}, "1m30s": {"90", "90s", "00:01:30"}, "1d1h": {"25h", "1d 01:00:00", "1d01:00:00"},
		} {
			changeRows(core, MikrotikItem{"interval": printed})
			core.read()
			for _, interval := range same {
				core.wantNoChange(config(interval, "test", "read"))
			}
		}
	})
}

// RouterOS has the command run, and no start.
func TestScriptReportsAFailedLaunch(t *testing.T) {
	launch := func(core *unsetCore, trap string) *[]string {
		var runs []string
		core.router.hook = func(command string, args map[string]string) (string, bool) {
			if command != "run" {
				return "", false
			}
			runs = append(runs, args[".id"])
			return trap, true
		}
		return &runs
	}
	config := func(trigger, comment string) unsetConfig {
		return unsetConfig{"name": cty.StringVal("a"), "source": cty.StringVal(":log info a"), "launch_trigger": cty.StringVal(trigger), "comment": cty.StringVal(comment)}
	}
	forEachUnsetTransport(t, "routeros_system_script", func(t *testing.T, core *unsetCore) {
		runs := launch(core, "")
		core.apply(config("1", "a"))
		if !slices.Equal(*runs, []string{"*1"}) {
			t.Fatalf("the create ran %v", *runs)
		}
		core.wantNoChange(config("1", "a"))

		for _, tc := range []struct{ name, trigger, comment, kept string }{
			{"new trigger", "2", "a", "1"}, {"same trigger", "1", "b", ""},
		} {
			launch(core, "stop")
			problems, err := core.tryApply(config(tc.trigger, tc.comment))
			if err == nil || !strings.Contains(err.Error(), "stop") {
				t.Errorf("%s: the update gives %v, %v", tc.name, problems, err)
			}
			if got := core.state.GetAttr("launch_trigger"); asText(got) != tc.kept || core.state.GetAttr("comment").AsString() != tc.comment {
				t.Errorf("%s: the state has the trigger %#v and the comment %#v", tc.name, got, core.state.GetAttr("comment"))
			}
			core.read()
			runs = launch(core, "")
			core.apply(config(tc.trigger, tc.comment))
			if len(*runs) != 1 {
				t.Errorf("%s: the next apply ran the script %d times", tc.name, len(*runs))
			}
			core.wantNoChange(config(tc.trigger, tc.comment))
			if _, err := core.tryApply(config("1", tc.comment)); err != nil {
				t.Fatal(err)
			}
		}

		// Nothing tells whether the script is still running or has cut the connection, so it does not start again.
		launch(core, connectionLost)
		if _, err := core.tryApply(config("3", "b")); err != nil {
			t.Errorf("a lost connection gives the error %v", err)
		}
		core.wantNoChange(config("3", "b"))
	})
	forEachUnsetTransport(t, "routeros_system_script", func(t *testing.T, core *unsetCore) {
		launch(core, "stop")
		if _, err := core.tryApply(config("1", "a")); err == nil || !strings.Contains(err.Error(), "stop") {
			t.Errorf("the create gives %v", err)
		}
		if core.state.IsNull() || core.state.GetAttr("id").AsString() != "*1" {
			t.Errorf("the state after the failed create is %#v", core.state)
		}
	})
}

func asText(value cty.Value) string {
	if value.IsNull() {
		return ""
	}
	return value.AsString()
}

func TestWPA3GDNeedsRouterOS726(t *testing.T) {
	forEachUnsetTransport(t, "routeros_wifi_security", func(t *testing.T, core *unsetCore) {
		config := func(types ...cty.Value) unsetConfig {
			return unsetConfig{"name": cty.StringVal("a"), "authentication_types": cty.SetVal(types)}
		}
		both := config(cty.StringVal("wpa3-psk"), cty.StringVal("wpa3-psk-gd"))
		core.apply(both)
		core.wantNoChange(both)
		if got := core.router.row()["authentication-types"]; got != "wpa3-psk,wpa3-psk-gd" {
			t.Errorf("the router got %s", got)
		}

		core.server.provider.SetMeta(oldRouter{core.server.provider.Meta().(Client)})
		for _, tc := range []struct {
			config  unsetConfig
			refused bool
		}{
			{both, true}, {config(cty.StringVal("wpa3-psk")), false}, {config(cty.UnknownVal(cty.String)), false},
			{unsetConfig{"name": cty.StringVal("a"), "authentication_types": cty.UnknownVal(cty.Set(cty.String))}, false}, {unsetConfig{"name": cty.StringVal("a")}, false},
		} {
			resp, err := core.server.PlanResourceChange(context.Background(), core.planRequest(tc.config))
			if err != nil {
				t.Fatal(err)
			}
			if err := unsetErrors(resp.Diagnostics); (err != nil) != tc.refused || err != nil && !strings.Contains(err.Error(), "wpa3-psk-gd requires RouterOS 7.26") {
				t.Errorf("RouterOS 7.25.3: the plan of %v gives %v", tc.config, err)
			}
		}
	})
}

const launchedScript = `
resource "routeros_system_script" "launched" {
  name           = "tf-acc-launched"
  source         = %q
  launch_trigger = %q
}
`

func TestAccSystemScript_launch(t *testing.T) {
	config := func(source, trigger string) string {
		return providerConfig + fmt.Sprintf(launchedScript, source, trigger)
	}
	count := func(want string) resource.TestCheckFunc {
		return testRow("/system/script", "name=tf-acc-launched", func(row MikrotikItem) error {
			if row["run-count"] != want {
				return fmt.Errorf("the script ran %s times, want %s", row["run-count"], want)
			}
			return nil
		})
	}
	testAccResetCase(t, func(string) []resource.TestStep {
		return []resource.TestStep{
			{Config: config(":log info a", "1"), Check: count("1")},
			{Config: config(":log info a", "2"), Check: count("2")},
			{Config: config(":error \"tf-acc-stop\"", "3"), ExpectError: regexp.MustCompile("tf-acc-stop")},
			{Config: config(":log info a", "3"), Check: count("4")}, // it tries again
			{Config: config(":log info a", "3"), PlanOnly: true},
		}
	}, testCheckResourceDestroy("/system/script", "routeros_system_script"))
}

func TestAccSystemScheduler_formOfRouterOS(t *testing.T) {
	config := func(interval, policies string) string {
		return providerConfig + fmt.Sprintf(`
resource "routeros_system_scheduler" "form" {
  name     = "tf-acc-form"
  on_event = "a"
  interval = %q
  policy   = [%s]
}
`, interval, policies)
	}
	testAccResetCase(t, func(string) []resource.TestStep {
		var steps []resource.TestStep
		for _, tc := range [][2]string{{"7d", `"read", "write", "ftp"`}, {"1d 01:00:00", `"write", "test", "read"`}, {"0", `"test", "read"`}} {
			steps = append(steps, resource.TestStep{Config: config(tc[0], tc[1])}, resource.TestStep{RefreshState: true}, resource.TestStep{Config: config(tc[0], tc[1]), PlanOnly: true})
		}
		return append(steps, resource.TestStep{ResourceName: "routeros_system_scheduler.form", ImportState: true, ImportStateId: "name=tf-acc-form",
			ImportStateVerify: true, ImportStateVerifyIgnore: []string{"interval", "policy", "next_run"}})
	}, testCheckResourceDestroy("/system/scheduler", "routeros_system_scheduler"))
}

func TestAccRouterOS726WPA3GD(t *testing.T) {
	testAccRequire726(t)
	config := func(types string) string {
		return providerConfig + fmt.Sprintf(`
resource "routeros_wifi_security" "gd" {
  name                 = "tf-acc-gd"
  authentication_types = [%s]
}
resource "routeros_wifi_configuration" "gd" {
  name     = "tf-acc-gd"
  security = { authentication_types = "wpa3-psk,wpa3-psk-gd" }
}
`, types)
	}
	testAccResetCase(t, func(string) []resource.TestStep {
		return []resource.TestStep{
			{Config: config(`"wpa3-psk"`)},
			{Config: config(`"wpa3-psk-gd", "wpa3-psk"`), Check: resource.TestCheckTypeSetElemAttr("routeros_wifi_security.gd", "authentication_types.*", "wpa3-psk-gd")},
			{Config: config(`"wpa3-psk-gd", "wpa3-psk"`), PlanOnly: true},
			{ResourceName: "routeros_wifi_security.gd", ImportState: true, ImportStateId: "name=tf-acc-gd", ImportStateVerify: true},
		}
	}, testCheckResourceDestroy("/interface/wifi/security", "routeros_wifi_security"))
}

func TestAccWPA3GDOn725(t *testing.T) {
	if !strings.HasPrefix(os.Getenv("ROS_VERSION"), "7.25") {
		t.Skip("needs a RouterOS 7.25 router")
	}
	testAccResetCase(t, func(string) []resource.TestStep {
		return []resource.TestStep{{
			Config: providerConfig + `
resource "routeros_wifi_security" "gd" {
  name                 = "tf-acc-gd"
  authentication_types = ["wpa3-psk-gd"]
}
`, PlanOnly: true, ExpectError: regexp.MustCompile(`wpa3-psk-gd\s+requires\s+RouterOS\s+7\.26`)}}
	}, nil)
}
