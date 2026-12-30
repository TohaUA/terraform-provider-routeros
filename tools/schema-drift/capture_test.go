package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// node is one entry of a synthetic console tree. No real device answered like this.
type node struct {
	kind     string // dir, cmd or arg
	children map[string]node
	readable []string // on the value-name argument of get: the candidates
}

func dir(children map[string]node) node { return node{kind: "dir", children: children} }

func cmd(args ...string) node {
	n := node{kind: "cmd", children: map[string]node{}}
	for _, a := range args {
		n.children[a] = node{kind: "arg"}
	}
	return n
}

func get(properties ...string) node {
	return node{kind: "cmd", children: map[string]node{"number": {kind: "arg"}, "value-name": {kind: "arg", readable: properties}}}
}

// syntheticTree has PoE and no radios. The tests serve it as a CHR, which no real CHR looks like.
func syntheticTree() node {
	return dir(map[string]node{"interface": dir(map[string]node{
		"ethernet": dir(map[string]node{
			"set":   cmd("numbers", "mtu", "name", "poe-out"),
			"get":   get("about", "mtu", "name", "poe-out", "running"),
			"print": cmd("proplist"),
			"poe": dir(map[string]node{
				"set":         cmd("numbers", "poe-out", "poe-priority"),
				"get":         get("name", "poe-out", "poe-priority"),
				"power-cycle": cmd("numbers", "duration"),
				"settings":    dir(map[string]node{"set": cmd("psu1-max-power"), "get": get("psu1-max-power")}),
			}),
			"switch": dir(map[string]node{
				"rule": dir(map[string]node{
					"add":            cmd("copy-from", "place-before", "ports", "switch"),
					"set":            cmd("numbers", "ports", "switch"),
					"get":            get("invalid", "ports", "switch"),
					"reset-counters": cmd("numbers"),
				}),
			}),
		}),
	})})
}

// fakeConsole serves a synthetic tree. override replaces the answer to one request ("child
// interface,ethernet"). Any request the capture command has no business sending fails the test.
type fakeConsole struct {
	tree     node
	resource string
	packages string
	override map[string]func(w http.ResponseWriter)
}

func (f *fakeConsole) start(t *testing.T) *httptest.Server {
	t.Helper()
	if f.resource == "" {
		f.resource = `{"board-name":"CHR","version":"7.25.3 (stable)"}`
	}
	if f.packages == "" {
		f.packages = `[{"name":"routeros"},{"name":"iot","disabled":"true"},{"name":"wireless","available":"true","disabled":"true"}]`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /rest/system/resource":
			_, _ = w.Write([]byte(f.resource))
			return
		case "GET /rest/system/package":
			_, _ = w.Write([]byte(f.packages))
			return
		case "POST /rest/console/inspect":
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type %q; RouterOS answers 415 without application/json", ct)
		}
		var q map[string]string
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Errorf("inspect request: %v", err)
		}
		if q["request"] != "child" && (q["request"] != "completion" || !strings.HasSuffix(q["path"], ",get,value-name")) {
			t.Errorf("inspect request %v can return the device's own items", q)
		}
		if answer := f.override[q["request"]+" "+q["path"]]; answer != nil {
			answer(w)
			return
		}
		n, segments := f.tree, strings.Split(q["path"], ",")
		for _, s := range segments {
			child, ok := n.children[s]
			if !ok {
				_, _ = w.Write([]byte(`[]`))
				return
			}
			n = child
		}
		var rows []map[string]string
		if q["request"] == "child" {
			rows = append(rows, map[string]string{"type": "self", "name": segments[len(segments)-1], "node-type": n.kind})
			for name, c := range n.children {
				rows = append(rows, map[string]string{"type": "child", "name": name, "node-type": c.kind})
			}
		} else {
			rows = append(rows, map[string]string{"type": "completion", "completion": " ", "show": "false", "text": "whitespace"})
			for _, name := range n.readable {
				rows = append(rows, map[string]string{"type": "completion", "completion": name, "show": "true"})
			}
		}
		_ = json.NewEncoder(w).Encode(rows)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// capture runs the capture command against the fake device and returns the file it wrote, nil if none.
