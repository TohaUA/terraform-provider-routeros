package routeros

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

func textSet(values ...string) cty.Value {
	var elements []cty.Value
	for _, value := range values {
		elements = append(elements, cty.StringVal(value))
	}
	if len(elements) == 0 {
		return cty.SetValEmpty(cty.String)
	}
	return cty.SetVal(elements)
}

func textList(values ...string) cty.Value {
	return cty.ListVal(textSet(values...).AsValueSlice())
}

// upgradeState gives the core a state that a former provider version has saved.
func (c *unsetCore) upgradeState(state map[string]any) {
	c.t.Helper()
	raw, err := json.Marshal(state)
	if err != nil {
		c.t.Fatal(err)
	}
	resp, err := c.server.UpgradeResourceState(context.Background(), &tfprotov6.UpgradeResourceStateRequest{
		TypeName: c.typeName, RawState: &tfprotov6.RawState{JSON: raw},
	})
	if err == nil {
		err = unsetErrors(resp.Diagnostics)
	}
	if err != nil {
		c.t.Fatalf("upgrade: %v", err)
	}
	c.state, c.private = c.unpack(resp.UpgradedState), nil
}

func (c *unsetCore) wantEmptyPlan(config unsetConfig) {
	c.t.Helper()
	if planned, _ := c.plan(config); !planned.RawEquals(c.state) {
		for name, value := range planned.AsValueMap() {
			if !value.RawEquals(c.state.GetAttr(name)) {
				c.t.Errorf("the plan changes %s: %#v -> %#v", name, c.state.GetAttr(name), value)
			}
		}
	}
}

func (c *unsetCore) mustDestroy() {
	c.t.Helper()
	null := c.pack(cty.NullVal(c.block))
	resp, err := c.server.ApplyResourceChange(context.Background(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName: c.typeName, PriorState: c.pack(c.state), PlannedState: null, Config: null,
	})
	if err == nil {
		err = unsetErrors(resp.Diagnostics)
	}
	if err != nil {
		c.t.Fatalf("destroy: %v", err)
	}
}

func (c *unsetCore) wantText(name, want string) {
	c.t.Helper()
	value := c.state.GetAttr(name)
	if value.IsNull() || value.AsString() != want {
		c.t.Errorf("%s = %#v, want %q", name, value, want)
	}
}

const mountsType, containerType = "routeros_container_mounts", "routeros_container"

func TestContainerMountsShareList(t *testing.T) {
	forEachUnsetTransport(t, mountsType, func(t *testing.T, first *unsetCore) {
		second := *first
		config := func(dst string) unsetConfig {
			return unsetConfig{"list": cty.StringVal("app"), "src": cty.StringVal("disk1" + dst), "dst": cty.StringVal(dst),
				"mode": cty.StringVal("ro,noexec"), "disabled": cty.False}
		}
		first.apply(config("/a"))
		second.apply(config("/b"))
		if _, sent := first.router.rows["*1"]["name"]; sent {
			t.Error("RouterOS 7.25 has no name in this menu, but it was sent")
		}
		first.wantNoChange(config("/a"))
		second.wantNoChange(config("/b"))
		first.wantText("id", "*1")
		second.wantText("id", "*2")
		second.wantText("name", "app")
		second.wantText("mode", "ro,noexec")

		second.mustDestroy()
		if len(first.router.rows) != 1 || first.router.rows["*1"]["dst"] != "/a" {
			t.Errorf("the wrong mount was removed: %v", first.router.rows)
		}
	})
}

func legacyMountState() map[string]any {
	return map[string]any{"___id___": 2, "___path___": "/container/mounts", "id": "caddy", "name": "caddy", "src": "disk1/caddy", "dst": "/etc/caddy"}
}

func TestContainerMountsFormerState(t *testing.T) {
	config := unsetConfig{"name": cty.StringVal("caddy"), "src": cty.StringVal("disk1/caddy"), "dst": cty.StringVal("/etc/caddy")}
	own := MikrotikItem{".id": "*A", "list": "caddy", "src": "disk1/caddy", "dst": "/etc/caddy", "mode": "rw", "disabled": "false"}
	other := MikrotikItem{".id": "*B", "list": "caddy", "src": "disk1/data", "dst": "/data", "mode": "rw", "disabled": "false"}

	forEachUnsetTransport(t, mountsType, func(t *testing.T, core *unsetCore) {
		start := func(rows ...MikrotikItem) {
			core.router.rows = map[string]MikrotikItem{}
			for _, row := range rows {
				core.router.rows[row[".id"]] = maps.Clone(row)
			}
			core.upgradeState(legacyMountState())
		}

		start(own, other)
		core.wantEmptyPlan(config) // with -refresh=false
		core.wantNoChange(config)
		core.wantText("id", "*A")
		core.wantText("list", "caddy")

		// The new name of the attribute is not a change either.
		migrated := maps.Clone(config)
		delete(migrated, "name")
		migrated["list"] = cty.StringVal("caddy")
		core.wantNoChange(migrated)

		// The alias still renames, and the plan already has the new list for other resources.
		renamed := maps.Clone(config)
		renamed["name"] = cty.StringVal("web")
		if planned, _ := core.plan(renamed); planned.GetAttr("list").AsString() != "web" {
			t.Errorf("planned list = %#v", planned.GetAttr("list"))
		}
		core.apply(renamed)
		if core.router.rows["*A"]["list"] != "web" || core.router.rows["*B"]["list"] != "caddy" {
			t.Errorf("wrong rename: %v", core.router.rows)
		}
		core.wantText("id", "*A")
		core.wantNoChange(renamed)

		// Without a refresh before it.
		start(own, other)
		core.mustDestroy()
		if len(core.router.rows) != 1 || core.router.rows["*B"] == nil {
			t.Errorf("the wrong mount was removed: %v", core.router.rows)
		}

		// Another mount that somebody has added after the own one was gone.
		start(other)
		core.mustDestroy()
		if len(core.router.rows) != 1 {
			t.Error("a mount with another src and dst was removed")
		}
		core.read()
		if !core.state.IsNull() {
			t.Errorf("the state adopted another mount: %#v", core.state)
		}

		start(own)
		core.router.rows["*A"]["dst"] = "/moved" // drift
		core.read()
		core.wantText("id", "*A")
		core.wantText("dst", "/moved")

		start()
		core.read()
		if !core.state.IsNull() {
			t.Error("a mount that is gone is still in the state")
		}

		twin := maps.Clone(own)
		twin[".id"] = "*C"
		start(own, twin)
		resp, err := core.server.ReadResource(context.Background(), &tfprotov6.ReadResourceRequest{TypeName: mountsType, CurrentState: core.pack(core.state)})
		if err != nil || unsetErrors(resp.Diagnostics) == nil {
			t.Errorf("two equal mounts gave no error: %v", err)
		}
	})
}

// A former version has removed the mount from the state because it did not find its name on the router.
func TestContainerMountsRefuseSecond(t *testing.T) {
	forEachUnsetTransport(t, mountsType, func(t *testing.T, core *unsetCore) {
		core.router.rows["*A"] = MikrotikItem{".id": "*A", "list": "caddy", "src": "disk1/caddy", "dst": "/etc/caddy", "disabled": "false"}
		for _, name := range []string{"name", "list"} {
			config := unsetConfig{name: cty.StringVal("caddy"), "src": cty.StringVal("disk1/new"), "dst": cty.StringVal("/etc/caddy")}
			_, err := core.tryApply(config)
			if err == nil || !strings.Contains(err.Error(), `terraform import routeros_container_mounts.<name> "*A"`) {
				t.Errorf("%s: error = %v", name, err)
			}
			if len(core.router.rows) != 1 {
				t.Fatalf("%s: a second mount was created: %v", name, core.router.rows)
			}
			core.state = cty.NullVal(core.block)
		}
		core.apply(unsetConfig{"list": cty.StringVal("caddy"), "src": cty.StringVal("disk1/caddy"), "dst": cty.StringVal("/data")})
	})
}

