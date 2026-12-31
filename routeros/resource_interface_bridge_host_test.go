package routeros

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-routeros/routeros/v3/proto"
	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	testingterraform "github.com/hashicorp/terraform-plugin-testing/terraform"
)

const testInterfaceBridgeHostAddress = "routeros_interface_bridge_host.test"

// fakeBridgeHostTable is /interface/bridge/host of a router. It adds, changes and removes entries, and records these writes.
type fakeBridgeHostTable struct {
	mu     sync.Mutex
	rows   []MikrotikItem
	nextID int
	writes []string
	added  MikrotikItem // the properties the router sets on a new entry
}

// A learned host with every property RouterOS 7.25.3 can print for this menu.
func testLearnedBridgeHost(id, mac string) MikrotikItem {
	return MikrotikItem{
		".id": id, "mac-address": mac, "bridge": "bridge1", "interface": "ether5", "on-interface": "ether5", "vid": "10",
		"dynamic": "true", "local": "false", "external": "true", "invalid": "false", "disabled": "false",
		"aged": "false", "aged-peer": "false", "about": "", "remote-ip": "192.0.2.1", "dhcpv4-ip": "192.0.2.2",
		"dhcpv4-server-id": "192.0.2.3", "dhcpv4-status": "bound", "dhcpv4-expires-after": "9m",
	}
}

func testStaticBridgeHost(id string, properties MikrotikItem) MikrotikItem {
	row := testLearnedBridgeHost(id, "02:00:5E:00:53:01")
	delete(row, "vid")
	row["dynamic"], row["external"] = "false", "false"
	maps.Copy(row, properties)

	return row
}

func (f *fakeBridgeHostTable) row(id string) MikrotikItem {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, row := range f.rows {
		if row[".id"] == id {
			return maps.Clone(row)
		}
	}

	return nil
}

func (f *fakeBridgeHostTable) print(query map[string]string) []MikrotikItem {
	f.mu.Lock()
	defer f.mu.Unlock()
	rows := []MikrotikItem{}
	for _, row := range f.rows {
		if !slices.ContainsFunc(slices.Collect(maps.Keys(query)), func(name string) bool { return row[name] != query[name] }) {
			rows = append(rows, maps.Clone(row))
		}
	}

	return rows
}

func (f *fakeBridgeHostTable) add(args map[string]string) MikrotikItem {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	id := fmt.Sprintf("*%X", f.nextID)
	f.writes = append(f.writes, "add")
	row := testStaticBridgeHost(id, f.added)
	f.rows = append(f.rows, row)
	f.write(row, args)

	return maps.Clone(row)
}

// write stores the properties the way RouterOS does: "!name" unsets one, and a MAC address becomes upper case.
func (f *fakeBridgeHostTable) write(row MikrotikItem, args map[string]string) {
	for name, value := range args {
		if unset, ok := strings.CutPrefix(name, "!"); ok {
			delete(row, unset)
			continue
		}
		if name == "mac-address" {
			value = strings.ToUpper(value)
		}
		row[name] = value
	}
}

func (f *fakeBridgeHostTable) set(id string, args map[string]string) (MikrotikItem, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.writes = append(f.writes, "set "+id)
	for _, row := range f.rows {
		if row[".id"] != id {
			continue
		}
		f.write(row, args)
		return maps.Clone(row), true
	}

	return nil, false
}

func (f *fakeBridgeHostTable) remove(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.writes = append(f.writes, "remove "+id)
	before := len(f.rows)
	f.rows = slices.DeleteFunc(f.rows, func(row MikrotikItem) bool { return row[".id"] == id })

	return len(f.rows) < before
}

func (f *fakeBridgeHostTable) client(t *testing.T, transport string) Client {
	t.Helper()
	if transport == "REST" {
		return newMockRESTClient(t, f.serveREST)
	}

	dialer := &fakeDialer{}
	pool := newAPIPool(dialer.dial, 2*time.Second, 1)
	session, err := pool.acquire()
	if err != nil {
		t.Fatal(err)
	}
	pool.release(session, true)
	peer := dialer.peer(0)
	t.Cleanup(func() { _ = peer.Close() })

	go func() {
		w := proto.NewWriter(peer)
		for {
			words, err := readAPICommandWords(peer)
			if err != nil {
				return
			}
			f.serveAPI(w, words)
		}
	}()

	return &ApiClient{ctx: context.Background(), Transport: TransportAPI, pool: pool}
}