func (f *fakeConsole) capture(t *testing.T) (raw []byte, code int, err error) {
	t.Helper()
	srv := f.start(t)
	clearConnEnv(t)
	t.Setenv("ROS_HOSTURL", srv.URL)
	t.Setenv("ROS_USERNAME", "reader")
	dest := filepath.Join(t.TempDir(), "fixture.json")
	code, err = runCapture(dest, 200*time.Millisecond)
	raw, readErr := os.ReadFile(dest)
	if readErr != nil && !os.IsNotExist(readErr) {
		t.Fatal(readErr)
	}
	return raw, code, err
}

func testAllowlist(t *testing.T) *allowlist {
	t.Helper()
	allow, err := newAllowlist(providerHardwareGroups())
	if err != nil {
		t.Fatal(err)
	}
	return allow
}

func mustParse(t *testing.T, raw []byte) *Fixture {
	t.Helper()
	f, err := ParseFixture(raw, testAllowlist(t))
	if err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}
	return f
}

func TestCapture(t *testing.T) {
	raw, code, err := (&fakeConsole{tree: syntheticTree()}).capture(t)
	if code != 0 || err != nil {
		t.Fatalf("code = %d, err = %v", code, err)
	}
	f := mustParse(t, raw)
	if f.Board != "CHR" || f.RouterOS != "7.25.3 (stable)" || !slices.Equal(f.Packages, []string{"routeros"}) {
		t.Errorf("identity = %q %q %q; disabled and available packages are not installed", f.Board, f.RouterOS, f.Packages)
	}
	want := map[string]*FixtureMenu{
		"/interface/ethernet": {Status: StatusObserved, Writable: []string{"mtu", "name", "poe-out"}, ReadOnly: []string{"running"}},
		"/interface/ethernet/poe": {Status: StatusObserved, Writable: []string{"poe-out", "poe-priority"},
			ReadOnly: []string{"name"}},
		"/interface/ethernet/poe/settings": {Status: StatusObserved, Writable: []string{"psu1-max-power"}},
		"/interface/ethernet/switch":       {Status: StatusObserved},
		"/interface/ethernet/switch/rule": {Status: StatusObserved, Writable: []string{"place-before", "ports", "switch"},
			ReadOnly: []string{"invalid"}},
		"/interface/ethernet/switch/rule/reset-counters":     {Status: StatusCommand},
		"/interface/ethernet/switch/rule/reset-counters-all": {Status: StatusAbsent},
		"/interface/ethernet/switch/port":                    {Status: StatusAbsent},
		"/interface/wifi":                                    {Status: StatusAbsent},
		"/interface/wifi/configuration":                      {Status: StatusAbsent},
		"/interface/wireless":                                {Status: StatusAbsent},
	}
	for path, m := range want {
		if !reflect.DeepEqual(f.Menus[path], m) {
			t.Errorf("%s = %+v, want %+v", path, f.Menus[path], m)
		}
	}
	// Every menu the provider manages gets a state, so nothing is silently left out.
	for _, g := range providerHardwareGroups() {
		if f.Menus[g.Path] == nil {
			t.Errorf("%s has no state", g.Path)
		}
	}
}