func TestContainerMountsUnknownName(t *testing.T) {
	forEachUnsetTransport(t, mountsType, func(t *testing.T, core *unsetCore) {
		config := unsetConfig{"name": cty.UnknownVal(cty.String), "src": cty.StringVal("a"), "dst": cty.StringVal("/a")}
		planned, _ := core.plan(config)
		if planned.GetAttr("list").IsKnown() {
			t.Errorf("planned list = %#v, want unknown", planned.GetAttr("list"))
		}
		config["name"] = cty.StringVal("app")
		core.apply(config)
		core.wantText("list", "app")
	})
}

func TestContainerListImport(t *testing.T) {
	for _, typeName := range []string{mountsType, "routeros_container_envs"} {
		forEachUnsetTransport(t, typeName, func(t *testing.T, core *unsetCore) {
			core.router.rows["*7"] = MikrotikItem{".id": "*7", "list": "app", "dst": "/a", "key": "A", "disabled": "false"}
			for _, id := range []string{"app", "name=app", "list=app", "dst=/a", "*7"} {
				if typeName != mountsType && strings.HasPrefix(id, "dst") {
					id = "key=A"
				}
				resp, err := core.server.ImportResourceState(context.Background(), &tfprotov6.ImportResourceStateRequest{TypeName: typeName, ID: id})
				if err == nil {
					err = unsetErrors(resp.Diagnostics)
				}
				if err != nil {
					t.Errorf("import %s: %v", id, err)
					continue
				}
				core.state = core.unpack(resp.ImportedResources[0].State)
				core.wantText("id", "*7")
			}
		})
	}
}

// containerRow makes the router start and stop its container, and records the commands other than print.
func containerRow(core *unsetCore, commands *[]string) {
	router := core.router
	router.hook = func(command string, args map[string]string) (string, bool) {
		if command != "print" {
			*commands = append(*commands, command)
		}
		switch command {
		case "start", "stop":
			if _, ok := args["number"]; ok {
				return "unknown parameter number", true
			}
			setContainerState(router.rows[args[".id"]], map[string]string{"start": "running", "stop": "stopped"}[command])
			return "", true
		case "add":
			args["stopped"] = "true"
		}
		return "", false
	}
}

func setContainerState(row MikrotikItem, state string) {
	for _, flag := range []string{"running", "stopped", "downloading/extracting", "download/extract failed"} {
		delete(row, flag)
	}
	row[state] = "true"
}

func forEachContainer(t *testing.T, test func(t *testing.T, core *unsetCore, commands *[]string)) {
	forEachUnsetTransport(t, containerType, func(t *testing.T, core *unsetCore) {
		var commands []string
		containerRow(core, &commands)
		test(t, core, &commands)
	})
}

func containerConfig(more unsetConfig) unsetConfig {
	config := unsetConfig{"interface": cty.StringVal("veth1"), "remote_image": cty.StringVal("library/alpine:latest"),
		"running": cty.True, "stop_signal": cty.StringVal("15-SIGTERM")}
	maps.Copy(config, more)
	return config
}

func TestContainerFormerAttributes(t *testing.T) {
	forEachContainer(t, func(t *testing.T, core *unsetCore, _ *[]string) {
		former := containerConfig(unsetConfig{"mounts": textSet("a", "b"), "envlist": cty.StringVal("e"), "cmd": cty.StringVal("run it")})
		core.apply(former)
		row := core.router.row()
		if lists := strings.Split(row["mountlists"], ","); !slices.Contains(lists, "a") || len(lists) != 2 || row["envlists"] != "e" {
			t.Errorf("sent %v", row)
		}
		if _, sent := row["mounts"]; sent {
			t.Error("RouterOS 7.25 has no mounts property, but it was sent")
		}
		core.wantNoChange(former)

		current := containerConfig(unsetConfig{"mountlists": textSet("a", "b"), "envlists": textSet("e"), "cmd": cty.StringVal("run it")})
		core.wantNoChange(current)

		core.router.hand(MikrotikItem{"mountlists": "a"})
		core.apply(current)
		core.wantNoChange(current)

		// Removing the former attributes clears the router, as before.
		core.wantNoChange(former)
		core.apply(containerConfig(nil))
		if row := core.router.row(); row["mountlists"] != "" || row["envlists"] != "" || row["cmd"] != "" {
			t.Errorf("not cleared: %v", row)
		}
		core.wantNoChange(containerConfig(nil))
	})
}

// Without the attributes, the router keeps its lists. The former names stay empty, as a generated configuration must not
// have both.
func TestContainerListsStay(t *testing.T) {
	forEachContainer(t, func(t *testing.T, core *unsetCore, _ *[]string) {
		core.apply(containerConfig(unsetConfig{"mountlists": textSet("a"), "envlists": textSet("e")}))
		core.read()
		if former := core.state.GetAttr("envlist"); !former.IsNull() && former.AsString() != "" {
			t.Errorf("envlist = %#v", former)
		}
		core.wantNoChange(containerConfig(nil))
		if row := core.router.row(); row["mountlists"] != "a" || row["envlists"] != "e" {
			t.Errorf("row = %v", row)
		}
		core.apply(containerConfig(unsetConfig{"mountlists": textSet(), "envlists": textSet()}))
		if row := core.router.row(); row["mountlists"] != "" || row["envlists"] != "" {
			t.Errorf("not cleared: %v", row)
		}
	})
}

// An import only fills the new names. A configuration with the former ones must not restart the container for that.
func TestContainerFormerNamesAfterImport(t *testing.T) {
	forEachContainer(t, func(t *testing.T, core *unsetCore, commands *[]string) {
		core.apply(containerConfig(unsetConfig{"mountlists": textSet("a", "b"), "envlists": textSet("e")}))
		core.read()
		*commands = nil

		config := containerConfig(unsetConfig{"mounts": textSet("b", "a"), "envlist": cty.StringVal("e")})
		core.wantEmptyPlan(config)
		if len(*commands) != 0 {
			t.Errorf("commands %v", *commands)
		}

		config["comment"] = cty.StringVal("new")
		core.apply(config)
		if row := core.router.row(); row["mountlists"] != "a,b" || row["envlists"] != "e" || row["comment"] != "new" {
			t.Errorf("row after an unrelated update = %v", row)
		}
		core.wantNoChange(config)

		config["mounts"], config["envlist"] = textSet("a"), cty.StringVal("f")
		core.apply(config)
		if row := core.router.row(); row["mountlists"] != "a" || row["envlists"] != "f" {
			t.Errorf("row after a change = %v", row)
		}
		core.wantNoChange(config)
		core.router.hand(MikrotikItem{"envlists": "x"})
		core.apply(config)
		if row := core.router.row(); row["envlists"] != "f" {
			t.Errorf("row after a change on the router = %v", row)
		}
	})
}

