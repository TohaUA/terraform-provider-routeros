package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"path"
	"slices"
	"sort"
	"strings"
	"time"
)

// inspectError is the reason a console request gave no usable answer. It goes into the fixture, so it
// is one of the codes reasonPattern allows and never text from the device.
type inspectError string

func (e inspectError) Error() string { return string(e) }

// consoleRow is a row of /console/inspect, reduced to the fields that carry names.
type consoleRow struct {
	Type       string `json:"type"`
	Name       string `json:"name"`       // request=child
	NodeType   string `json:"node-type"`  // request=child: path, dir, cmd or arg
	Completion string `json:"completion"` // request=completion
	Show       any    `json:"show"`       // request=completion: documented as a string
}

// inspect asks the console about a node of the command tree. The command describes the console and
// does not change the configuration:
// https://manual.mikrotik.com/docs/developer-guides/scripting/console-inspect/
func (c *Client) inspect(request, node string) ([]consoleRow, error) {
	payload, err := json.Marshal(map[string]string{
		"request": request,
		"path":    strings.ReplaceAll(strings.Trim(node, "/"), "/", ","),
	})
	if err != nil {
		return nil, err
	}
	status, body, err := c.send(http.MethodPost, "/console/inspect", payload)
	var netErr net.Error
	switch {
	case errors.As(err, &netErr) && netErr.Timeout():
		return nil, inspectError("timeout")
	case err != nil:
		return nil, inspectError("transport")
	case status != http.StatusOK:
		return nil, inspectError(fmt.Sprintf("http-%03d", status))
	}
	var rows []consoleRow
	if json.Unmarshal(body, &rows) != nil {
		return nil, inspectError("malformed")
	}
	return rows, nil
}

// capturer walks the hardware menus of one device.
type capturer struct {
	inspect  func(request, node string) ([]consoleRow, error)
	allow    *allowlist
	menus    map[string]*FixtureMenu
	children map[string]map[string]string // node types by name, for every menu that was listed
	withheld []string                     // for the operator's screen only
}

// list returns the children of a node: name to node type.
func (c *capturer) list(node string) (map[string]string, error) {
	rows, err := c.inspect("child", node)
	if err != nil {
		return nil, err
	}
	// The node itself always comes back as a "self" row. Without it the answer describes nothing, and
	// must not be read as "this node has no children".
	if !slices.ContainsFunc(rows, func(r consoleRow) bool { return r.Type == "self" }) {
		return nil, inspectError("empty")
	}
	out := make(map[string]string)
	for _, r := range rows {
		if r.Type == "child" {
			out[r.Name] = r.NodeType
		}
	}
	return out, nil
}

func isMenuNode(nodeType string) bool { return nodeType == "dir" || nodeType == "path" }

// walk records every menu below the fixture roots, and a state for each of wanted, the provider's
// menus, even when the device does not have it.
func (c *capturer) walk(wanted []string) {
	parent := path.Dir(fixtureRoots[0])
	children, err := c.list(parent)
	for _, root := range fixtureRoots {
		switch {
		case err != nil:
			c.menus[root] = unobserved(err)
		case !isMenuNode(children[path.Base(root)]):
			c.menus[root] = &FixtureMenu{Status: StatusAbsent}
		default:
			c.menu(root)
		}
	}
	for _, p := range wanted {
		if c.menus[p] == nil {
			c.menus[p] = c.unvisited(p)
		}
	}
}

func unobserved(err error) *FixtureMenu {
	return &FixtureMenu{Status: StatusUnobserved, Reason: err.Error()}
}

// unvisited explains why the walk did not reach a menu, from its nearest recorded ancestor.
func (c *capturer) unvisited(p string) *FixtureMenu {
	ancestor, below := path.Dir(p), path.Base(p)
	for c.menus[ancestor] == nil {
		ancestor, below = path.Dir(ancestor), path.Base(ancestor)
	}
	children, listed := c.children[ancestor]
	switch {
	case c.menus[ancestor].Status == StatusAbsent:
		return &FixtureMenu{Status: StatusAbsent}
	case !listed:
		return unobserved(inspectError("parent"))
	case children[below] == "cmd":
		return &FixtureMenu{Status: StatusCommand}
	}
	return &FixtureMenu{Status: StatusAbsent}
}

