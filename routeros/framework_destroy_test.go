package routeros

import (
	"context"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"maps"
	"reflect"
	"runtime"
	"slices"
	"sync"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

// destroy plans and applies a destroy, as another run of Terraform: this process has written nothing.
func (l *life) destroy() error {
	l.server.writes.Clear()
	none := l.pack(cty.NullVal(l.r.ImpliedType()))
	planned, err := l.server.PlanResourceChange(context.Background(), &tfprotov6.PlanResourceChangeRequest{
		TypeName: l.name, PriorState: l.pack(l.state), PriorPrivate: l.private, Config: none, ProposedNewState: none,
	})
	if err == nil {
		err = unsetErrors(planned.Diagnostics)
	}
	if err != nil {
		return err
	}
	resp, err := l.server.ApplyResourceChange(context.Background(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName: l.name, PriorState: l.pack(l.state), PlannedState: planned.PlannedState, PlannedPrivate: planned.PlannedPrivate, Config: none,
	})
	if err != nil {
		return err
	}
	l.state, l.private = l.unpack(resp.NewState), resp.Private
	return unsetErrors(resp.Diagnostics)
}

// refuseChanges makes the router refuse everything but a question. It returns how to end it.
func (l *life) refuseChanges() (end func()) {
	l.router.hook = func(command string, _ map[string]string) (string, bool) {
		return "failure: rejected by the test", command != "print" && command != "get"
	}
	return func() { l.router.hook = nil }
}

// A destroy that the router refuses changes nothing: the state and the record stay. What comes next, an update or the second
// destroy, sends the same and leaves the same on the router as without it. SDKv2 kept both too. This tries every second change
// of an object and each one of settings, with one transport and setting. A second
// destroy sends more than the removal only with reset_settings_on_destroy.
func TestRefusedDestroyChangesNothing(t *testing.T) {
	testClearProviderEnv(t)
	defer log.SetOutput(log.Writer())
	log.SetOutput(io.Discard)

	settings := []ExtraParams{{}, {ResetRemovedAttributes: true}, {ResetRemovedAttributes: true, ResetSettingsOnDestroy: true}}
	var mu sync.Mutex
	compared, resources := map[string]int{}, map[string]bool{}
	var all, nothing []string
	var wait sync.WaitGroup
	free := make(chan struct{}, min(4, runtime.GOMAXPROCS(0)))
	for name, r := range NewProvider().ResourcesMap {
		if isCommand(r) || slices.Contains(notInLifeTest, name) || slices.Contains(noUpdateInLifeTest, name) {
			continue
		}
		all = append(all, name)
		wait.Add(1)
		free <- struct{}{}
		go func() {
			defer func() { <-free; wait.Done() }()
			var lives []*life
			for _, transport := range testNames {
				for _, extra := range settings {
					l := newLife(t, name, transport)
					l.server.provider.SetMeta(resetTestClient{Client: l.server.provider.Meta().(Client), extra: &extra})
					lives = append(lives, l)
				}
			}
			for _, c := range failedCases(r) {
				hash := fnv.New32a()
				_, _ = hash.Write([]byte(name + c.name))
				at := int(hash.Sum32() % uint32(2*len(lives)))
				if _, ok := settingsMenus.Load(resourceMenu(r)); ok {
					at = at%2*len(settings) + len(settings) - 1 // without this setting its destroy asks nothing of the router
				}
				if at >= len(lives) {
					continue
				}
				l := lives[at]
				before, after := l.failedConfig(c.before), l.failedConfig(c.after)
				for next, change := range map[string]func() error{
					"update": func() error {
						action, planned, private, err := l.plan(after)
						if err != nil || action == "nothing" || action == "replace" {
							return err
						}
						return l.apply(planned, private, after)
					},
					"destroy": l.destroy,
				} {
					if next == "destroy" && !settings[at%len(settings)].ResetSettingsOnDestroy {
						continue
					}
					run := func(refused bool) (sets []MikrotikItem, rows map[string]MikrotikItem, err error, done bool) {
						l.start()
						if l.step(before) != nil || l.read() != nil || l.state.IsNull() {
							return nil, nil, nil, false
						}
						if refused {
							state, private := l.state, l.private
							end := l.refuseChanges()
							err := l.destroy()
							end()
							if err == nil {
								return nil, nil, nil, false // it asks nothing of the router
							}
							if !l.state.RawEquals(state) || !slices.Equal(recordedKeys(l.private), recordedKeys(private)) {
								t.Errorf("%s %s: the refused destroy changed the state or the record", name, c.name)
							}
						}
						l.router.sets = nil
						err = change()
						return l.router.sets, maps.Clone(l.router.rows), err, true
					}
					wantSets, wantRows, wantErr, ok := run(false)
					if !ok {
						continue
					}
					sets, rows, err, ok := run(true)
					if !ok {
						continue
					}
					mu.Lock()
					compared[fmt.Sprintf("%s, setting %d", next, at%len(settings))]++
					resources[name] = true
					mu.Unlock()
					if errorText(err) != errorText(wantErr) || !reflect.DeepEqual(rows, wantRows) || len(sets)+len(wantSets) != 0 && !reflect.DeepEqual(sets, wantSets) {
						t.Errorf("%s %s, setting %d: the %s after a refused destroy sent %v, error %v, without it %v, error %v", name, c.name, at%len(settings), next,
							sets, err, wantSets, wantErr)
					}
				}
			}
		}()
	}
	wait.Wait()

	if len(compared) != len(settings)+1 {
		t.Errorf("compared only %v", compared)
	}
	for _, name := range all {
		if resources[name] {
			continue
		}
		if _, ok := settingsMenus.Load(resourceMenu(NewProvider().ResourcesMap[name])); !ok {
			t.Errorf("no refused destroy of %s", name)
			continue
		}
		nothing = append(nothing, name)
	}
	t.Logf("a destroy resets nothing of %v", nothing)
	t.Logf("compared %v", compared)
}

// The case that was lost: the resource comes back without an argument, after its destroy was refused.
func TestArgumentRemovedAfterARefusedDestroy(t *testing.T) {
	testClearProviderEnv(t)
	channel := func(elements map[string]cty.Value) map[string]cty.Value {
		return map[string]cty.Value{"name": cty.StringVal("a"), "channel": cty.MapVal(elements)}
	}
	width, frequency := cty.StringVal("20mhz"), cty.StringVal("5180")
	for name, tc := range map[string]struct {
		resource      string
		reset         bool
		before, after map[string]cty.Value
		property      string
		want          string
	}{
		"an element of a map": {
			resource: "routeros_wifi_configuration",
			before:   channel(map[string]cty.Value{"width": width, "frequency": frequency}), after: channel(map[string]cty.Value{"width": width}),
			property: "!channel.frequency",
		},
		"with reset_removed_attributes": {
			resource: "routeros_interface_bridge", reset: true,
			before: map[string]cty.Value{"name": cty.StringVal("a"), "ageing_time": cty.StringVal("7m")}, after: map[string]cty.Value{"name": cty.StringVal("a")},
			property: "ageing-time", want: "5m",
		},
	} {
		for _, transport := range testNames {
			t.Run(name+"/"+transport, func(t *testing.T) {
				l := newLife(t, tc.resource, transport)
				if tc.reset {
					l.resetRemoved()
				}
				l.router.rows = map[string]MikrotikItem{}
				if err := l.step(l.config(tc.before)); err != nil {
					t.Fatal(err)
				}
				end := l.refuseChanges()
				if err := l.destroy(); err == nil {
					t.Fatal("the destroy was not refused")
				}
				end()
				if err := l.step(l.config(tc.after)); err != nil {
					t.Fatal(err)
				}
				if len(l.router.sets) != 1 {
					t.Fatalf("%d updates, want 1", len(l.router.sets))
				}
				if got, ok := l.router.sets[0][tc.property]; !ok || got != tc.want {
					t.Errorf("the update sent %v, want %s=%q", l.router.sets[0], tc.property, tc.want)
				}
			})
		}
	}
}