// The router and the state keep the order of the text.
func TestContainerFormerEnvlistOrder(t *testing.T) {
	forEachContainer(t, func(t *testing.T, core *unsetCore, _ *[]string) {
		config := containerConfig(unsetConfig{"envlist": cty.StringVal("b,a")})
		core.apply(config)
		if got := core.router.row()["envlists"]; got != "b,a" {
			t.Errorf("envlists = %q", got)
		}
		core.wantNoChange(config)
		config["comment"] = cty.StringVal("new")
		core.apply(config)
		core.wantNoChange(config)
	})
}

func TestContainerFormerNamesIgnoreChanges(t *testing.T) {
	for name, imported := range map[string]bool{"created": false, "imported": true} {
		t.Run(name, func(t *testing.T) {
			forEachContainer(t, func(t *testing.T, core *unsetCore, _ *[]string) {
				config := containerConfig(unsetConfig{"mounts": textSet("a"), "envlist": cty.StringVal("e")})
				if imported {
					core.apply(containerConfig(unsetConfig{"mountlists": textSet("a"), "envlists": textSet("e")}))
				} else {
					core.apply(config)
				}
				core.ignoreChanges = []string{"mounts", "envlist"}
				core.router.hand(MikrotikItem{"mountlists": "z", "envlists": "y"})
				config["comment"] = cty.StringVal("new")
				core.apply(config)
				if row := core.router.row(); row["mountlists"] != "z" || row["envlists"] != "y" || row["comment"] != "new" {
					t.Errorf("row = %v", row)
				}
			})
		})
	}
}

// After the first update, the removal of the former names is a change again.
func TestContainerFormerNamesRemovedAfterImport(t *testing.T) {
	forEachContainer(t, func(t *testing.T, core *unsetCore, _ *[]string) {
		core.apply(containerConfig(unsetConfig{"mountlists": textSet("a", "b"), "envlists": textSet("e", "f")}))
		core.router.hand(MikrotikItem{"envlists": "e,f"})
		core.read()
		config := containerConfig(unsetConfig{"mounts": textSet("a", "b"), "envlist": cty.StringVal("f,e")})
		core.wantEmptyPlan(config)
		config["comment"] = cty.StringVal("new")
		core.apply(config)
		core.read()
		core.wantText("envlist", "e,f")
		core.wantNoChange(config)
		core.apply(containerConfig(unsetConfig{"comment": cty.StringVal("new")}))
		if row := core.router.row(); row["mountlists"] != "" || row["envlists"] != "" {
			t.Errorf("row after the removal = %v", row)
		}
	})
}

// An update that only removes the triggers sends nothing, but it is the first update after the import.
func TestContainerFormerNamesWithoutTriggers(t *testing.T) {
	forEachContainer(t, func(t *testing.T, core *unsetCore, _ *[]string) {
		triggers := stringMap(map[string]string{"date": "1"})
		core.apply(containerConfig(unsetConfig{"mountlists": textSet("a"), "envlists": textSet("e"), "repull_triggers": triggers}))
		core.apply(containerConfig(unsetConfig{"mounts": textSet("a"), "envlist": cty.StringVal("e")}))
		core.apply(containerConfig(nil))
		if row := core.router.row(); row["mountlists"] != "" || row["envlists"] != "" {
			t.Errorf("row after the removal = %v", row)
		}
	})
}

// SDKv2 leaves "" in the state when the configuration changes from the former name to the new one.
func TestContainerFormerNameThatWasEmptied(t *testing.T) {
	forEachContainer(t, func(t *testing.T, core *unsetCore, _ *[]string) {
		core.apply(containerConfig(unsetConfig{"envlists": textSet("e")}))
		state := core.state.AsValueMap()
		state["envlist"] = cty.StringVal("")
		core.state = cty.ObjectVal(state)
		core.apply(containerConfig(unsetConfig{"envlist": cty.StringVal("e"), "comment": cty.StringVal("new")}))
		core.apply(containerConfig(unsetConfig{"comment": cty.StringVal("new")}))
		if row := core.router.row(); row["envlists"] != "" {
			t.Errorf("row after the removal = %v", row)
		}
	})
}

// The same if only the reset of another argument makes the update.
func TestContainerFormerNamesWithReset(t *testing.T) {
	forEachContainer(t, func(t *testing.T, core *unsetCore, _ *[]string) {
		p := core.server.provider
		p.SetMeta(resetTestClient{Client: p.Meta().(Client), extra: &resetRemoved})
		core.apply(containerConfig(unsetConfig{"mountlists": textSet("a"), "envlists": textSet("e"), "restart_policy": cty.StringVal("always")}))
		core.apply(containerConfig(unsetConfig{"mounts": textSet("a"), "envlist": cty.StringVal("e")}))
		core.apply(containerConfig(nil))
		if row := core.router.row(); row["mountlists"] != "" || row["envlists"] != "" {
			t.Errorf("row after the removal = %v", row)
		}
	})
}

func TestContainerFormerState(t *testing.T) {
	forEachContainer(t, func(t *testing.T, core *unsetCore, _ *[]string) {
		// Somebody has set at the console what the former provider could not.
		core.router.rows["*1"] = MikrotikItem{".id": "*1", "interface": "veth1", "running": "true", "stop-signal": "15-SIGTERM",
			"envlists": "e", "cmd": "a b", "mountlists": "x", "env": "A=1", "memory-max": "64.0MiB", "restart-max-count": "",
			"restart-policy": "always", "healthcheck-interval": "30s", "privileged": "true", "hosts": "h=192.0.2.1", "labels": "a=b",
			"tmpfs": "/tmp:67108864:01777", "cpu-list": "0", "restart-count": "2", "image-id": "abc"}
		core.upgradeState(map[string]any{"id": "*1", "___id___": 1, "___path___": "/container", "interface": "veth1",
			"remote_image": "library/alpine:latest", "running": true, "stop_signal": "15-SIGTERM", "envlist": "e", "cmd": "a b"})
		config := containerConfig(unsetConfig{"envlist": cty.StringVal("e"), "cmd": cty.StringVal("a b")})
		core.wantEmptyPlan(config)
		core.wantNoChange(config)
		core.wantText("image_id", "abc")
		if env := core.state.GetAttr("env"); !env.IsNull() {
			t.Errorf("the state got the variables that somebody set on the router: %#v", env)
		}

		config["comment"] = cty.StringVal("new")
		core.apply(config)
		args, _ := core.router.lastSet(t)
		for _, name := range append([]string{"mountlists", "env", "hosts", "labels"}, containerAddedFields...) {
			if value, sent := args[SnakeToKebab(name)]; sent {
				t.Errorf("an unrelated update sent %s=%q", name, value)
			}
		}
	})
}

