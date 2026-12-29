package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/terraform-routeros/terraform-provider-routeros/routeros"
)

// fixtureFormat changes when an older fixture can no longer be read the same way.
const fixtureFormat = 1

// fixtureRoots are the menu trees a fixture covers: Ethernet (with PoE and the switch chip below it)
// and both Wi-Fi drivers. CHR has no PoE, no switch chip and no radios.
var fixtureRoots = []string{"/interface/ethernet", "/interface/wifi", "/interface/wireless"}

// Menu states in a fixture. Only StatusObserved supports a statement about a property.
const (
	StatusObserved   = "observed"   // the console listed the menu and its properties
	StatusAbsent     = "absent"     // the parent menu was listed and does not have this one
	StatusCommand    = "command"    // the path is a command on this board; its arguments are not recorded
	StatusUnobserved = "unobserved" // the menu could not be read; nothing is known about it
)

// syntheticBoard keeps made-up test data from being taken for a real device.
const syntheticBoard = "synthetic"

// Fixture is the hardware-dependent part of one board's console tree: names, never values.
type Fixture struct {
	Format           int                     `json:"format"`
	Synthetic        bool                    `json:"synthetic,omitempty"` // made-up test data, not a capture; board is syntheticBoard
	Board            string                  `json:"board"`
	RouterOS         string                  `json:"routeros"` // as the device prints it: "7.25.3 (stable)"
	Packages         []string                `json:"packages"` // installed and enabled
	WithheldPackages int                     `json:"withheld_packages,omitempty"`
	Menus            map[string]*FixtureMenu `json:"menus"`
}

// FixtureMenu is one menu of a fixture.
type FixtureMenu struct {
	Status             string   `json:"status"`                         // one of the Status* constants
	Reason             string   `json:"reason,omitempty"`               // why the menu is unobserved, see reasonPattern
	Writable           []string `json:"writable,omitempty"`             // arguments of add and set
	ReadOnly           []string `json:"read_only,omitempty"`            // properties that get knows and add/set do not
	ReadOnlyUnobserved string   `json:"read_only_unobserved,omitempty"` // why read_only is unknown
	Withheld           int      `json:"withheld,omitempty"`             // properties the sanitizer left out
	WithheldMenus      int      `json:"withheld_menus,omitempty"`       // menus below this one that it left out
}

// ---------------------------------------------------------------------------------------------
// Sanitizer. Everything is refused unless one of the rules below allows it.

var (
	routerOSPattern = regexp.MustCompile(`^\d{1,2}\.\d{1,3}(\.\d{1,3})?((alpha|beta|rc)\d{1,2})?( \((stable|long-term|testing|development)\))?$`)
	// Fixed words only: an error text of the device could quote anything.
	reasonPattern = regexp.MustCompile(`^(http-\d{3}|timeout|transport|malformed|empty|parent|no-get)$`)
)

// allowedPackages are the packages named in
// https://manual.mikrotik.com/docs/getting-started/installation-and-upgrade/packages/
var allowedPackages = nameSet("routeros", "calea", "cmr", "container", "dude", "extra-nic", "gps", "hotspot", "iot",
	"iot-bt-extra", "netinstall", "openflow", "rose-storage", "switch-marvell", "tr069-client", "ups", "user-manager",
	"wifi-halow-mm", "wifi-mediatek", "wifi-qcom", "wifi-qcom-ac", "wifi-qcom-be", "wireless", "zerotier")

//go:embed allowed-names.txt
var allowedNames string

// allowlist holds every board, menu path and property name that may be written to a fixture.
type allowlist struct {
	boards, menus, properties map[string]struct{}
}