// menu records one menu and everything below it.
func (c *capturer) menu(p string) {
	children, err := c.list(p)
	if err != nil {
		c.menus[p] = unobserved(err)
		return
	}
	c.children[p] = children
	c.menus[p] = c.properties(p, children)
	for _, name := range sortedKeys(children) {
		if !isMenuNode(children[name]) {
			continue
		}
		sub := p + "/" + name
		if !inSet(c.allow.menus, sub) {
			c.withhold(c.menus[p], &c.menus[p].WithheldMenus, "menu "+sub)
			continue
		}
		c.menu(sub)
	}
}

// properties lists what add, set and get know in a menu. If the arguments cannot be read, the whole
// menu is unobserved: half a list would turn the missing half into "unsupported".
func (c *capturer) properties(p string, children map[string]string) *FixtureMenu {
	m := &FixtureMenu{Status: StatusObserved}
	writable, readOnly := map[string]struct{}{}, map[string]struct{}{}
	for _, cmd := range []string{"add", "set"} {
		if children[cmd] != "cmd" {
			continue
		}
		args, err := c.list(p + "/" + cmd)
		if err != nil {
			return unobserved(err)
		}
		for name, nodeType := range args {
			if nodeType == "arg" && !inSet(inspectMetaArgs, name) {
				writable[name] = struct{}{}
			}
		}
	}
	names, err := c.readable(p, children)
	if err != nil {
		m.ReadOnlyUnobserved = err.Error()
	}
	for _, name := range names {
		// "about" is the console's note on an item. REST returns it as ".about", which the provider ignores.
		if name != "about" && !inSet(writable, name) {
			readOnly[name] = struct{}{}
		}
	}
	m.Writable = c.allowed(m, p, writable)
	m.ReadOnly = c.allowed(m, p, readOnly)
	return m
}

// readable returns the property names of a menu, writable or not. They are the candidates for the
// value-name argument of get, so no item and no value is read. Other arguments must not be asked for:
// their candidates can be the names of the device's own items.
func (c *capturer) readable(p string, children map[string]string) ([]string, error) {
	if children["get"] != "cmd" {
		if children["print"] == "cmd" {
			return nil, inspectError("no-get")
		}
		return nil, nil // a menu without items
	}
	rows, err := c.inspect("completion", p+"/get/value-name")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, r := range rows {
		if show := fmt.Sprint(r.Show); r.Type == "completion" && show != "false" && show != "no" {
			names = append(names, r.Completion)
		}
	}
	if len(names) == 0 {
		return nil, inspectError("empty")
	}
	return names, nil
}

// allowed returns the names the sanitizer lets through and counts the others.
func (c *capturer) allowed(m *FixtureMenu, p string, names map[string]struct{}) []string {
	var out []string
	for _, name := range sortedKeys(names) {
		if inSet(c.allow.properties, name) {
			out = append(out, name)
		} else {
			c.withhold(m, &m.Withheld, "property "+p+" "+name)
		}
	}
	return out
}