func TestContainerArgumentsAndPairs(t *testing.T) {
	forEachContainer(t, func(t *testing.T, core *unsetCore, _ *[]string) {
		config := containerConfig(unsetConfig{"cmd_args": textList("-c", "print('hello world')"), "entrypoint_args": textList("python"),
			"env": stringMap(map[string]string{"A": "1=2", "B": "x"}), "hosts": stringMap(map[string]string{"db": "192.0.2.1", "web": "192.0.2.2"}),
			"restart_max_count": cty.NumberIntVal(3), "restart_interval": cty.StringVal("60s"), "privileged": cty.False})
		core.apply(config)
		row := core.router.row()
		for name, want := range map[string]string{"cmd": "-c,print('hello world')", "entrypoint": "python", "env": "A=1=2,B=x",
			"hosts": "db=192.0.2.1,web=192.0.2.2", "restart-max-count": "3", "privileged": "false"} {
			if row[name] != want {
				t.Errorf("%s = %q, want %q", name, row[name], want)
			}
		}
		core.router.hand(MikrotikItem{"restart-interval": "1m"})
		core.wantNoChange(config)

		config["hosts"] = stringMap(map[string]string{"db": "192.0.2.1"})
		core.apply(config)
		if got := core.router.row()["hosts"]; got != "db=192.0.2.1" {
			t.Errorf("hosts = %q after the removal of web", got)
		}
		config["env"] = stringMap(map[string]string{"A": "1=2"})
		core.apply(config)
		if got := core.router.row()["env"]; got != "A=1=2" {
			t.Errorf("env = %q after the removal of B", got)
		}
		config["env"] = stringMap(nil)
		core.apply(config)
		if got := core.router.row()["env"]; got != "" {
			t.Errorf("env = %q after {}", got)
		}
		core.wantNoChange(config)

		// The text form of the same arguments is no change.
		delete(config, "cmd_args")
		config["cmd"] = cty.StringVal("-c,print('hello world')")
		core.wantNoChange(config)
	})
}

func TestContainerEnvWo(t *testing.T) {
	forEachContainer(t, func(t *testing.T, core *unsetCore, _ *[]string) {
		plain := containerConfig(unsetConfig{"env": stringMap(map[string]string{"TOKEN": "plain"})})
		secret := func(value string, version int64) unsetConfig {
			return containerConfig(unsetConfig{"env_wo": cty.StringVal(value), "env_wo_version": cty.NumberIntVal(version)})
		}
		check := func(step, want string) {
			t.Helper()
			if got := core.router.row()["env"]; got != want {
				t.Errorf("%s: env on the router = %q, want %q", step, got, want)
			}
			if text := fmt.Sprintf("%#v %s", core.state, core.private); strings.Contains(text, "hidden") {
				t.Errorf("%s: the secret is in the state: %s", step, text)
			}
		}

		core.apply(secret("TOKEN=hidden=1,B=hidden2", 1))
		check("create", "TOKEN=hidden=1,B=hidden2")
		core.wantNoChange(secret("TOKEN=hidden3", 1))
		planned, private := core.plan(secret("TOKEN=hidden3", 2))
		if text := fmt.Sprintf("%#v %s", planned, private); strings.Contains(text, "hidden") {
			t.Errorf("the secret is in the plan: %s", text)
		}
		core.apply(secret("TOKEN=hidden3", 2))
		check("new version", "TOKEN=hidden3")

		other := secret("TOKEN=hidden4", 2)
		other["comment"] = cty.StringVal("new")
		core.apply(other)
		check("unrelated update", "TOKEN=hidden3")

		core.apply(plain)
		check("to env", "TOKEN=plain")
		core.wantNoChange(plain)

		// The router has the secret, but the reply got lost, and the state had env.
		core.router.lost = true
		if _, err := core.tryApply(secret("TOKEN=hidden5", 1)); err == nil {
			t.Error("no error for a lost reply")
		}
		core.router.lost = false
		core.read()
		check("lost reply", "TOKEN=hidden5")
		core.apply(secret("TOKEN=hidden5", 1))
		check("to env_wo", "TOKEN=hidden5")
		core.wantNoChange(secret("TOKEN=hidden5", 1))

		// The other way: the router still has the secret after the failure.
		core.router.reject = true
		if _, err := core.tryApply(plain); err == nil {
			t.Error("no error for a rejected change")
		}
		core.router.reject = false
		core.read()
		check("rejected change", "TOKEN=hidden5")

		core.apply(containerConfig(nil))
		check("removed", "")

		core.apply(plain)
		core.router.reject = true
		if _, err := core.tryApply(containerConfig(nil)); err == nil {
			t.Error("no error for a rejected removal")
		}
		core.router.reject = false
		core.apply(containerConfig(nil))
		check("removed after a failure", "")
	})
}

// The first request with variables fails after the router has made the change. Then the configuration changes, or not.
func TestContainerEnvAfterFailure(t *testing.T) {
	secret := func(version int64) unsetConfig {
		return containerConfig(unsetConfig{"env_wo": cty.StringVal("A=hidden"), "env_wo_version": cty.NumberIntVal(version)})
	}
	plain := containerConfig(unsetConfig{"env": stringMap(map[string]string{"A": "hidden"})})
	none := containerConfig(nil)

	for name, tc := range map[string]struct {
		before, failed, next unsetConfig
		want                 string
	}{
		"env_wo, retry":         {none, secret(1), secret(1), "A=hidden"},
		"env_wo, removal":       {none, secret(1), none, ""},
		"env, retry":            {none, plain, plain, "A=hidden"},
		"env, removal":          {none, plain, none, ""},
		"env to env_wo, back":   {containerConfig(unsetConfig{"env": stringMap(map[string]string{"A": "old"})}), secret(1), plain, "A=hidden"},
		"env_wo, older version": {secret(1), secret(2), secret(1), "A=hidden"},
	} {
		t.Run(name, func(t *testing.T) {
			forEachContainer(t, func(t *testing.T, core *unsetCore, _ *[]string) {
				core.apply(tc.before)
				core.router.lost = true
				if _, err := core.tryApply(tc.failed); err == nil {
					t.Fatal("no error for a lost reply")
				}
				core.router.lost = false
				core.router.hand(MikrotikItem{"env": "A=from the failed request"})
				core.read()
				if text := fmt.Sprintf("%#v", core.state); strings.Contains(text, "from the failed request") {
					t.Errorf("a read saved the variables: %s", text)
				}
				core.apply(tc.next)
				if got := core.router.row()["env"]; got != tc.want {
					t.Errorf("env = %q, want %q", got, tc.want)
				}
				core.wantNoChange(tc.next)
			})
		})
	}

	t.Run("not sent", func(t *testing.T) {
		forEachContainer(t, func(t *testing.T, core *unsetCore, _ *[]string) {
			core.apply(none)
			core.router.hand(MikrotikItem{"env": "OWN=1"})
			basic := core.router.hook
			core.router.hook = func(command string, args map[string]string) (string, bool) {
				if command == "stop" {
					return "failure: cannot stop", true
				}
				return basic(command, args)
			}
			for _, config := range []unsetConfig{secret(1), plain} {
				if _, err := core.tryApply(config); err == nil {
					t.Fatal("no error for a failed stop")
				}
				core.wantNoChange(none)
			}
			if got := core.router.row()["env"]; got != "OWN=1" {
				t.Errorf("env = %q, want the value that was set by hand", got)
			}
		})
	})
}

func TestContainerErrorHidesEnv(t *testing.T) {
	forEachContainer(t, func(t *testing.T, core *unsetCore, _ *[]string) {
		basic := core.router.hook
		core.router.hook = func(command string, args map[string]string) (string, bool) {
			if command == "add" {
				return "failure: bad value x1 or hidden-tail in " + args["env"], true
			}
			return basic(command, args)
		}
		logs := logRequests(t, core.server.provider.Meta().(Client))
		_, err := core.tryApply(containerConfig(unsetConfig{"env_wo": cty.StringVal("A=hidden,B=hidden-tail,C=x1"), "env_wo_version": cty.NumberIntVal(1)}))
		if err == nil || !strings.Contains(err.Error(), "bad value") {
			t.Fatalf("error = %v", err)
		}
		for _, secret := range []string{"hidden", "-tail", "x1"} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("the error has %q: %v", secret, err)
			}
			if strings.Contains(logs.String(), secret) {
				t.Errorf("the log has %q: %s", secret, logs)
			}
		}
	})
}