// newAllowlist joins the reviewed names in allowed-names.txt with the names the provider itself uses
// in the given menus. So a withheld name is never one the provider knows.
func newAllowlist(groups []*MenuGroup) (*allowlist, error) {
	a := &allowlist{boards: nameSet(), menus: nameSet(), properties: nameSet()}
	// A menu is allowed together with the menus above it. Otherwise the capture would not get to it, and
	// would record a menu the board has as absent.
	addMenu := func(menu string) {
		for ; isHardwareMenu(menu); menu = path.Dir(menu) {
			a.menus[menu] = struct{}{}
		}
	}
	for _, line := range strings.Split(allowedNames, "\n") {
		switch line = strings.TrimSpace(line); {
		case line == "" || strings.HasPrefix(line, "#"):
		case strings.HasPrefix(line, "/"):
			addMenu(line)
		case strings.HasPrefix(line, "board "):
			a.boards[strings.TrimPrefix(line, "board ")] = struct{}{}
		default:
			a.properties[line] = struct{}{}
		}
	}
	comparer := NewComparer("", nil, nil)
	for _, g := range groups {
		addMenu(g.Path)
		for _, r := range g.Resources {
			m, err := comparer.newMenuContext(g.Path, r)
			if err != nil {
				return nil, err
			}
			for _, attr := range r.Attrs {
				a.properties[m.expectedField(attr)] = struct{}{}
			}
			for name := range m.skip {
				a.properties[routeros.SnakeToKebab(name)] = struct{}{}
			}
		}
	}
	return a, nil
}

func (a *allowlist) checkBoard(board string) error {
	if inSet(a.boards, board) {
		return nil
	}
	return fmt.Errorf("board %[1]q is not in allowed-names.txt; if this is the product name and not a name you gave the device, add the line \"board %[1]s\" there and capture again", board)
}