func (f *fakeBridgeHostTable) serveAPI(w proto.Writer, words []string) {
	args, query := map[string]string{}, map[string]string{}
	for _, word := range words[1:] {
		target := args
		if rest, ok := strings.CutPrefix(word, "?"); ok {
			target, word = query, "="+strings.TrimPrefix(rest, "=")
		}
		name, value, _ := strings.Cut(word[1:], "=")
		target[name] = value
	}
	id := args[".id"]
	delete(args, ".id")

	send := func(word string, row MikrotikItem) {
		w.BeginSentence()
		w.WriteWord(word)
		for name, value := range row {
			w.WriteWord("=" + name + "=" + value)
		}
		_ = w.EndSentence()
	}

	found, done := true, MikrotikItem{}
	switch command, _ := strings.CutPrefix(words[0], "/interface/bridge/host/"); command {
	case "print":
		for _, row := range f.print(query) {
			send("!re", row)
		}
	case "add":
		done["ret"] = f.add(args)[".id"]
	case "set":
		_, found = f.set(id, args)
	case "remove":
		found = f.remove(id)
	default:
		found = false
	}
	if !found {
		send("!trap", MikrotikItem{"message": "no such item"})
	}
	send("!done", done)
}

func (f *fakeBridgeHostTable) serveREST(w http.ResponseWriter, r *http.Request) {
	path, id, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/rest/interface/bridge/"), "/")
	var reply any
	found := path == "host"

	var args map[string]string
	if r.Method == http.MethodPut || r.Method == http.MethodPatch {
		found = found && json.NewDecoder(r.Body).Decode(&args) == nil
	}
	switch {
	case !found:
	case r.Method == http.MethodGet:
		query := map[string]string{}
		for name, values := range r.URL.Query() {
			query[name] = values[0]
		}
		reply = f.print(query)
	case r.Method == http.MethodPut:
		reply = f.add(args)
	case r.Method == http.MethodPatch:
		reply, found = f.set(id, args)
	case r.Method == http.MethodDelete:
		if found = f.remove(id); found {
			w.WriteHeader(http.StatusNoContent)
			return
		}
	default:
		found = false
	}

	w.Header().Set("Content-Type", "application/json")
	if !found {
		w.WriteHeader(http.StatusNotFound)
		reply = map[string]any{"error": http.StatusNotFound, "message": "Not Found"}
	}
	_ = json.NewEncoder(w).Encode(reply)
}

func testBridgeHostTransports(t *testing.T, test func(t *testing.T, transport string)) {
	t.Helper()
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) { test(t, transport) })
	}
}

// testBridgeHostPlan returns the state together with the configuration, as Terraform sends it, and the difference.
func testBridgeHostPlan(t *testing.T, state *InstanceState, config map[string]cty.Value) (*InstanceState, *InstanceDiff) {
	t.Helper()
	res := ResourceInterfaceBridgeHost()
	_, attrs := blockTestNullRawConfig(res)
	maps.Copy(attrs, config)

	prior := &InstanceState{}
	if state != nil {
		prior.ID, prior.Attributes = state.ID, state.Attributes
	}
	prior.RawConfig = cty.ObjectVal(attrs)

	diff, err := flat(res).Diff(context.Background(), prior, &ResourceConfig{}, nil)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}

	return prior, diff
}

func testBridgeHostApply(t *testing.T, client Client, state *InstanceState, config map[string]cty.Value) *InstanceState {
	t.Helper()
	prior, diff := testBridgeHostPlan(t, state, config)
	if diff.Empty() {
		t.Fatal("the plan is empty")
	}
	if state != nil && diff.RequiresNew() {
		t.Fatalf("the plan replaces the entry: %v", diff.Attributes)
	}
	next, diags := flat(ResourceInterfaceBridgeHost()).Apply(context.Background(), prior, diff, client)
	if len(diags) != 0 {
		t.Fatalf("apply: %+v", diags)
	}

	return next
}