func TestContainerLimitsAreEqual(t *testing.T) {
	limits := map[*schema.Resource][]string{
		ResourceContainer():       {"memory_max", "swap_max", "shm_size"},
		ResourceContainerConfig(): {"memory_max", "swap_max"},
	}
	for r, names := range limits {
		for _, name := range names {
			for _, tc := range []struct {
				router, config string
				equal          bool
			}{
				{"512.0MiB", "512M", true},
				{"512.0MiB", "536870912", true},
				{"512MiB", "524288k", true},
				{"1.5GiB", "1536M", true},
				{"64.0KiB", "64K", true},
				{"536870912", "512M", true},
				{"unlimited", "unlimited", true},
				{"512.0MiB", "513M", false},
				{"1.5GiB", "1G", false},
				{"unlimited", "512M", false},
				{"512.0MiB", "unlimited", false},
				{"512.0MiB", "text", false},
				{"", "512M", false},
			} {
				d := resourceDataWithRawConfig(r, "x", map[string]cty.Value{name: cty.StringVal(tc.config)})
				if got := r.Schema[name].DiffSuppressFunc(name, tc.router, tc.config, d); got != tc.equal {
					t.Errorf("%s: %q and %q: equal = %v", name, tc.router, tc.config, got)
				}
			}
		}
	}
}

func TestContainerLimitIsNoChange(t *testing.T) {
	forEachContainer(t, func(t *testing.T, core *unsetCore, _ *[]string) {
		config := containerConfig(unsetConfig{"memory_max": cty.StringVal("512M"), "swap_max": cty.StringVal("1G"), "shm_size": cty.StringVal("64M")})
		core.apply(config)
		core.router.hand(MikrotikItem{"memory-max": "512.0MiB", "swap-max": "1.0GiB", "shm-size": "64.0MiB"})
		core.wantNoChange(config)

		config["comment"] = cty.StringVal("new")
		core.apply(config)
		args, _ := core.router.lastSet(t)
		for name, want := range map[string]string{"memory-max": "512M", "swap-max": "1G", "shm-size": "64M"} {
			if args[name] != want {
				t.Errorf("an unrelated update sent %s=%q, want %q", name, args[name], want)
			}
		}
	})
}

func TestContainerRejectsAmbiguousValues(t *testing.T) {
	core := newUnsetCore(t, "REST", containerType, &unsetRouter{})
	core.server.provider.SetMeta(&RestClient{Version: "7.25.3", Transport: TransportREST})
	for name, config := range map[string]unsetConfig{
		"comma in argument":      {"cmd_args": textList("a,b")},
		"quote in argument":      {"entrypoint_args": textList(`a"b`)},
		"single with spaces":     {"cmd_args": textList("a b")},
		"comma in value":         {"env": stringMap(map[string]string{"A": "hidden,value"})},
		"no cmd argument":        {"cmd_args": cty.ListValEmpty(cty.String)},
		"no entrypoint argument": {"entrypoint_args": cty.ListValEmpty(cty.String)},
		"env_wo without a key":   {"env_wo": cty.StringVal("A=1,hidden"), "env_wo_version": cty.NumberIntVal(1)},
		"env_wo without version": {"env_wo": cty.StringVal("A=hidden")},
		"version without env_wo": {"env_wo_version": cty.NumberIntVal(1)},
		"env_wo version 0":       {"env_wo": cty.StringVal("A=hidden"), "env_wo_version": cty.NumberIntVal(0)},
		"env and env_wo": {"env": stringMap(map[string]string{"A": "1"}), "env_wo": cty.StringVal("A=hidden"),
			"env_wo_version": cty.NumberIntVal(1)},
		"both forms":         {"mounts": textSet("a"), "mountlists": textSet("a")},
		"triggers and file":  {"repull_triggers": stringMap(map[string]string{"a": "1"}), "remote_image": cty.NullVal(cty.String), "file": cty.StringVal("x.tar")},
		"labels before 7.26": {"labels": stringMap(map[string]string{"a": "b"})},
	} {
		config = containerConfig(config)
		validated, err := core.server.ValidateResourceConfig(context.Background(), &tfprotov6.ValidateResourceConfigRequest{
			TypeName: containerType, Config: core.pack(core.object(config)),
			ClientCapabilities: &tfprotov6.ValidateResourceConfigClientCapabilities{WriteOnlyAttributesAllowed: true}})
		if err != nil {
			t.Fatal(err)
		}
		planned, err := core.server.PlanResourceChange(context.Background(), core.planRequest(config))
		if err != nil {
			t.Fatal(err)
		}
		problem := unsetErrors(append(validated.Diagnostics, planned.Diagnostics...))
		if problem == nil {
			t.Errorf("%s: no error", name)
		} else if strings.Contains(problem.Error(), "hidden") {
			t.Errorf("%s: the error has the value: %v", name, problem)
		}
	}

	core.server.provider.SetMeta(&RestClient{Version: "7.26", Transport: TransportREST})
	core.plan(containerConfig(unsetConfig{"labels": stringMap(map[string]string{"a": "b"})}))
}

func TestContainerGeneratedConfigIsValid(t *testing.T) {
	forEachContainer(t, func(t *testing.T, core *unsetCore, _ *[]string) {
		core.apply(containerConfig(unsetConfig{"mountlists": textSet("a"), "envlists": textSet("e"), "cmd": cty.StringVal("run it")}))
		resp, err := core.server.ImportResourceState(context.Background(), &tfprotov6.ImportResourceStateRequest{TypeName: containerType, ID: "*1"})
		if err != nil || unsetErrors(resp.Diagnostics) != nil {
			t.Fatal(err, resp.Diagnostics)
		}
		core.state = core.unpack(resp.ImportedResources[0].State)
		core.read()
		generated, err := core.server.GenerateResourceConfig(context.Background(), &tfprotov6.GenerateResourceConfigRequest{TypeName: containerType, State: core.pack(core.state)})
		if err != nil {
			t.Fatal(err)
		}
		// The image reference comes from the tag, which this router does not print.
		config := unsetConfig(core.unpack(generated.Config).AsValueMap())
		config["remote_image"] = cty.StringVal("library/alpine:latest")
		validated, err := core.server.ValidateResourceConfig(context.Background(), &tfprotov6.ValidateResourceConfigRequest{
			TypeName: containerType, Config: core.pack(core.object(config))})
		if err != nil || unsetErrors(validated.Diagnostics) != nil {
			t.Errorf("generated configuration: %v %v", err, unsetErrors(validated.Diagnostics))
		}
	})
}

func TestContainerEnvIsRedacted(t *testing.T) {
	body := redactJSON([]byte(`{"env":"T=hidden","env-current":"T=hidden","config-json":"{\"T\":\"hidden\"}","name":"c"}`))
	words := fmt.Sprint(redactAPIWords([]string{"/container/add", "=env=T=hidden"}))
	if strings.Contains(body+words, "hidden") || !strings.Contains(body, `"name":"c"`) {
		t.Errorf("log text: %s %s", body, words)
	}
}