// What identifies a device or its network is put in every field the device controls. None of it may
// reach the file, and the names next to it must still be recorded.
func TestCaptureKeepsIdentityOut(t *testing.T) {
	secrets := []string{"HCQ08SECRET1", "48:A9:8A:01:02:03", "192.168.88.1", "2001:db8::1", "antons-router", "home.example.net", "MySSID"}
	tree := syntheticTree()
	ethernet := tree.children["interface"].children["ethernet"]
	readable := ethernet.children["get"].children["value-name"]
	for _, s := range secrets {
		ethernet.children["set"].children[s] = node{kind: "arg"}
		ethernet.children["menu-"+s] = dir(map[string]node{"set": cmd("mtu")})
		tree.children["interface"].children[s] = dir(nil)
		readable.readable = append(readable.readable, s+"-status")
	}
	ethernet.children["get"].children["value-name"] = readable

	quote := `","serial-number":"` + strings.Join(secrets, " ") + `","text":"` + secrets[0]
	fake := &fakeConsole{
		tree:     tree,
		resource: `{"board-name":"CHR","version":"7.25.3 (stable)` + quote + `"}`,
		packages: `[{"name":"routeros` + quote + `"},{"name":"` + secrets[4] + `"}]`,
		override: map[string]func(w http.ResponseWriter){
			"child interface,ethernet,poe": func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"detail":"` + strings.Join(secrets, " ") + `","message":"` + secrets[0] + `"}`))
			},
		},
	}
	raw, _, _ := fake.capture(t)
	if raw == nil {
		t.Fatal("no fixture was written")
	}
	for _, s := range secrets {
		if strings.Contains(string(raw), s) {
			t.Errorf("%q reached the fixture", s)
		}
	}
	f := mustParse(t, raw)
	m := f.Menus["/interface/ethernet"]
	if m.Withheld != 2*len(secrets) || m.WithheldMenus != len(secrets) || f.WithheldPackages != 1 {
		t.Errorf("withheld = %d properties, %d menus and %d packages, want %d, %d and 1",
			m.Withheld, m.WithheldMenus, f.WithheldPackages, 2*len(secrets), len(secrets))
	}
	if !slices.Contains(m.Writable, "poe-out") || !slices.Contains(m.ReadOnly, "running") {
		t.Errorf("menu lost its own names: %+v", m)
	}

	for name, resource := range map[string]string{
		"board":             `{"board-name":"antons-router","version":"7.25.3 (stable)"}`,
		"text behind board": `{"board-name":"hAP ax^2 HCQ08SECRET1","version":"7.25.3 (stable)"}`,
		"version":           `{"board-name":"CHR","version":"7.25.3 HCQ08SECRET1"}`,
	} {
		t.Run(name, func(t *testing.T) {
			raw, code, err := (&fakeConsole{tree: syntheticTree(), resource: resource}).capture(t)
			if code != 1 || err == nil || raw != nil {
				t.Errorf("code = %d, err = %v, file %q; want 1, an error and no file", code, err, raw)
			}
		})
	}
}

// The provider can get a resource for a menu whose parent it does not manage. The capture has to go
// through the parent, or it would record a menu the board has as absent.
func TestCaptureReachesMenusBelowUnlistedOnes(t *testing.T) {
	const parent, managed = "/interface/ethernet/newer", "/interface/ethernet/newer/settings"
	groups := append(providerHardwareGroups(), &MenuGroup{Path: managed, Resources: []*Resource{{Name: "routeros_newer", Path: managed}}})
	allow, err := newAllowlist(groups)
	if err != nil {
		t.Fatal(err)
	}
	tree := syntheticTree()
	tree.children["interface"].children["ethernet"].children["newer"] = dir(map[string]node{
		"settings": dir(map[string]node{"set": cmd("mtu"), "get": get("mtu")}),
	})
	client := &Client{Base: (&fakeConsole{tree: tree}).start(t).URL, HTTP: http.DefaultClient}
	f, withheld, err := Capture(client, groups, allow)
	if err != nil {
		t.Fatal(err)
	}
	if len(withheld) != 0 {
		t.Errorf("withheld = %q", withheld)
	}
	for path, want := range map[string]*FixtureMenu{
		parent:  {Status: StatusObserved},
		managed: {Status: StatusObserved, Writable: []string{"mtu"}},
	} {
		if !reflect.DeepEqual(f.Menus[path], want) {
			t.Errorf("%s = %+v, want %+v", path, f.Menus[path], want)
		}
	}
}

func TestInstalledPackages(t *testing.T) {
	items := []map[string]string{
		{"name": "routeros"},
		{"name": "calea", "available": "true", "disabled": "true"},
		{"name": "gps", "disabled": "true"},
		{"name": "antons-branding"},
	}
	// The drivers and extras of the manual's package list explain the menus of a board.
	want := []string{"cmr", "hotspot", "iot-bt-extra", "routeros", "switch-marvell", "wifi-halow-mm", "wifi-mediatek", "wifi-qcom",
		"wifi-qcom-ac", "wifi-qcom-be", "wireless"}
	for _, name := range want {
		items = append(items, map[string]string{"name": name})
	}
	allowed, withheld := installedPackages(items)
	if !slices.Equal(allowed, want) || !slices.Equal(withheld, []string{"package antons-branding"}) {
		t.Errorf("allowed = %q, withheld = %q", allowed, withheld)
	}
}

// A menu that cannot be read is unobserved with a code, and so is everything below it. It must never
// look like a menu or a property the board does not have.
func TestCaptureUnobservedMenus(t *testing.T) {
	const rule = "/interface/ethernet/switch/rule"
	status := func(code int) func(w http.ResponseWriter) {
		return func(w http.ResponseWriter) { w.WriteHeader(code) }
	}
	body := func(s string) func(w http.ResponseWriter) {
		return func(w http.ResponseWriter) { _, _ = w.Write([]byte(s)) }
	}
	for _, tc := range []struct {
		name, request string
		answer        func(w http.ResponseWriter)
		want          map[string]*FixtureMenu
	}{
		{"menu listing fails", "child interface,ethernet,switch", status(http.StatusInternalServerError), map[string]*FixtureMenu{
			"/interface/ethernet/switch":      {Status: StatusUnobserved, Reason: "http-500"},
			rule:                              {Status: StatusUnobserved, Reason: "parent"},
			"/interface/ethernet/switch/port": {Status: StatusUnobserved, Reason: "parent"},
		}},
		{"session closed", "child interface,ethernet,switch,rule", status(http.StatusBadRequest), map[string]*FixtureMenu{
			rule:                              {Status: StatusUnobserved, Reason: "http-400"},
			rule + "/reset-counters":          {Status: StatusUnobserved, Reason: "parent"},
			"/interface/ethernet/switch/port": {Status: StatusAbsent},
		}},
		{"answer without the node", "child interface,ethernet,switch,rule", body(`[]`), map[string]*FixtureMenu{
			rule: {Status: StatusUnobserved, Reason: "empty"},
		}},
		{"cut answer", "child interface,ethernet,switch,rule,add", body(`[{"type":"self"`), map[string]*FixtureMenu{
			rule:                     {Status: StatusUnobserved, Reason: "malformed"},
			rule + "/reset-counters": {Status: StatusCommand},
		}},
		{"slow answer", "child interface,ethernet,switch,rule,set", func(http.ResponseWriter) { time.Sleep(400 * time.Millisecond) }, map[string]*FixtureMenu{
			rule: {Status: StatusUnobserved, Reason: "timeout"},
		}},
		{"read-only names fail", "completion interface,ethernet,switch,rule,get,value-name", body(`[]`), map[string]*FixtureMenu{
			rule: {Status: StatusObserved, Writable: []string{"place-before", "ports", "switch"}, ReadOnlyUnobserved: "empty"},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeConsole{tree: syntheticTree(), override: map[string]func(w http.ResponseWriter){tc.request: tc.answer}}
			raw, code, err := fake.capture(t)
			if code != 1 || err == nil || !strings.Contains(err.Error(), "not fully observed") {
				t.Errorf("code = %d, err = %v; want 1 and the unobserved menus", code, err)
			}
			f := mustParse(t, raw)
			for path, m := range tc.want {
				if !reflect.DeepEqual(f.Menus[path], m) {
					t.Errorf("%s = %+v, want %+v", path, f.Menus[path], m)
				}
			}
			if m := f.Menus["/interface/ethernet/poe"]; m.Status != StatusObserved {
				t.Errorf("a menu that answered is %s", m.Status)
			}
		})
	}
}

// Without usable answers there is no fixture: an empty one would say the board supports nothing.
func TestCaptureRefusesUselessAnswers(t *testing.T) {
	noSet := syntheticTree()
	delete(noSet.children["interface"].children["ethernet"].children, "set")
	unauthorized := func(w http.ResponseWriter) { w.WriteHeader(http.StatusUnauthorized) }
	for _, tc := range []struct {
		name, want string
		fake       *fakeConsole
	}{
		{"write commands hidden", "no writable property", &fakeConsole{tree: noSet}},
		{"nothing readable", "http-401", &fakeConsole{tree: syntheticTree(),
			override: map[string]func(w http.ResponseWriter){"child interface": unauthorized}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, code, err := tc.fake.capture(t)
			if code != 1 || err == nil || !strings.Contains(err.Error(), tc.want) || raw != nil {
				t.Errorf("code = %d, err = %v, file %q; want 1, %q and no file", code, err, raw, tc.want)
			}
		})
	}
}

// Properties that CHR 7.25.3 or 7.26rc4 has and no resource of the menu supports yet, in the form of
// fixtures/known-missing.txt. That file is only for captures of hardware.
const chrMissing = `
/interface/ethernet equipment-id
/interface/ethernet hw-version
/interface/ethernet loid
/interface/ethernet loid-password
/interface/ethernet omcc-version
/interface/ethernet ploam-password
/interface/ethernet registration-id
/interface/ethernet serial-number
/interface/ethernet sw-version
/interface/ethernet vendor-id
/interface/ethernet/pon disabled
/interface/ethernet/pon equipment-id
/interface/ethernet/pon hw-version
/interface/ethernet/pon loid
/interface/ethernet/pon loid-password
/interface/ethernet/pon omcc-version
/interface/ethernet/pon ploam-password
/interface/ethernet/pon registration-id
/interface/ethernet/pon serial-number
/interface/ethernet/pon sw-version
/interface/ethernet/pon vendor-id
/interface/wifi/access-list days
/interface/wifi/access-list multi-passphrase-group
/interface/wifi/datapath batman-adv
/interface/wifi/interworking 3gpp-info-raw
/interface/wifi/network datapath.batman-adv
/interface/wifi/radio/settings default-country
/interface/wifi/steering 2g-probe-delay
/interface/wifi/steering transition-request-count
/interface/wifi/steering transition-request-period
/interface/wifi/steering transition-threshold
/interface/wifi/steering transition-threshold-time
/interface/wifi/steering transition-time
`

// Runs in CI against CHR. It checks the console answers the capture relies on; CHR itself has no PoE
// and no switch chip, so both must come out as absent menus.
func TestAccCapture(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("needs TF_ACC and a router in ROS_HOSTURL")
	}
	dest := filepath.Join(t.TempDir(), "fixture.json")
	if code, err := runCapture(dest, time.Minute); err != nil || code != 0 {
		t.Fatalf("code = %d, err = %v", code, err)
	}
	raw, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	f := mustParse(t, raw)
	if f.Board != "CHR" {
		t.Skipf("the menus below are those of CHR, this is %s", f.Board)
	}
	ethernet := f.Menus["/interface/ethernet"]
	if !slices.Contains(ethernet.Writable, "mtu") || !slices.Contains(ethernet.ReadOnly, "running") {
		t.Errorf("/interface/ethernet = %+v", ethernet)
	}
	if m := f.Menus["/interface/wifi"]; !slices.Contains(m.Writable, "mld-name") || !slices.Contains(m.ReadOnly, "master") {
		t.Errorf("/interface/wifi = %+v", m)
	}
	for _, path := range []string{"/interface/ethernet/poe", "/interface/ethernet/switch"} {
		if m := f.Menus[path]; m.Status != StatusAbsent {
			t.Errorf("%s = %+v, want absent", path, m)
		}
	}
	cmps, err := CompareFixture(f, providerHardwareGroups())
	if err != nil {
		t.Fatal(err)
	}
	if got := classOf(cmps, "routeros_interface_ethernet", "poe_out"); got != ClassUnsupported {
		t.Errorf("poe_out = %q, want %s", got, ClassUnsupported)
	}
	// A menu that CHR does not have says nothing about its attributes.
	absent := 0
	for _, c := range cmps {
		if f.Menus[c.Path].Status != StatusAbsent {
			continue
		}
		absent++
		if !strings.HasPrefix(c.Skipped, "menu absent: ") || c.Failed || len(c.Fields) != 0 {
			t.Errorf("%s (%s) = %q, failed %v, %d fields; want an absent menu without fields", c.Path, c.Resources, c.Skipped, c.Failed, len(c.Fields))
		}
	}
	if absent == 0 {
		t.Error("no menu of the provider is absent")
	}

	// A name that was left out hides a missing property. Check it and add it to allowed-names.txt; the log above has it.
	if f.WithheldPackages != 0 {
		t.Errorf("%d packages were withheld", f.WithheldPackages)
	}
	for path, m := range f.Menus {
		if m.Withheld != 0 || m.WithheldMenus != 0 {
			t.Errorf("%s: %d properties and %d menus were withheld", path, m.Withheld, m.WithheldMenus)
		}
	}

	// The check that TestCommittedFixtures makes for a committed file.
	if err := os.WriteFile(filepath.Join(filepath.Dir(dest), "known-missing.txt"), []byte(chrMissing), 0o600); err != nil {
		t.Fatal(err)
	}
	n, problems := fixtureProblems(t, filepath.Dir(dest))
	if n != 1 {
		t.Errorf("%d fixtures compared, want 1", n)
	}
	for _, p := range problems {
		if strings.HasPrefix(p, "known-missing.txt: ") {
			t.Log(p) // the other version has it, or a resource got it since
			continue
		}
		t.Error(p)
	}
}