func testBridgeHostRefresh(t *testing.T, client Client, state *InstanceState) *InstanceState {
	t.Helper()
	next, diags := flat(ResourceInterfaceBridgeHost()).Refresh(context.Background(), state, client)
	if len(diags) != 0 {
		t.Fatalf("refresh: %+v", diags)
	}

	return next
}

func testBridgeHostAttributes(t *testing.T, state *InstanceState, want map[string]string) {
	t.Helper()
	if state == nil {
		t.Fatal("the entry is not in the state")
	}
	for name, value := range want {
		if got := state.Attributes[name]; got != value {
			t.Errorf("%s = %q, want %q", name, got, value)
		}
	}
}

func testBridgeHostConfig(overrides map[string]cty.Value) map[string]cty.Value {
	config := map[string]cty.Value{
		"bridge":      cty.StringVal("bridge1"),
		"interface":   cty.StringVal("ether2"),
		"mac_address": cty.StringVal("02:00:5e:00:53:01"),
		"vid":         cty.NumberIntVal(10),
		"comment":     cty.StringVal("printer"),
	}
	maps.Copy(config, overrides)

	return config
}

func TestInterfaceBridgeHostLifecycle(t *testing.T) {
	testBridgeHostTransports(t, func(t *testing.T, transport string) {
		// The bridge has already learned the same address in the same VLAN, on another port.
		learned := testLearnedBridgeHost("*1", "02:00:5E:00:53:01")
		table := &fakeBridgeHostTable{rows: []MikrotikItem{maps.Clone(learned)}, nextID: 1}
		client := table.client(t, transport)

		state := testBridgeHostApply(t, client, nil, testBridgeHostConfig(nil))
		if state.ID != "*2" {
			t.Fatalf("ID = %s, want the new entry *2", state.ID)
		}
		state = testBridgeHostRefresh(t, client, state)
		testBridgeHostAttributes(t, state, map[string]string{
			"bridge": "bridge1", "interface": "ether2", "mac_address": "02:00:5E:00:53:01", "vid": "10",
			"comment": "printer", "disabled": "false", "invalid": "false",
		})

		for _, mac := range []string{"02:00:5e:00:53:01", "02:00:5E:00:53:01", "02-00-5e-00-53-01", "0200.5e00.5301"} {
			config := testBridgeHostConfig(map[string]cty.Value{"mac_address": cty.StringVal(mac)})
			if _, diff := testBridgeHostPlan(t, state, config); !diff.Empty() {
				t.Errorf("mac_address %s: the plan is not empty: %v", mac, diff.Attributes)
			}
		}

		// Every argument changes in place, and vid is unset.
		changed := map[string]cty.Value{
			"bridge":      cty.StringVal("bridge2"),
			"interface":   cty.StringVal("ether3"),
			"mac_address": cty.StringVal("0200.5e00.5302"),
			"disabled":    cty.True,
		}
		state = testBridgeHostApply(t, client, state, changed)
		testBridgeHostAttributes(t, state, map[string]string{
			"id": "*2", "bridge": "bridge2", "interface": "ether3", "mac_address": "0200.5e00.5302", "comment": "",
			"disabled": "true",
		})
		// The state gets the notation of the router from the next refresh.
		state = testBridgeHostRefresh(t, client, state)
		testBridgeHostAttributes(t, state, map[string]string{"mac_address": "02:00:5E:00:53:02"})
		if _, diff := testBridgeHostPlan(t, state, changed); !diff.Empty() {
			t.Errorf("the plan after the change is not empty: %v", diff.Attributes)
		}
		row := table.row("*2")
		if _, ok := row["vid"]; ok || row["bridge"] != "bridge2" || row["interface"] != "ether3" || row["comment"] != "" ||
			row["mac-address"] != "02:00:5E:00:53:02" || row["disabled"] != "yes" {
			t.Errorf("the entry on the router = %v", row)
		}

		if _, diags := flat(ResourceInterfaceBridgeHost()).Apply(context.Background(), state, &InstanceDiff{Destroy: true}, client); len(diags) != 0 {
			t.Fatalf("destroy: %+v", diags)
		}
		if want := []string{"add", "set *2", "remove *2"}; !slices.Equal(table.writes, want) {
			t.Errorf("writes = %v, want %v", table.writes, want)
		}
		if got := table.row("*1"); !maps.Equal(got, learned) || len(table.rows) != 1 {
			t.Errorf("the table = %v, want only the untouched learned entry", table.rows)
		}
	})
}