func TestContainerRepull(t *testing.T) {
	const readFails = "read fails"
	grace := containerRepullGrace
	containerRepullGrace, containerRepullPoll = 500*time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() { containerRepullGrace, containerRepullPoll = grace, 0 })

	trigger := func(value string, more unsetConfig) unsetConfig {
		config := containerConfig(more)
		config["repull_triggers"] = stringMap(map[string]string{"date": value})
		return config
	}

	for name, tc := range map[string]struct {
		config  unsetConfig
		answer  string   // of the repull command
		states  []string // what the next reads show, the last one stays
		want    []string // the commands
		failure string   // a part of the error
		running bool     // at the end
	}{
		"download": {
			states: []string{"downloading/extracting", "stopped"}, want: []string{"stop", "repull", "start"}, running: true,
		},
		"flags appear late": {
			states: []string{"stopped", "downloading/extracting", "stopped"}, want: []string{"stop", "repull", "start"}, running: true,
		},
		"failure after a late start": {
			states: []string{"stopped", "downloading/extracting", "download/extract failed"}, want: []string{"stop", "repull"},
			failure: "failed to download",
		},
		"not seen": {states: []string{"stopped"}, want: []string{"stop", "repull", "start"}, running: true},
		"RouterOS starts it": {
			states: []string{"downloading/extracting", "running"}, want: []string{"stop", "repull"}, running: true,
		},
		"stays stopped": {
			config: unsetConfig{"running": cty.False},
			states: []string{"downloading/extracting", "stopped"}, want: []string{"stop", "set", "repull"},
		},
		"RouterOS starts it against the configuration": {
			config: unsetConfig{"running": cty.False},
			states: []string{"downloading/extracting", "running"}, want: []string{"stop", "set", "repull", "stop"},
		},
		"with another change": {
			config: unsetConfig{"comment": cty.StringVal("new")},
			states: []string{"downloading/extracting", "stopped"}, want: []string{"stop", "set", "repull", "start"}, running: true,
		},
		"rejected": {
			answer: "no such item", want: []string{"stop", "repull", "start"}, failure: "did not run", running: true,
		},
		"reply lost, no download": {
			answer: connectionLost, states: []string{"stopped"}, want: []string{"stop", "repull", "start"}, failure: "may have run", running: true,
		},
		"reply lost, no download, stays stopped": {
			config: unsetConfig{"running": cty.False},
			answer: connectionLost, states: []string{"stopped"}, want: []string{"stop", "set", "repull"}, failure: "may have run",
		},
		"server error, no download": {
			answer: serverError, states: []string{"stopped"}, want: []string{"stop", "repull", "start"}, failure: "may have run", running: true,
		},
		"reply lost, download fails": {
			answer: connectionLost, states: []string{"downloading/extracting", "download/extract failed"}, want: []string{"stop", "repull"},
			failure: "failed to download",
		},
		"some reads fail": {
			states: []string{readFails, readFails, "downloading/extracting", readFails, readFails, readFails, readFails, "stopped"},
			want:   []string{"stop", "repull", "start"}, running: true,
		},
		// A download can run. The stopped state is from before it.
		"too many reads fail": {
			states: append([]string{"stopped"}, slices.Repeat([]string{readFails}, containerRepullFailedReads+1)...),
			want:   []string{"stop", "repull"}, failure: "its end was not seen",
		},
		"reply lost, too many reads fail": {
			answer: connectionLost, states: append([]string{"stopped"}, slices.Repeat([]string{readFails}, containerRepullFailedReads+1)...),
			want: []string{"stop", "repull"}, failure: "may have run",
		},
		"reply lost, download seen": {
			answer: connectionLost, states: []string{"downloading/extracting", "stopped"}, want: []string{"stop", "repull", "start"}, running: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			forEachContainer(t, func(t *testing.T, core *unsetCore, commands *[]string) {
				core.apply(containerConfig(nil))
				core.wantNoChange(containerConfig(nil))

				basic := core.router.hook
				var pending []string
				core.router.hook = func(command string, args map[string]string) (string, bool) {
					switch {
					case command == "repull":
						*commands = append(*commands, command)
						if args["number"] != "*1" || len(args) != 1 {
							t.Errorf("repull arguments: %v", args)
						}
						pending = slices.Clone(tc.states)
						return tc.answer, true
					case command == "print" && len(pending) != 0:
						next := pending[0]
						pending = pending[1:]
						if next == readFails {
							return "failure: the router is busy", true
						}
						setContainerState(core.router.rows["*1"], next)
					}
					return basic(command, args)
				}

				*commands = nil
				_, err := core.tryApply(trigger("1", tc.config))
				if (err != nil) != (tc.failure != "") || err != nil && !strings.Contains(err.Error(), tc.failure) {
					t.Errorf("error = %v, want %q", err, tc.failure)
				}
				if !slices.Equal(*commands, tc.want) {
					t.Errorf("commands %v, want %v", *commands, tc.want)
				}
				if got := core.router.row()["running"] == "true"; got != tc.running {
					t.Errorf("running = %v, want %v", got, tc.running)
				}

				// The next apply downloads again only after a failure.
				tc := tc
				tc.answer, tc.states = "", nil
				*commands = nil
				changed, err := core.tryApply(trigger("1", tc.config))
				if tc.failure == "" && (changed || err != nil) {
					t.Errorf("the plan after a success is not empty: %v %v", err, *commands)
				}
				if tc.failure != "" && slices.Index(*commands, "repull") < 0 {
					t.Errorf("no second try after a failure: %v %v", err, *commands)
				}
			})
		})
	}
}

func TestContainerTimeouts(t *testing.T) {
	timeouts := ResourceContainer().Timeouts
	if timeouts.Update == nil || *timeouts.Update < 20*time.Minute || *timeouts.Create != 10*time.Minute || *timeouts.Delete != time.Minute {
		t.Errorf("timeouts: %+v", timeouts)
	}

	// The configured update timeout ends the wait for a download that does not end.
	forEachContainer(t, func(t *testing.T, core *unsetCore, _ *[]string) {
		config := func(trigger string) unsetConfig {
			return containerConfig(unsetConfig{
				"repull_triggers": stringMap(map[string]string{"a": trigger}),
				"timeouts": cty.ObjectVal(map[string]cty.Value{"create": cty.NullVal(cty.String), "delete": cty.NullVal(cty.String),
					"update": cty.StringVal("2s")}),
			})
		}
		core.apply(config("1"))
		basic := core.router.hook
		core.router.hook = func(command string, args map[string]string) (string, bool) {
			if command == "repull" {
				setContainerState(core.router.rows["*1"], "downloading/extracting")
				return "", true
			}
			return basic(command, args)
		}
		start := time.Now()
		if _, err := core.tryApply(config("2")); err == nil || !strings.Contains(err.Error(), "its end was not seen") {
			t.Errorf("error = %v", err)
		}
		if waited := time.Since(start); waited > time.Minute {
			t.Errorf("waited %s", waited)
		}
	})
}