// check returns an error for the first thing in the fixture that no rule allows. The message names
// the place; it repeats the text only because the reader already has the file.
func (a *allowlist) check(f *Fixture) error {
	if f.Format != fixtureFormat {
		return fmt.Errorf("format %d, want %d", f.Format, fixtureFormat)
	}
	if f.Synthetic {
		if f.Board != syntheticBoard {
			return fmt.Errorf("synthetic data must name its board %q", syntheticBoard)
		}
	} else if err := a.checkBoard(f.Board); err != nil {
		return err
	}
	if !routerOSPattern.MatchString(f.RouterOS) {
		return fmt.Errorf("routeros %q is not a RouterOS version", f.RouterOS)
	}
	if err := checkNames(f.Packages, allowedPackages); err != nil {
		return fmt.Errorf("packages: %w", err)
	}
	if len(f.Packages) == 0 || f.WithheldPackages < 0 {
		return errors.New("packages is empty or withheld_packages is negative")
	}
	if len(f.Menus) == 0 {
		return errors.New("no menus")
	}
	for path, m := range f.Menus {
		if !inSet(a.menus, path) || !isHardwareMenu(path) {
			return fmt.Errorf("menu %q is not allowed", path)
		}
		if err := a.checkMenu(m); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	return nil
}

func (a *allowlist) checkMenu(m *FixtureMenu) error {
	if m == nil {
		return errors.New("null menu")
	}
	known := len(m.Writable) + len(m.ReadOnly) + len(m.ReadOnlyUnobserved) + m.Withheld + m.WithheldMenus
	switch m.Status {
	case StatusObserved:
		if m.Reason != "" {
			return errors.New("an observed menu has no reason")
		}
	case StatusAbsent, StatusCommand:
		if m.Reason != "" || known != 0 {
			return fmt.Errorf("status %s allows no other field", m.Status)
		}
	case StatusUnobserved:
		if !reasonPattern.MatchString(m.Reason) {
			return fmt.Errorf("reason %q is not a known code", m.Reason)
		}
		if known != 0 {
			return errors.New("an unobserved menu cannot list properties")
		}
	default:
		return fmt.Errorf("status %q is unknown", m.Status)
	}
	if m.Withheld < 0 || m.WithheldMenus < 0 {
		return errors.New("withheld or withheld_menus is negative")
	}
	if m.ReadOnlyUnobserved != "" && (!reasonPattern.MatchString(m.ReadOnlyUnobserved) || len(m.ReadOnly) != 0) {
		return errors.New("read_only_unobserved must be a known code and excludes read_only")
	}
	if err := checkNames(m.Writable, a.properties); err != nil {
		return fmt.Errorf("writable: %w", err)
	}
	if err := checkNames(m.ReadOnly, a.properties); err != nil {
		return fmt.Errorf("read_only: %w", err)
	}
	return nil
}

func checkNames(names []string, allowed map[string]struct{}) error {
	for i, n := range names {
		if !inSet(allowed, n) {
			return fmt.Errorf("%q is not allowed", n)
		}
		if i > 0 && names[i-1] >= n {
			return fmt.Errorf("%q is out of order or repeated", n)
		}
	}
	return nil
}

func nameSet(names ...string) map[string]struct{} {
	out := make(map[string]struct{}, len(names))
	for _, n := range names {
		out[n] = struct{}{}
	}
	return out
}

// ---------------------------------------------------------------------------------------------
// Files.

// encode is the only way a fixture is written. Its form is fixed, see ParseFixture.
func (f *Fixture) encode() ([]byte, error) {
	raw, err := json.MarshalIndent(f, "", "  ")
	return append(raw, '\n'), err
}

// ParseFixture reads a fixture and refuses anything the sanitizer would not have written. The bytes
// must match what encode produces, so a repeated key or an unknown field cannot hide a value.
func ParseFixture(raw []byte, allow *allowlist) (*Fixture, error) {
	raw = bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n")) // .gitattributes checks files out with native line ends
	f := &Fixture{}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(f); err != nil {
		return nil, fmt.Errorf("fixture: %w", err)
	}
	if err := allow.check(f); err != nil {
		return nil, fmt.Errorf("fixture: %w", err)
	}
	canonical, err := f.encode()
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(raw, canonical) {
		return nil, errors.New("fixture: the file is not in the form the capture command writes; capture it again instead of editing it")
	}
	return f, nil
}

// ---------------------------------------------------------------------------------------------
// Offline comparison.

// isHardwareMenu reports whether a menu is one of the fixture roots or below one.
func isHardwareMenu(path string) bool {
	return slices.ContainsFunc(fixtureRoots, func(root string) bool {
		return path == root || strings.HasPrefix(path, root+"/")
	})
}

// hardwareGroups keeps the menus a fixture can say something about.
func hardwareGroups(groups []*MenuGroup) []*MenuGroup {
	return slices.DeleteFunc(slices.Clone(groups), func(g *MenuGroup) bool { return !isHardwareMenu(g.Path) })
}

// inspect gives the comparer the writable names of the observed menus.
func (f *Fixture) inspect() *Inspect {
	menus := make(map[string]map[string]struct{})
	for path, m := range f.Menus {
		if m.Status == StatusObserved {
			menus[path] = nameSet(m.Writable...)
		}
	}
	return &Inspect{menus: menus}
}

// item renders the property names as one device item without values.
func (m *FixtureMenu) item() map[string]string {
	item := make(map[string]string)
	for _, names := range [][]string{m.Writable, m.ReadOnly} {
		for _, n := range names {
			if !inSet(inspectPositionalArgs, n) {
				item[n] = ""
			}
		}
	}
	return item
}

// CompareFixture compares the provider with a fixture through the same Comparer a live run uses. A
// provider attribute is "unsupported" only when the menu was observed and nothing was left out of it.
func CompareFixture(f *Fixture, groups []*MenuGroup) ([]*Comparison, error) {
	version, err := ParseVersion(f.RouterOS)
	if err != nil {
		return nil, err
	}
	comparer := NewComparer(version, f.inspect(), nil)
	var out []*Comparison
	for _, g := range groups {
		m := f.Menus[g.Path]
		switch {
		case m == nil:
			out = append(out, unobservedComparisons(g, "not in this fixture, capture the board again")...)
			continue
		case m.Status == StatusAbsent:
			out = append(out, SkippedComparisons(g, "menu absent: this board does not have it with the listed packages")...)
			continue
		case m.Status == StatusCommand:
			out = append(out, SkippedComparisons(g, "a command, not a menu: its arguments are not recorded")...)
			continue
		case m.Status == StatusUnobserved:
			out = append(out, unobservedComparisons(g, m.Reason)...)
			continue
		}
		cmps, err := comparer.Compare(g, []map[string]string{m.item()})
		if err != nil {
			return nil, fmt.Errorf("%s: %w", g.Path, err)
		}
		for _, c := range cmps {
			c.Rows = 0 // the item is made from names, the device's items are not recorded
			m.markUnsupported(c)
		}
		out = append(out, cmps...)
	}
	return out, nil
}

// markUnsupported turns the advisory schema-only rows into a statement about the board where the
// fixture supports one, and says why where it does not.
func (m *FixtureMenu) markUnsupported(c *Comparison) {
	for i := range c.Fields {
		row := &c.Fields[i]
		if row.Class != ClassSchemaOnly || row.Writable == "yes" { // positional arguments are writable
			continue
		}
		switch {
		case m.Withheld > 0:
			row.Note = "unknown: the sanitizer withheld properties of this menu"
		case m.ReadOnlyUnobserved != "" && row.Note == noteComputedOnly:
			row.Note = "unknown: the read-only names were not observed (" + m.ReadOnlyUnobserved + ")"
		default:
			row.Class = ClassUnsupported
			row.Note = "this board does not have the property"
		}
	}
}

// unobservedComparisons records a menu the fixture knows nothing about. It is never "unsupported".
func unobservedComparisons(g *MenuGroup, reason string) []*Comparison {
	out := SkippedComparisons(g, "not observed: "+reason)
	for _, c := range out {
		c.Failed = true
	}
	return out
}

// menusWithoutResource lists the observed menus with writable properties that no resource manages.
func (f *Fixture) menusWithoutResource(groups []*MenuGroup) []string {
	managed := make(map[string]struct{}, len(groups))
	for _, g := range groups {
		managed[g.Path] = struct{}{}
	}
	var out []string
	for path, m := range f.Menus {
		if len(m.Writable) > 0 && !inSet(managed, path) {
			out = append(out, path)
		}
	}
	sort.Strings(out)
	return out
}

// runFixture is the offline counterpart of run: the device side comes from a fixture file.
func runFixture(fixtureFile, schemaFile, resources, mdOut, jsonOut string, all, failOnDrift bool) (int, error) {
	report := newReport(all)
	groups, err := selectMenus(report, schemaFile, resources)
	if err != nil {
		return 1, err
	}
	if groups = hardwareGroups(groups); len(groups) == 0 {
		return 1, fmt.Errorf("a fixture covers only %s and the menus below them", strings.Join(fixtureRoots, ", "))
	}
	report.NoMenu = nil // about the whole provider, not about this board
	raw, err := os.ReadFile(fixtureFile)
	if err != nil {
		return 1, err
	}
	every := providerHardwareGroups()
	allow, err := newAllowlist(every)
	if err != nil {
		return 1, err
	}
	f, err := ParseFixture(raw, allow)
	if err != nil {
		return 1, fmt.Errorf("%s: %w", fixtureFile, err)
	}
	if report.Menus, err = CompareFixture(f, groups); err != nil {
		return 1, err
	}
	report.Device, report.RouterOSBuild = f.Board, f.RouterOS
	if report.RouterOS, err = ParseVersion(f.RouterOS); err != nil {
		return 1, err
	}
	report.Fixture = &FixtureSource{
		File:                 filepath.ToSlash(fixtureFile),
		Synthetic:            f.Synthetic,
		Packages:             f.Packages,
		MenusWithoutResource: f.menusWithoutResource(every),
	}
	report.InspectSource = "the fixture"
	return finish(report, mdOut, jsonOut, failOnDrift)
}

// providerHardwareGroups returns the provider's menus that fixtures cover.
func providerHardwareGroups() []*MenuGroup {
	groups, _ := GroupByMenu(ProviderResources(routeros.Provider()))
	return hardwareGroups(groups)
}
