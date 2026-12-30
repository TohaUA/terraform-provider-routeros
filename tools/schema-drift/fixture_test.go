package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

const syntheticFixture = "testdata/synthetic.json"

func readSynthetic(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile(syntheticFixture)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func findRow(cmps []*Comparison, resource, attr string) *Row {
	for _, c := range cmps {
		if !slices.Contains(c.Resources, resource) {
			continue
		}
		for i := range c.Fields {
			if c.Fields[i].Attr == attr {
				return &c.Fields[i]
			}
		}
	}
	return nil
}

func classOf(cmps []*Comparison, resource, attr string) string {
	if row := findRow(cmps, resource, attr); row != nil {
		return row.Class
	}
	return ""
}

// The file is the only place where a person can let a new name through, so it is checked itself.
func TestAllowedNamesFile(t *testing.T) {
	product := regexp.MustCompile(`^[A-Za-z]{2,}[A-Za-z0-9+^() -]{0,30}$`)
	shape := regexp.MustCompile(`^(/interface/)?[a-z0-9]+([./-][a-z0-9]+)*$`)
	var boards, menus, properties []string
	for _, line := range strings.Split(allowedNames, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if board, ok := strings.CutPrefix(line, "board "); ok {
			boards = append(boards, board)
			if !product.MatchString(board) {
				t.Errorf("%q does not look like a MikroTik product", board)
			}
			continue
		}
		if !shape.MatchString(line) || !strings.ContainsAny(line, "abcdefghijklmnopqrstuvwxyz") || net.ParseIP(line) != nil {
			t.Errorf("%q is not a RouterOS name", line)
		}
		if strings.HasPrefix(line, "/") {
			menus = append(menus, line)
			if !isHardwareMenu(line) {
				t.Errorf("%s is outside %v", line, fixtureRoots)
			}
			continue
		}
		properties = append(properties, line)
		if inSet(inspectMetaArgs, line) || line == "about" {
			t.Errorf("%q is not a property", line)
		}
	}
	for kind, list := range map[string][]string{"boards": boards, "menus": menus, "properties": properties} {
		for i, name := range list {
			if i > 0 && list[i-1] >= name {
				t.Errorf("%s: %q is out of order or repeated", kind, name)
			}
		}
	}
}

func TestParseFixture(t *testing.T) {
	raw, allow := readSynthetic(t), testAllowlist(t)
	f, err := ParseFixture(raw, allow)
	if err != nil {
		t.Fatal(err)
	}
	if !f.Synthetic {
		t.Error("the test data must say that it is synthetic")
	}
	if _, err := ParseFixture([]byte(strings.ReplaceAll(string(raw), "\n", "\r\n")), allow); err != nil {
		t.Errorf("a checkout with CRLF line ends: %v", err)
	}

	// Each case puts something that a fixture must not hold in a place where it could hide.
	for _, tc := range []struct{ name, old, new, want string }{
		{"host name as board", `"synthetic": true,
  "board": "synthetic"`, `"board": "antons-router"`, "not in allowed-names.txt"},
		{"MAC address behind the board", `"synthetic": true,
  "board": "synthetic"`, `"board": "hAP ax^2 48:A9:8A:01:02:03"`, "not in allowed-names.txt"},
		{"synthetic data under a real name", `"board": "synthetic"`, `"board": "hAP ax^2"`, "synthetic data must"},
		{"real data under the synthetic name", `"synthetic": true,
  `, ``, "not in allowed-names.txt"},
		{"IP address as version", `"7.25.3 (stable)"`, `"192.168.88.1"`, "not a RouterOS version"},
		{"text behind the version", `"7.25.3 (stable)"`, `"7.25.3 (stable) HCQ08SECRET1"`, "not a RouterOS version"},
		{"unknown package", `"routeros"` + "\n", `"antons-branding"` + "\n", "not allowed"},
		{"no package", `[
    "routeros"
  ]`, `[]`, "packages is empty"},
		{"interface name as menu", `"/interface/wifi"`, `"/interface/wifi/antons-wifi"`, "not allowed"},
		{"menu outside the roots", `"/interface/wifi"`, `"/ip/address"`, "not allowed"},
		{"property name", `"mtu"`, `"mtu-of-antons-router"`, "not allowed"},
		{"read-only name", `"running"`, `"192.168.88.1"`, "not allowed"},
		{"error text as reason", `"http-500"`, `"no such item: ether1-antons-uplink"`, "not a known code"},
		{"error text for the read-only names", `"http-400"`, `"192.168.88.1"`, "known code"},
		{"unknown status", `"command"`, `"antons-status"`, "unknown"},
		{"properties of an absent menu", `"status": "absent"`, `"status": "absent",
      "withheld": 1`, "allows no other field"},
		{"menus below an absent menu", `"status": "absent"`, `"status": "absent",
      "withheld_menus": 1`, "allows no other field"},
		{"properties of an unobserved menu", `"reason": "http-500"`, `"reason": "http-500",
      "writable": [
        "name"
      ]`, "cannot list properties"},
		{"reason of an observed menu", `"status": "observed",
      "writable": [
        "mtu"`, `"status": "observed",
      "reason": "empty",
      "writable": [
        "mtu"`, "has no reason"},
		{"unsorted names", `"mtu",
        "name"`, `"name",
        "mtu"`, "out of order"},
		{"value instead of a name", `"mtu",`, `{"mtu": "1500"},`, "cannot unmarshal"},
		{"unknown field", `"format": 1,`, `"format": 1,
  "serial-number": "HCQ08SECRET1",`, "unknown field"},
		{"repeated field hides a value", `"format": 1,`, `"format": 1,
  "board": "HCQ08SECRET1",`, "not in the form"},
		{"text after the fixture", "  }\n}\n", "  }\n}\nHCQ08SECRET1\n", "not in the form"},
		{"other format", `"format": 1,`, `"format": 2,`, "format 2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := strings.Replace(string(raw), tc.old, tc.new, 1)
			if changed == string(raw) {
				t.Fatalf("%q is not in %s", tc.old, syntheticFixture)
			}
			if _, err := ParseFixture([]byte(changed), allow); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestCompareFixture(t *testing.T) {
	f := mustParse(t, readSynthetic(t))
	cmps, err := CompareFixture(f, providerHardwareGroups())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, resource, attr, class string }{
		{"property the board has", "routeros_interface_ethernet", "mtu", ClassCovered},
		{"writable property the board lacks, next to a withheld submenu", "routeros_interface_ethernet", "poe_out", ClassUnsupported},
		{"read-only property the board lacks", "routeros_interface_ethernet", "loop_protect_status", ClassUnsupported},
		{"property the provider lacks", "routeros_interface_ethernet_switch", "psu1_max_power", ClassMissing},
		{"property only the other resource on the menu has", "routeros_interface_ethernet_switch_crs", "mirror_egress_target", ClassMissing},
		{"menu with withheld names", "routeros_interface_ethernet_switch_port", "vlan_header", ClassSchemaOnly},
		{"read-only names not observed", "routeros_interface_ethernet_switch_rule", "packets", ClassSchemaOnly},
		{"writable property next to unobserved read-only names", "routeros_interface_ethernet_switch_rule", "switch", ClassUnsupported},
		{"unobserved menu", "routeros_interface_ethernet_poe", "poe_out", ""},
		{"absent menu", "routeros_wifi", "mtu", ""},
	} {
		if got := classOf(cmps, tc.resource, tc.attr); got != tc.class {
			t.Errorf("%s: %s.%s is %q, want %q", tc.name, tc.resource, tc.attr, got, tc.class)
		}
	}
	// place-before positions a rule and is no property: neither missing nor unsupported.
	for _, c := range cmps {
		for _, row := range c.Fields {
			if row.Field == "place-before" && (row.Class == ClassMissing || row.Class == ClassUnsupported) {
				t.Errorf("%s: %s", c.Path, row)
			}
		}
	}

	reasons := map[string]string{
		"/interface/ethernet/poe":                        "not observed: http-500",
		"/interface/wifi":                                "menu absent",
		"/interface/wifi/configuration":                  "not observed: not in this fixture",
		"/interface/ethernet/switch/rule/reset-counters": "a command",
	}
	for _, c := range cmps {
		want, ok := reasons[c.Path]
		if !ok {
			continue
		}
		delete(reasons, c.Path)
		if !strings.HasPrefix(c.Skipped, want) || c.Failed != strings.HasPrefix(want, "not observed") {
			t.Errorf("%s: skipped = %q, failed = %t; want %q", c.Path, c.Skipped, c.Failed, want)
		}
	}
	if len(reasons) != 0 {
		t.Errorf("menus without a comparison: %v", reasons)
	}
}

func TestRunFixture(t *testing.T) {
	clearConnEnv(t) // the comparison is offline: it must not even look for a device
	dir := t.TempDir()
	md, js := filepath.Join(dir, "report.md"), filepath.Join(dir, "report.json")
	if code, err := runFixture(syntheticFixture, "", "", md, js, false, false); code != 0 || err != nil {
		t.Fatalf("code = %d, err = %v; an unobserved menu in a fixture is not a failure", code, err)
	}
	if code, err := runFixture(syntheticFixture, "", "", "", "", false, true); code != 2 || err != nil {
		t.Errorf("-fail-on-missing: code = %d, err = %v; want 2", code, err)
	}
	if code, err := runFixture(syntheticFixture, "", "/ip/service", "", "", false, false); code != 1 || err == nil {
		t.Errorf("a menu fixtures do not cover: code = %d, err = %v; want 1", code, err)
	}

	raw, err := os.ReadFile(js)
	if err != nil {
		t.Fatal(err)
	}
	report := &Report{}
	if err := json.Unmarshal(raw, report); err != nil {
		t.Fatal(err)
	}
	if report.Fixture == nil || !report.Fixture.Synthetic || report.RouterOS != "7.25.3" || report.Summary.Unsupported == 0 || report.Summary.Failed == 0 {
		t.Errorf("report = %+v %+v", report.Fixture, report.Summary)
	}
	if want := []string{"/interface/ethernet/poe/settings"}; !slices.Equal(report.Fixture.MenusWithoutResource, want) {
		t.Errorf("menus without a resource = %q, want %q", report.Fixture.MenusWithoutResource, want)
	}
	text, err := os.ReadFile(md)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"synthetic test data, not a real device", "| `poe-out` | `poe_out` | unsupported |", "not observed: http-500", "menu absent: "} {
		if !strings.Contains(string(text), want) {
			t.Errorf("the Markdown report lacks %q", want)
		}
	}
}

// fixtureProblems compares every fixture of a directory with the provider and returns what a person
// has to act on. A property counts as missing when no resource on its menu has it.
func fixtureProblems(t *testing.T, dir string) (fixtures int, problems []string) {
	t.Helper()
	known := map[string]bool{} // line -> used
	list, err := os.ReadFile(filepath.Join(dir, "known-missing.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(list), "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			known[line] = false
		}
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	groups, allow := providerHardwareGroups(), testAllowlist(t)
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		f, err := ParseFixture(raw, allow)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", file, err))
			continue
		}
		if f.Synthetic {
			problems = append(problems, file+": synthetic data is not a capture")
		}
		cmps, err := CompareFixture(f, groups)
		if err != nil {
			t.Fatal(err)
		}
		schemas, missing := map[string]int{}, map[string]int{}
		for _, c := range cmps {
			schemas[c.Path]++
			for _, row := range c.Fields {
				if row.Class == ClassMissing {
					missing[c.Path+" "+row.Field]++
				}
			}
		}
		for _, line := range sortedKeys(missing) {
			if menu, _, _ := strings.Cut(line, " "); missing[line] < schemas[menu] {
				continue
			}
			if _, ok := known[line]; ok {
				known[line] = true
				continue
			}
			problems = append(problems, fmt.Sprintf("%s: the provider lacks a property of this board: %s", file, line))
		}
	}
	for line, used := range known {
		if !used {
			problems = append(problems, "known-missing.txt: no fixture needs this line any more: "+line)
		}
	}
	sort.Strings(problems)
	return len(files), problems
}

// CI runs this for every committed capture. fixtures/README.md says how to add one.
func TestCommittedFixtures(t *testing.T) {
	n, problems := fixtureProblems(t, "fixtures")
	for _, p := range problems {
		t.Error(p)
	}
	t.Logf("%d fixtures compared", n)
	files, err := filepath.Glob(filepath.Join("fixtures", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), `"board": "CHR"`) {
			t.Errorf("%s: CHR is a virtual machine, not hardware; CI captures it on every full run", file)
		}
	}
}