// A container with running = false can change or go while its image is still on the way. Nothing runs then, and RouterOS takes a
// stop, but the download goes on.
func TestContainerChangesDuringTheDownload(t *testing.T) {
	for name, tc := range map[string]struct {
		end           string
		update, destr []string
		fails         bool
	}{
		"ends":               {end: "stopped", update: []string{"set"}, destr: []string{"remove"}},
		"ends and it starts": {end: "running", update: []string{"stop", "set"}, destr: []string{"stop", "remove"}},
		"fails":              {end: "download/extract failed", fails: true},
	} {
		t.Run(name, func(t *testing.T) {
			forEachContainer(t, func(t *testing.T, core *unsetCore, commands *[]string) {
				off := containerConfig(unsetConfig{"running": cty.False})
				core.apply(off)
				basic, reads := core.router.hook, 0
				core.router.hook = func(command string, args map[string]string) (string, bool) {
					switch {
					case command == "stop" && reads < 5:
						*commands = append(*commands, command)
						return "", true
					case command == "print":
						if reads++; reads == 5 {
							setContainerState(core.router.rows["*1"], tc.end)
						}
					}
					return basic(command, args)
				}
				download := func() {
					setContainerState(core.router.rows["*1"], "downloading/extracting")
					*commands, reads = nil, 0
				}
				check := func(what string, err error, want []string) {
					t.Helper()
					if tc.fails {
						if err == nil || !strings.Contains(err.Error(), "to be pulled") || !strings.Contains(err.Error(), tc.end) {
							t.Errorf("%s: error = %v", what, err)
						}
					} else if err != nil {
						t.Errorf("%s: %v", what, err)
					}
					if !slices.Equal(*commands, want) {
						t.Errorf("%s sent %v, want %v", what, *commands, want)
					}
				}
				download()
				_, err := core.tryApply(containerConfig(unsetConfig{"running": cty.False, "hostname": cty.StringVal("new")}))
				check("the update", err, tc.update)
				download()
				_, _, err = core.destroy()
				check("the destroy", err, tc.destr)
			})
		})
	}
}

func TestContainerRepullRetryAfterFailedDownload(t *testing.T) {
	forEachContainer(t, func(t *testing.T, core *unsetCore, commands *[]string) {
		core.apply(containerConfig(nil))
		setContainerState(core.router.rows["*1"], "download/extract failed") // left by the last apply
		basic, reads := core.router.hook, 0
		core.router.hook = func(command string, args map[string]string) (string, bool) {
			if command == "repull" {
				*commands = append(*commands, command)
				reads = 1
				return "", true
			}
			if command == "print" && reads > 0 {
				// The old failure is still there in the first reads.
				if state := map[int]string{3: "downloading/extracting", 4: "stopped"}[reads]; state != "" {
					setContainerState(core.router.rows["*1"], state)
				}
				reads++
			}
			return basic(command, args)
		}
		*commands = nil
		core.apply(containerConfig(unsetConfig{"repull_triggers": stringMap(map[string]string{"a": "2"})}))
		if want := []string{"set", "repull", "start"}; !slices.Equal(*commands, want) {
			t.Errorf("commands %v, want %v", *commands, want)
		}

		*commands = nil
		core.apply(containerConfig(nil))
		if len(*commands) != 0 {
			t.Errorf("the removal of the triggers sent %v", *commands)
		}
		core.wantNoChange(containerConfig(nil))
	})
}

func TestContainerCreateDoesNotRepull(t *testing.T) {
	forEachContainer(t, func(t *testing.T, core *unsetCore, commands *[]string) {
		config := containerConfig(unsetConfig{"repull_triggers": stringMap(map[string]string{"a": "1"})})
		core.apply(config)
		core.wantNoChange(config)
		if want := []string{"add", "start"}; !slices.Equal(*commands, want) {
			t.Errorf("commands %v, want %v", *commands, want)
		}
	})
}

func TestContainerConfigLimits(t *testing.T) {
	r := ResourceContainerConfig()
	d := resourceDataWithRawConfig(r, "container.config", map[string]cty.Value{"memory_max": cty.StringVal("512M")})
	// What the router printed: a value of its own, and another form of the configured one.
	for name, value := range map[string]string{"swap_max": "unlimited", "memory_max": "512.0MiB"} {
		if err := d.Set(name, value); err != nil {
			t.Fatal(err)
		}
	}
	client := &containerConfigClient{}
	if diags := r.UpdateContext(context.Background(), d, client); diags.HasError() {
		t.Fatal(diags)
	}
	if want := (MikrotikItem{"memory-max": "512M"}); !maps.Equal(client.sent, want) {
		t.Errorf("sent %v, want %v", client.sent, want)
	}
}

type containerConfigClient struct{ sent MikrotikItem }

func (c *containerConfigClient) GetExtraParams() *ExtraParams { return &ExtraParams{} }
func (c *containerConfigClient) GetTransport() TransportType  { return TransportREST }
func (c *containerConfigClient) SendRequest(method crudMethod, _ *URL, item MikrotikItem, _ interface{}) error {
	if method == crudPost {
		c.sent = item
	}
	return nil
}

// RouterOS reports an image with its registry in `tag`. A router with 7.25.3 and 7.26rc4 has resolved the names below
// so, except for the registries with a path: no image could be downloaded from one.
func TestContainerImageNames(t *testing.T) {
	const alpine, watchtower = "registry-1.docker.io/library/alpine:3.22", "ghcr.io/containrrr/watchtower:latest"
	for name, tc := range map[string]struct {
		registry, tag string // registry is empty for the default one
		same, other   []string
	}{
		"default registry": {
			tag:   alpine,
			same:  []string{"library/alpine:3.22", "docker.io/library/alpine:3.22", alpine, "https://" + alpine},
			other: []string{"library/alpine:3.21", "library/alpine", "library/busybox:3.22", "ghcr.io/library/alpine:3.22"},
		},
		"registry with a scheme": {registry: "https://registry-1.docker.io", tag: alpine, same: []string{"library/alpine:3.22", alpine}, other: []string{"ghcr.io/library/alpine:3.22"}},
		"short registry":         {registry: "https://docker.io", tag: alpine, same: []string{"library/alpine:3.22", alpine}},
		"other registry": {
			registry: "https://ghcr.io", tag: watchtower,
			same:  []string{"containrrr/watchtower:latest", "containrrr/watchtower", watchtower, "ghcr.io/containrrr/watchtower"},
			other: []string{"docker.io/containrrr/watchtower:latest", "containrrr/watchtower:1.7.1"},
		},
		"registry with a path": {
			registry: "https://ghcr.io/v2/", tag: watchtower,
			same:  []string{"containrrr/watchtower:latest", "containrrr/watchtower", watchtower},
			other: []string{"docker.io/containrrr/watchtower:latest", "containrrr/watchtower:1.7.1"},
		},
		"registry with a path in the image": {
			registry: "https://ghcr.io/containrrr", tag: watchtower,
			same:  []string{"watchtower:latest", watchtower},
			other: []string{"containrrr/watchtower:1.7.1"},
		},
		"image of another registry": {registry: "https://ghcr.io", tag: alpine, same: []string{alpine, "docker.io/library/alpine:3.22"}, other: []string{"ghcr.io/library/alpine:3.22"}},
		"no registry":               {registry: "-", tag: alpine, same: []string{alpine}},
	} {
		t.Run(name, func(t *testing.T) {
			forEachContainer(t, func(t *testing.T, core *unsetCore, _ *[]string) {
				report := MikrotikItem{"tag": tc.tag}
				switch tc.registry { // the fake router has one row for each path, so it also answers for /container/config
				case "":
					report["assumed-registry-url"] = "docker.io"
				case "-":
					report["registry-url"] = ""
				default:
					report["registry-url"] = tc.registry
				}
				core.router.always = report
				image := func(name string) unsetConfig {
					return containerConfig(unsetConfig{"remote_image": cty.StringVal(name), "running": cty.False})
				}
				for _, same := range tc.same {
					core.state = cty.NullVal(core.state.Type())
					core.private = nil
					core.router.rows = map[string]MikrotikItem{}
					core.apply(image(same))
					core.wantNoChange(image(same))
					// The state never has the registry of /container/config.
					if name := core.state.GetAttr("remote_image").AsString(); !hasRegistry(same) && name != same || hasRegistry(same) && !sameImage(name, tc.same[0]) {
						t.Errorf("%q is %q in the state", same, name)
					}
					core.wantNoChange(image(tc.tag))
					// v2.24.0 can have left the full name in the state.
					core.setState("remote_image", tc.tag)
					core.wantNoChange(image(same))
					for _, other := range tc.other {
						if !core.replaces(image(other)) {
							t.Errorf("%q does not replace %q", other, same)
						}
					}
				}
			})
		})
	}
}

