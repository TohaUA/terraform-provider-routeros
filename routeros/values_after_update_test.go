package routeros

import (
	"context"
	"maps"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

// These attributes are unknown in the plan of an update, so Terraform takes any value for them. The router reports other values
// after each update here. The state has to have them at once, and all the other attributes as the next read has them.
func TestValuesAfterAnUpdate(t *testing.T) {
	text := cty.StringVal
	ethernet := func(more unsetConfig) unsetConfig {
		config := unsetConfig{"factory_name": text("ether1"), "name": text("ether1"), "disabled": cty.False, "loop_protect": text("off")}
		maps.Copy(config, more)
		return config
	}
	for name, tc := range map[string]struct {
		typeName      string
		before, after unsetConfig
		command       string // the values change with it
		row, reported MikrotikItem
		want          map[string]cty.Value
	}{
		"container, other setting": {
			typeName: containerType, command: "set",
			before:   containerConfig(unsetConfig{"hostname": text("one")}),
			after:    containerConfig(unsetConfig{"hostname": text("two")}),
			row:      MikrotikItem{"status": "old", "restart-count": "1", "healthcheck-status": "old", "memory-current": "1"},
			reported: MikrotikItem{"status": "new", "restart-count": "2", "healthcheck-status": "new", "memory-current": "2"},
			want: map[string]cty.Value{"status": text("new"), "restart_count": cty.NumberIntVal(2), "healthcheck_status": text("new"),
				"memory_current": text("2")},
		},
		"container, new download": {
			typeName: containerType, command: "repull",
			before:   containerConfig(unsetConfig{"repull_triggers": stringMap(map[string]string{"a": "1"})}),
			after:    containerConfig(unsetConfig{"repull_triggers": stringMap(map[string]string{"a": "2"})}),
			row:      MikrotikItem{"arch": "old", "check-update-result": "update-available", "image-id": "old", "os": "old", "status": "old", "restart-count": "1"},
			reported: MikrotikItem{"arch": "new", "check-update-result": "up-to-date", "image-id": "new", "os": "new", "status": "new", "restart-count": "2"},
			want: map[string]cty.Value{"arch": text("new"), "check_update_result": text("up-to-date"), "image_id": text("new"), "os": text("new"),
				"status": text("new"), "restart_count": cty.NumberIntVal(2)},
		},
		"ethernet, loop protect": {
			typeName: "routeros_interface_ethernet", command: "set",
			before: ethernet(nil), after: ethernet(unsetConfig{"loop_protect": text("on")}),
			row: MikrotikItem{"loop-protect-status": "off"}, reported: MikrotikItem{"loop-protect-status": "on"},
			want: map[string]cty.Value{"loop_protect_status": text("on")},
		},
		"ethernet, disabled": {
			typeName: "routeros_interface_ethernet", command: "set",
			before: ethernet(nil), after: ethernet(unsetConfig{"disabled": cty.True}),
			row: MikrotikItem{"running": "true"}, reported: MikrotikItem{"running": "false"},
			want: map[string]cty.Value{"running": cty.False},
		},
	} {
		t.Run(name, func(t *testing.T) {
			forEachUnsetTransport(t, tc.typeName, func(t *testing.T, core *unsetCore) {
				if tc.typeName == containerType {
					var commands []string
					containerRow(core, &commands)
				} else { // an interface is always there
					core.router.rows["*1"] = MikrotikItem{".id": "*1", "default-name": "ether1"}
				}
				core.apply(tc.before)
				core.router.hand(tc.row)
				core.read()

				basic, reads := core.router.hook, -1
				core.router.hook = func(command string, args map[string]string) (string, bool) {
					row := core.router.rows["*1"]
					if command == tc.command {
						maps.Copy(row, tc.reported)
						if command == "repull" {
							setContainerState(row, "downloading/extracting")
							reads = 0
							return "", true
						}
					}
					if command == "print" && reads >= 0 {
						if reads++; reads == 2 {
							setContainerState(row, "stopped")
						}
					}
					if basic == nil {
						return "", false
					}
					return basic(command, args)
				}
				planned, private := core.plan(tc.after)
				core.wantValuesOfTheRouter(tc.want, planned, private, tc.after)
			})
		})
	}
}

// list and name of a mount are one value. If the configuration gets one of them from a new object, the other one is unknown.
func TestContainerMountsValuesAfterAnUpdate(t *testing.T) {
	for _, names := range [][2]string{{"name", "list"}, {"list", "name"}} {
		configured, other := names[0], names[1]
		t.Run(other, func(t *testing.T) {
			forEachUnsetTransport(t, mountsType, func(t *testing.T, core *unsetCore) {
				config := func(value cty.Value) unsetConfig {
					return unsetConfig{configured: value, "src": cty.StringVal("/a"), "dst": cty.StringVal("/a")}
				}
				core.apply(config(cty.StringVal("one")))
				planned, private := core.plan(config(cty.UnknownVal(cty.String)))
				values := planned.AsValueMap()
				values[configured] = cty.StringVal("two")
				core.wantValuesOfTheRouter(map[string]cty.Value{other: cty.StringVal("two")}, cty.ObjectVal(values), private, config(cty.StringVal("two")))
			})
		})
	}
}

// wantValuesOfTheRouter applies the plan of an update. The attributes in want are unknown in it.
func (c *unsetCore) wantValuesOfTheRouter(want map[string]cty.Value, planned cty.Value, private []byte, config unsetConfig) {
	c.t.Helper()
	for name := range want {
		if planned.GetAttr(name).IsKnown() {
			c.t.Errorf("planned %s = %#v, want unknown", name, planned.GetAttr(name))
		}
	}
	resp, err := c.server.ApplyResourceChange(context.Background(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName: c.typeName, PriorState: c.pack(c.state), PlannedState: c.pack(planned), PlannedPrivate: private, Config: c.pack(c.object(config)),
	})
	if err == nil {
		err = unsetErrors(resp.Diagnostics)
	}
	if err != nil {
		c.t.Fatalf("apply: %v", err)
	}
	c.state, c.private = c.unpack(resp.NewState), resp.Private
	after := c.state.AsValueMap()
	for name, value := range want {
		if !after[name].RawEquals(value) {
			c.t.Errorf("%s = %#v after the update, want %#v", name, after[name], value)
		}
	}
	c.read()
	for name, value := range c.state.AsValueMap() {
		if !after[name].RawEquals(value) {
			c.t.Errorf("%s = %#v after the update, but the next read has %#v", name, after[name], value)
		}
	}
}

// The router takes these values from the composition. The import reads every attribute again.
func TestAppValuesAfterAChangeOfTheYAML(t *testing.T) {
	testAppTransports(t, func(t *testing.T, r *testAppRouter) {
		for _, path := range []string{"/app", "/app/add", "/app/set", "/app/*A"} {
			basic := r.handlers[path]
			r.handle(path, func(args map[string]string) fakeReply {
				reply := basic(args)
				if definition, err := decodeAppYAML(args["yaml"]); err == nil && definition["descr"] != nil {
					app, value := r.app("*A"), definition["descr"].(string)
					r.mu.Lock()
					defer r.mu.Unlock()
					for _, name := range []string{"category", "default-network", "description", "project-page"} {
						app[name] = name + " " + value
					}
				}
				return reply
			})
		}
		step := func(value string) resource.TestStep {
			return resource.TestStep{
				Config: r.config(`yaml = "name: tf-test\ndescr: ` + value + `\nservices: {web: {image: alpine}}"` + "\ndisabled = false"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("routeros_app.test", "category", "category "+value),
					resource.TestCheckResourceAttr("routeros_app.test", "default_network", "default-network "+value),
					resource.TestCheckResourceAttr("routeros_app.test", "description", "description "+value),
					resource.TestCheckResourceAttr("routeros_app.test", "project_page", "project-page "+value),
				),
			}
		}
		update := step("two")
		for _, name := range []string{"category", "default_network", "description", "project_page"} {
			update.ConfigPlanChecks.PreApply = append(update.ConfigPlanChecks.PreApply, plancheck.ExpectUnknownValue("routeros_app.test", tfjsonpath.New(name)))
		}
		testAppSteps(t, step("one"), update,
			resource.TestStep{ResourceName: "routeros_app.test", ImportState: true, ImportStateId: "tf-test", ImportStateVerify: true},
		)
	})
}
