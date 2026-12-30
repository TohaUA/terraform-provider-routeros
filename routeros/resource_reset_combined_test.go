package routeros

import (
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
)

func forEachResetContainer(t *testing.T, test func(t *testing.T, core *unsetCore, commands *[]string)) {
	forEachResetTransport(t, containerType, resetRemoved, nil, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
		var commands []string
		containerRow(core, &commands)
		test(t, core, &commands)
	})
}

// A new trigger alone sends no set command, but the reset of a removed attribute needs one.
func TestResetRemovedContainerWithNewTrigger(t *testing.T) {
	grace := containerRepullGrace
	containerRepullGrace, containerRepullPoll = 0, 1
	t.Cleanup(func() { containerRepullGrace, containerRepullPoll = grace, 0 })

	forEachResetContainer(t, func(t *testing.T, core *unsetCore, commands *[]string) {
		config := func(trigger string, more unsetConfig) unsetConfig {
			c := containerConfig(more)
			c["repull_triggers"] = stringMap(map[string]string{"date": trigger})
			return c
		}
		basic := core.router.hook
		core.router.hook = func(command string, args map[string]string) (string, bool) {
			if command == "repull" {
				*commands = append(*commands, command)
				return "", true
			}
			return basic(command, args)
		}
		core.apply(config("1", unsetConfig{"restart_policy": cty.StringVal("always")}))
		*commands = nil
		core.apply(config("2", nil))
		if sets := core.router.sets; len(sets) == 0 || sets[len(sets)-1]["restart-policy"] != "no" {
			t.Errorf("sets %v, want the default of restart-policy", sets)
		}
		if !slices.Contains(*commands, "set") || !slices.Contains(*commands, "repull") {
			t.Errorf("commands %v", *commands)
		}
		core.wantNoChange(config("2", nil))
	})
}

// RouterOS 7.25 has new names for these properties. The value stays managed under the new name.
func TestResetRemovedContainerRename(t *testing.T) {
	forEachResetContainer(t, func(t *testing.T, core *unsetCore, _ *[]string) {
		former := containerConfig(unsetConfig{"mounts": textSet("a"), "envlist": cty.StringVal("e"), "cmd": cty.StringVal("run it")})
		current := containerConfig(unsetConfig{"mountlists": textSet("a"), "envlists": textSet("e"), "cmd_args": textList("run", "it")})
		core.apply(former)
		if got := core.planWarnings(current); got != "" {
			t.Errorf("warnings for the new names: %s", got)
		}
		core.apply(current)
		if row := core.router.row(); row["mountlists"] != "a" || row["envlists"] != "e" || row["cmd"] == "" {
			t.Errorf("row = %v", row)
		}
		// The state still has the former names, so the plan shows the removal, and the router does not keep the lists.
		if got := core.planWarnings(containerConfig(nil)); strings.Contains(got, "mountlists") || strings.Contains(got, "envlists") {
			t.Errorf("warnings for lists that the plan removes: %q", got)
		}
		core.apply(containerConfig(nil))
		if row := core.router.row(); row["mountlists"] != "" || row["envlists"] != "" {
			t.Errorf("row after the removal = %v", row)
		}
	})
}

// Without the former names in the state, the lists stay on the router, and the plan says so.
func TestResetRemovedContainerListsStay(t *testing.T) {
	forEachResetContainer(t, func(t *testing.T, core *unsetCore, _ *[]string) {
		core.apply(containerConfig(unsetConfig{"mountlists": textSet("a"), "envlists": textSet("e")}))
		if got := core.planWarnings(containerConfig(nil)); !strings.Contains(got, "mountlists") || !strings.Contains(got, "envlists") {
			t.Errorf("no warning for the removed lists: %q", got)
		}
		core.wantNoChange(containerConfig(nil))
		if row := core.router.row(); row["mountlists"] != "a" || row["envlists"] != "e" {
			t.Errorf("row = %v", row)
		}
	})
}

func TestResetRemovedContainerPair(t *testing.T) {
	for _, name := range []string{"hosts", "labels"} {
		t.Run(name, func(t *testing.T) {
			forEachResetContainer(t, func(t *testing.T, core *unsetCore, _ *[]string) {
				config := func(pairs map[string]string) unsetConfig {
					return containerConfig(unsetConfig{name: stringMap(pairs)})
				}
				core.apply(config(map[string]string{"a": "192.0.2.1", "b": "192.0.2.2"}))
				for _, step := range []struct {
					pairs map[string]string
					want  string
				}{{map[string]string{"a": "192.0.2.1"}, "a=192.0.2.1"}, {nil, ""}} {
					if got := core.planWarnings(config(step.pairs)); got != "" {
						t.Errorf("warnings: %s", got)
					}
					core.apply(config(step.pairs))
					if got := core.router.row()[name]; got != step.want {
						t.Errorf("%s = %q, want %q", name, got, step.want)
					}
					core.wantNoChange(config(step.pairs))
				}
			})
		})
	}
}

// A mount has the same value under both names.
func TestResetRemovedContainerMountFormerName(t *testing.T) {
	forEachResetTransport(t, "routeros_container_mounts", resetRemoved, nil, func(t *testing.T, core *unsetCore, _ *ExtraParams) {
		config := func(name string) unsetConfig {
			return unsetConfig{name: cty.StringVal("l"), "src": cty.StringVal("/a"), "dst": cty.StringVal("/b")}
		}
		core.apply(config("list"))
		if got := core.planWarnings(config("name")); got != "" {
			t.Errorf("warnings for the former name: %s", got)
		}
		core.wantNoChange(config("name"))
	})
}

// Neither a container that does not stop nor a rejected update may hide that the lists are still on the router.
func TestContainerFormerNamesRemovalFails(t *testing.T) {
	for _, failing := range []string{"stop", "set", "lost reply"} {
		t.Run(failing, func(t *testing.T) {
			forEachContainer(t, func(t *testing.T, core *unsetCore, _ *[]string) {
				core.apply(containerConfig(unsetConfig{"mounts": textSet("a"), "envlist": cty.StringVal("e")}))
				basic := core.router.hook
				core.router.hook = func(command string, args map[string]string) (string, bool) {
					if command == failing {
						return "failure: not now", true
					}
					if command == "set" && failing == "lost reply" {
						row := core.router.rows["*1"] // row() would wait for the lock of this hook
						row["mountlists"], row["envlists"] = "", ""
						return "failure: not now", true
					}
					return basic(command, args)
				}
				if _, err := core.tryApply(containerConfig(nil)); err == nil {
					t.Fatal("the update did not fail")
				}
				core.router.hook = basic
				if failing == "lost reply" {
					core.read()
					for _, name := range []string{"mounts", "envlist"} {
						if len(heldKeys(core.state, []string{name})) != 0 {
							t.Errorf("%s = %#v", name, core.state.GetAttr(name))
						}
					}
					return
				}
				core.apply(containerConfig(nil))
				if row := core.router.row(); row["mountlists"] != "" || row["envlists"] != "" {
					t.Errorf("row after the second apply = %v", row)
				}
				core.wantNoChange(containerConfig(nil))
			})
		})
	}
}