func (c *unsetCore) setState(name, value string) {
	values := c.state.AsValueMap()
	values[name] = cty.StringVal(value)
	c.state = cty.ObjectVal(values)
}

// It is not known whether RouterOS reports the path of a registry URL. A path that is also the start of the name stays.
func TestContainerImageStartsLikeThePathOfTheRegistry(t *testing.T) {
	forEachContainer(t, func(t *testing.T, core *unsetCore, _ *[]string) {
		config := containerConfig(unsetConfig{"remote_image": cty.StringVal("library/alpine:3.22"), "running": cty.False})
		core.router.always = MikrotikItem{"tag": "mirror.example/library/alpine:3.22", "registry-url": "https://mirror.example/library"}
		core.apply(config)
		core.wantNoChange(config)
		core.wantText("remote_image", "library/alpine:3.22")
	})
}

// replaces says that the plan replaces the resource.
func (c *unsetCore) replaces(config unsetConfig) bool {
	c.t.Helper()
	c.read()
	resp, err := c.server.PlanResourceChange(context.Background(), c.planRequest(config))
	if err == nil {
		err = unsetErrors(resp.Diagnostics)
	}
	if err != nil {
		c.t.Fatalf("plan: %v", err)
	}
	return len(resp.RequiresReplace) != 0
}

// A name without a registry means another image when the registry of /container/config changes.
func TestContainerImageOfAnotherRegistry(t *testing.T) {
	forEachContainer(t, func(t *testing.T, core *unsetCore, _ *[]string) {
		const full = "registry-1.docker.io/library/alpine:3.22"
		short := containerConfig(unsetConfig{"remote_image": cty.StringVal("library/alpine:3.22"), "running": cty.False})
		core.router.always = MikrotikItem{"tag": full, "assumed-registry-url": "docker.io"}
		core.apply(short)
		core.wantNoChange(short)
		core.router.always = MikrotikItem{"tag": full, "registry-url": "https://ghcr.io"}
		if !core.replaces(short) {
			t.Error("the new registry does not replace the container")
		}
		core.wantNoChange(containerConfig(unsetConfig{"remote_image": cty.StringVal(full), "running": cty.False}))
	})
}

// RouterOS adds a slash at the start of a path and removes the one at the end.
func TestContainerPaths(t *testing.T) {
	text := cty.StringVal
	for name, tc := range map[string]struct {
		menu   string
		config unsetConfig
		paths  []string
	}{
		"mounts":    {"routeros_container_mounts", unsetConfig{"list": text("a")}, []string{"src", "dst"}},
		"config":    {"routeros_container_config", unsetConfig{}, []string{"tmpdir", "layer_dir"}},
		"container": {containerType, containerConfig(unsetConfig{"running": cty.False}), []string{"root_dir", "layer_dir"}},
	} {
		t.Run(name, func(t *testing.T) {
			forEachUnsetTransport(t, tc.menu, func(t *testing.T, core *unsetCore) {
				var commands []string
				containerRow(core, &commands)
				start := core.router.hook
				core.router.hook = func(command string, args map[string]string) (string, bool) {
					for _, path := range tc.paths {
						if value, ok := args[SnakeToKebab(path)]; ok && value != "" {
							args[SnakeToKebab(path)] = "/" + strings.Trim(value, "/")
						}
					}
					return start(command, args)
				}
				config := func(path string) unsetConfig {
					all := maps.Clone(tc.config)
					for _, name := range tc.paths {
						all[name] = text(path)
					}
					return all
				}
				if name == "config" { // RouterOS always has it
					core.router.rows["*1"] = MikrotikItem{}
				}
				core.apply(config("disk/one"))
				for _, same := range []string{"disk/one", "/disk/one", "disk/one/", "/disk/one/"} {
					core.wantNoChange(config(same))
				}
				core.apply(config("disk/two"))
				if row := core.router.row(); row[SnakeToKebab(tc.paths[0])] != "/disk/two" {
					t.Errorf("row after a real change: %v", row)
				}
				core.wantNoChange(config("disk/two"))
			})
		})
	}
}

// The reported forms are what RouterOS 7.25.3 and 7.26rc4 print after a `set` of the configured one.
func TestContainerTmpfsForms(t *testing.T) {
	for _, tc := range []struct {
		configured, reported []string
		same                 bool
	}{
		{[]string{"/scratch:16777216:01777"}, []string{"/scratch:16777216:01777"}, true},
		{[]string{"/scratch:16M:01777"}, []string{"/scratch:16777216:01777"}, true},
		{[]string{"scratch/:16384k:0755"}, []string{"/scratch:16777216:0755"}, true},
		{[]string{"/scratch:16M:1777"}, []string{"/scratch:16777216:03361"}, true},
		{[]string{"/scratch:16M"}, []string{"/scratch:16777216:03361"}, true},
		{[]string{"/scratch"}, []string{"/scratch:1073741824:03361"}, true},
		{[]string{"/scratch:0:01777"}, []string{"/scratch:unlimited:01777"}, true},
		{[]string{"/b:32M:0700", "/a:16M:0700"}, []string{"/a:16777216:0700", "/b:33554432:0700"}, true},

		{[]string{"/scratch:32M:01777"}, []string{"/scratch:16777216:01777"}, false},
		{[]string{"/scratch:16M:1777"}, []string{"/scratch:16777216:01777"}, false},
		{[]string{"/scratch:16M:0755"}, []string{"/scratch:16777216:01777"}, false},
		{[]string{"/scratch:unknown"}, []string{"/scratch:16777216:01777"}, false},
		{[]string{"/other:16M"}, []string{"/scratch:16777216:01777"}, false},
		{[]string{"/a:16M", "/b:16M"}, []string{"/a:16777216:01777"}, false},
		{[]string{"/a:16M"}, []string{"/a:16777216:01777", "/b:16777216:01777"}, false},
		{[]string{"/a:16M", "/a:32M"}, []string{"/a:16777216:01777", "/a:16777216:01777"}, false},
	} {
		forEachContainer(t, func(t *testing.T, core *unsetCore, _ *[]string) {
			config := containerConfig(unsetConfig{"tmpfs": textSet(tc.configured...)})
			core.apply(config)
			core.router.hand(MikrotikItem{"tmpfs": strings.Join(tc.reported, ",")})
			core.read()
			if tc.same {
				core.wantEmptyPlan(config)
				return
			}
			plan, _ := core.plan(config)
			if planned := plan.GetAttr("tmpfs"); !planned.RawEquals(textSet(tc.configured...)) {
				t.Errorf("%v configured, %v reported: the plan has %#v", tc.configured, tc.reported, planned)
			}
		})
	}
}