func TestInterfaceBridgeHostCreateRejectsDynamicEntry(t *testing.T) {
	testBridgeHostTransports(t, func(t *testing.T, transport string) {
		table := &fakeBridgeHostTable{added: MikrotikItem{"dynamic": "true"}}
		prior, diff := testBridgeHostPlan(t, nil, testBridgeHostConfig(nil))

		state, diags := flat(ResourceInterfaceBridgeHost()).Apply(context.Background(), prior, diff, table.client(t, transport))
		assertDiagHasError(t, diags, "does not exist or is dynamic")
		if state != nil {
			t.Errorf("state = %v, want none", state)
		}
	})
}

func TestInterfaceBridgeHostDrift(t *testing.T) {
	testBridgeHostTransports(t, func(t *testing.T, transport string) {
		table := &fakeBridgeHostTable{}
		client := table.client(t, transport)
		state := testBridgeHostApply(t, client, nil, testBridgeHostConfig(nil))

		// The interface of the entry was removed. Only the flag changes, and it does not cause a plan.
		if _, ok := table.set(state.ID, map[string]string{"invalid": "true"}); !ok {
			t.Fatal("no entry on the router")
		}
		state = testBridgeHostRefresh(t, client, state)
		testBridgeHostAttributes(t, state, map[string]string{"invalid": "true"})
		if _, diff := testBridgeHostPlan(t, state, testBridgeHostConfig(nil)); !diff.Empty() {
			t.Errorf("the plan for an invalid entry is not empty: %v", diff.Attributes)
		}

		// The interface is back, and the reply no longer contains the flag.
		table.set(state.ID, map[string]string{"!invalid": ""})
		state = testBridgeHostRefresh(t, client, state)
		testBridgeHostAttributes(t, state, map[string]string{"invalid": "false"})

		for name, args := range map[string]map[string]string{
			"missing": {"!vid": "", "!comment": ""},
			"empty":   {"vid": "", "comment": ""},
		} {
			table.set(state.ID, args)
			refreshed := testBridgeHostRefresh(t, client, state)
			_, diff := testBridgeHostPlan(t, refreshed, testBridgeHostConfig(nil))
			if diff.Empty() || diff.Attributes["vid"] == nil || diff.Attributes["comment"] == nil {
				t.Errorf("%s vid and comment: the plan does not restore them: %v", name, diff)
			}
		}
	})
}

// The entry in the state is gone, or its ID now belongs to a learned entry.
func TestInterfaceBridgeHostLeavesOtherEntriesAlone(t *testing.T) {
	for name, rows := range map[string][]MikrotikItem{
		"gone":    nil,
		"dynamic": {testLearnedBridgeHost("*2", "02:00:5E:00:53:01")},
	} {
		t.Run(name, func(t *testing.T) {
			testBridgeHostTransports(t, func(t *testing.T, transport string) {
				table := &fakeBridgeHostTable{}
				state := testBridgeHostApply(t, table.client(t, transport), nil, testBridgeHostConfig(nil))
				state.ID, state.Attributes["id"] = "*2", "*2"

				table = &fakeBridgeHostTable{rows: rows}
				client := table.client(t, transport)
				if refreshed := testBridgeHostRefresh(t, client, state); refreshed != nil {
					t.Errorf("refresh kept the entry: %v", refreshed)
				}

				prior, diff := testBridgeHostPlan(t, state, testBridgeHostConfig(map[string]cty.Value{"comment": cty.StringVal("new")}))
				_, diags := flat(ResourceInterfaceBridgeHost()).Apply(context.Background(), prior, diff, client)
				assertDiagHasError(t, diags, errorNoLongerExists.Error())

				deleted, diags := flat(ResourceInterfaceBridgeHost()).Apply(context.Background(), state, &InstanceDiff{Destroy: true}, client)
				if diags.HasError() || deleted != nil {
					t.Errorf("destroy: state %v, diagnostics %+v", deleted, diags)
				}
				if len(table.writes) != 0 {
					t.Errorf("writes = %v, want none", table.writes)
				}
			})
		})
	}
}