func (c *capturer) withhold(m *FixtureMenu, count *int, what string) {
	if m.Status == StatusObserved {
		*count++
	}
	c.withheld = append(c.withheld, what)
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// installedPackages splits the packages of a device into the allowed names and the others. Packages
// that are disabled or only available for download add no menus and are left out.
func installedPackages(items []map[string]string) (allowed, withheld []string) {
	for _, it := range items {
		switch {
		case it["available"] == "true" || it["disabled"] == "true":
		case inSet(allowedPackages, it["name"]):
			allowed = append(allowed, it["name"])
		default:
			withheld = append(withheld, "package "+it["name"])
		}
	}
	sort.Strings(allowed)
	return slices.Compact(allowed), withheld
}

// Capture reads the hardware menus of a device. It asks for the model, the version, the package list
// and the console's own command tree, never for the items of a menu. withheld lists the names that
// were left out; they are for the operator and must not be stored.
func Capture(client *Client, groups []*MenuGroup, allow *allowlist) (f *Fixture, withheld []string, err error) {
	resource, err := client.Get("/system/resource")
	if err != nil {
		return nil, nil, fmt.Errorf("reading /system/resource: %w", err)
	}
	packages, err := client.Get("/system/package")
	if err != nil {
		return nil, nil, fmt.Errorf("reading /system/package: %w", err)
	}
	if len(resource) != 1 {
		return nil, nil, fmt.Errorf("/system/resource returned %d items, want 1", len(resource))
	}
	f = &Fixture{Format: fixtureFormat, Board: resource[0]["board-name"], RouterOS: strings.TrimSpace(resource[0]["version"])}
	if strings.HasPrefix(f.Board, "CHR ") {
		f.Board = "CHR" // the rest names the hypervisor
	}
	if err := allow.checkBoard(f.Board); err != nil {
		return nil, nil, err
	}
	f.Packages, withheld = installedPackages(packages)
	f.WithheldPackages = len(withheld)

	c := &capturer{inspect: client.inspect, allow: allow, menus: map[string]*FixtureMenu{}, children: map[string]map[string]string{}}
	var wanted []string
	for _, g := range groups {
		wanted = append(wanted, g.Path)
	}
	c.walk(wanted)
	f.Menus = c.menus
	withheld = append(withheld, c.withheld...)

	// Every RouterOS device has Ethernet settings, so this menu shows whether the answers can be used.
	switch ethernet := f.Menus["/interface/ethernet"]; {
	case ethernet.Status != StatusObserved:
		return nil, nil, fmt.Errorf("/interface/ethernet is %s %s; the device's command tree cannot be read", ethernet.Status, ethernet.Reason)
	case len(ethernet.Writable) == 0:
		return nil, nil, errors.New("/interface/ethernet shows no writable property; the user may not see the commands that write")
	}
	return f, withheld, nil
}

// runCapture writes the fixture of the device in the ROS_* environment to dest.
func runCapture(dest string, timeout time.Duration) (int, error) {
	client, err := NewClientFromEnv(timeout)
	if err != nil {
		return 1, err
	}
	groups := providerHardwareGroups()
	allow, err := newAllowlist(groups)
	if err != nil {
		return 1, err
	}
	f, withheld, err := Capture(client, groups, allow)
	if err != nil {
		return 1, err
	}
	raw, err := f.encode()
	if err != nil {
		return 1, err
	}
	// The same check CI runs on the committed file. It must pass before anything is written.
	if _, err := ParseFixture(raw, allow); err != nil {
		return 1, fmt.Errorf("nothing was written: %w", err)
	}
	if err := writeTo(dest, func(w io.Writer) error { _, err := w.Write(raw); return err }); err != nil {
		return 1, err
	}

	log.Printf("%s, RouterOS %s, packages: %s", f.Board, f.RouterOS, strings.Join(f.Packages, ", "))
	var missed []string
	for _, p := range sortedKeys(f.Menus) {
		m := f.Menus[p]
		if parent := f.Menus[path.Dir(p)]; m.Status == StatusAbsent && parent != nil && parent.Status == StatusAbsent {
			continue // said by the parent's line
		}
		detail := ""
		switch {
		case m.Status == StatusUnobserved:
			detail = " (" + m.Reason + ")"
			missed = append(missed, p+detail)
		case m.Status == StatusObserved && m.ReadOnlyUnobserved != "":
			detail = fmt.Sprintf(": %d writable, read-only names not observed (%s)", len(m.Writable), m.ReadOnlyUnobserved)
			missed = append(missed, p+" (read-only names, "+m.ReadOnlyUnobserved+")")
		case m.Status == StatusObserved:
			detail = fmt.Sprintf(": %d writable, %d read-only", len(m.Writable), len(m.ReadOnly))
		}
		log.Printf("%-10s %s%s", m.Status, p, detail)
	}
	for _, what := range withheld {
		log.Printf("withheld   %q is not in allowed-names.txt or allowedPackages (shown here only)", what)
	}
	if len(missed) > 0 {
		return 1, fmt.Errorf("the fixture is written, but %d menus were not fully observed: %s", len(missed), strings.Join(missed, "; "))
	}
	return 0, nil
}