// The check above passes with an empty directory, so prove here that it can fail.
func TestFixtureProblems(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	real := strings.Replace(string(readSynthetic(t)), `"synthetic": true,
  "board": "synthetic"`, `"board": "CHR"`, 1)
	// Two resources share the switch menu. Neither has this property; mirror-egress-target, which only
	// one of them has, is no problem.
	const missing = "/interface/ethernet/switch psu1-max-power"
	write("board.json", real)
	write("known-missing.txt", "")
	if n, got := fixtureProblems(t, dir); n != 1 || len(got) != 1 || !strings.HasSuffix(got[0], missing) {
		t.Errorf("a new missing property: %d fixtures, %q", n, got)
	}
	write("known-missing.txt", "# reviewed\n"+missing+"\n")
	if _, got := fixtureProblems(t, dir); len(got) != 0 {
		t.Errorf("a reviewed missing property: %q", got)
	}
	write("known-missing.txt", missing+"\n/interface/ethernet mtu\n")
	if _, got := fixtureProblems(t, dir); len(got) != 1 || !strings.HasSuffix(got[0], "any more: /interface/ethernet mtu") {
		t.Errorf("an outdated line: %q", got)
	}
	write("known-missing.txt", missing+"\n")
	write("board.json", string(readSynthetic(t)))
	if _, got := fixtureProblems(t, dir); len(got) != 1 || !strings.Contains(got[0], "synthetic") {
		t.Errorf("synthetic data among the captures: %q", got)
	}
	write("board.json", strings.Replace(real, "CHR", "antons-router", 1))
	if _, got := fixtureProblems(t, dir); len(got) != 2 { // the fixture, and the line it no longer needs
		t.Errorf("an unsanitized file: %q", got)
	}
}