func TestInterfaceBridgeHostImport(t *testing.T) {
	testBridgeHostTransports(t, func(t *testing.T, transport string) {
		table := &fakeBridgeHostTable{rows: []MikrotikItem{
			testLearnedBridgeHost("*1", "02:00:5E:00:53:01"),
			testStaticBridgeHost("*2", MikrotikItem{"interface": "ether2", "comment": "printer"}),
		}}
		client := table.client(t, transport)
		res := ResourceInterfaceBridgeHost()

		for _, id := range []string{"*2", "comment=printer"} {
			d := flatData(res, nil)
			d.SetId(id)
			imported, err := res.Importer.StateContext(context.Background(), d, client)
			if err != nil || len(imported) != 1 {
				t.Fatalf("import %s: %v, error %v", id, imported, err)
			}
			state := testBridgeHostRefresh(t, client, stateOf(imported[0]))
			testBridgeHostAttributes(t, state, map[string]string{
				"id": "*2", "bridge": "bridge1", "interface": "ether2", "mac_address": "02:00:5E:00:53:01",
				"comment": "printer", "invalid": "false",
			})
			// `terraform plan -generate-config-out` would write vid = 0, which is not valid.
			if vid, ok := state.Attributes["vid"]; ok {
				t.Errorf("import %s: vid = %q, want no value", id, vid)
			}
		}

		for _, id := range []string{"*1", "vid=10"} {
			d := flatData(res, nil)
			d.SetId(id)
			_, err := res.Importer.StateContext(context.Background(), d, client)
			if err == nil || !strings.Contains(err.Error(), "*1") || !strings.Contains(err.Error(), "it is dynamic") {
				t.Errorf("import %s: error = %v, want one about the dynamic entry *1", id, err)
			}
		}

		d := flatData(res, nil)
		d.SetId("*9")
		imported, err := res.Importer.StateContext(context.Background(), d, client)
		if err != nil {
			t.Fatal(err)
		}
		if state := testBridgeHostRefresh(t, client, stateOf(imported[0])); state != nil {
			t.Errorf("import of a missing entry returned %v", state)
		}
	})
}

func TestInterfaceBridgeHostVidRange(t *testing.T) {
	for vid, valid := range map[int]bool{0: false, 1: true, 4094: true, 4095: false} {
		config := NewResourceConfigRaw(map[string]interface{}{
			"bridge": "bridge1", "interface": "ether2", "mac_address": "02:00:5E:00:53:01", "vid": vid,
		})
		if diags := flat(ResourceInterfaceBridgeHost()).Validate(config); diags.HasError() == valid {
			t.Errorf("vid %d: diagnostics %+v, want valid = %v", vid, diags, valid)
		}
	}
}

func TestAccInterfaceBridgeHostTest_basic(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			created := testAccInterfaceBridgeHostConfig(`
  bridge      = routeros_interface_bridge.host1.name
  interface   = routeros_interface_bridge_port.host1.interface
  mac_address = "02:00:5e:00:53:01"
  vid         = 10
  comment     = "static host"
`)
			changed := testAccInterfaceBridgeHostConfig(`
  bridge      = routeros_interface_bridge.host2.name
  interface   = routeros_interface_bridge_port.host2.interface
  mac_address = "02:00:5e:00:53:02"
  disabled    = true
`)
			var id string

			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/interface/bridge/host", "routeros_interface_bridge_host"),
				Steps: []resource.TestStep{
					{
						Config: created,
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testInterfaceBridgeHostAddress),
							resource.TestCheckResourceAttrWith(testInterfaceBridgeHostAddress, "id", func(value string) error {
								id = value
								return nil
							}),
							resource.TestCheckResourceAttr(testInterfaceBridgeHostAddress, "bridge", "tf-acc-host1"),
							resource.TestCheckResourceAttr(testInterfaceBridgeHostAddress, "interface", "ether3"),
							resource.TestCheckResourceAttr(testInterfaceBridgeHostAddress, "vid", "10"),
							resource.TestCheckResourceAttr(testInterfaceBridgeHostAddress, "comment", "static host"),
							resource.TestCheckResourceAttr(testInterfaceBridgeHostAddress, "disabled", "false"),
							// For a second after a bond released the port, RouterOS reports a new entry as invalid.
							testAccHostBecomesValid,
						),
					},
					// The state gets the notation of the router from the next refresh.
					{
						Config: created,
						Check: resource.ComposeTestCheckFunc(
							resource.TestCheckResourceAttr(testInterfaceBridgeHostAddress, "mac_address", "02:00:5E:00:53:01"),
							resource.TestCheckResourceAttr(testInterfaceBridgeHostAddress, "invalid", "false"),
						),
					},
					{
						Config:   strings.Replace(created, "02:00:5e:00:53:01", "02:00:5E:00:53:01", 1),
						PlanOnly: true,
					},
					{
						ResourceName:      testInterfaceBridgeHostAddress,
						ImportState:       true,
						ImportStateVerify: true,
					},
					{
						ResourceName:      testInterfaceBridgeHostAddress,
						ImportState:       true,
						ImportStateIdFunc: testAccDynamicBridgeHostID,
						ExpectError:       regexp.MustCompile(`it is dynamic`),
					},
					// Everything changes in place, and the entry no longer has a VLAN.
					{
						Config: changed,
						ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
							plancheck.ExpectResourceAction(testInterfaceBridgeHostAddress, plancheck.ResourceActionUpdate),
						}},
						Check: resource.ComposeTestCheckFunc(
							resource.TestCheckResourceAttrPtr(testInterfaceBridgeHostAddress, "id", &id),
							resource.TestCheckResourceAttr(testInterfaceBridgeHostAddress, "bridge", "tf-acc-host2"),
							resource.TestCheckResourceAttr(testInterfaceBridgeHostAddress, "interface", "ether4"),
							resource.TestCheckResourceAttr(testInterfaceBridgeHostAddress, "disabled", "true"),
						),
					},
					{
						Config: changed,
						Check:  resource.TestCheckResourceAttr(testInterfaceBridgeHostAddress, "mac_address", "02:00:5E:00:53:02"),
					},
					{
						ResourceName:      testInterfaceBridgeHostAddress,
						ImportState:       true,
						ImportStateVerify: true,
					},
				},
			})
		})
	}
}

// testAccDynamicBridgeHostID finds an entry that the bridge itself has added, such as the one for its own address.
func testAccDynamicBridgeHostID(*testingterraform.State) (string, error) {
	res, err := ReadItems(nil, "/interface/bridge/host", testAccProvider.Meta().(Client))
	if err != nil {
		return "", err
	}
	for _, item := range *res {
		if BoolFromMikrotikJSON(item["dynamic"]) {
			return item.GetID(Id), nil
		}
	}

	return "", fmt.Errorf("the router has no dynamic bridge host entry")
}

func testAccHostBecomesValid(s *testingterraform.State) error {
	id := s.RootModule().Resources[testInterfaceBridgeHostAddress].Primary.ID
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		rows, err := ReadItems(&ItemId{Id, id}, "/interface/bridge/host", testAccProvider.Meta().(Client))
		if err != nil {
			return err
		}
		if len(*rows) == 1 && (*rows)[0]["invalid"] != "true" {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the entry is still invalid: %v", *rows)
		}
	}
}

func testAccInterfaceBridgeHostConfig(arguments string) string {
	return providerConfig + `
resource "routeros_interface_bridge" "host1" {
  name           = "tf-acc-host1"
  vlan_filtering = true
}

resource "routeros_interface_bridge" "host2" {
  name           = "tf-acc-host2"
  vlan_filtering = true
}

resource "routeros_interface_bridge_port" "host1" {
  bridge    = routeros_interface_bridge.host1.name
  interface = "ether3"
  pvid      = 10 # an entry with a VLAN that its port is not a member of is invalid
}

resource "routeros_interface_bridge_port" "host2" {
  bridge    = routeros_interface_bridge.host2.name
  interface = "ether4"
}

resource "routeros_interface_bridge_host" "test" {` + arguments + `}
`
}
