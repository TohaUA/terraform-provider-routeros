// schema-drift compares the provider's resource schemas with what a live RouterOS device
// returns for each menu and reports the fields that exist on one side only.
//
// Run from the repository root:
//
//	ROS_HOSTURL=https://router ROS_USERNAME=admin ROS_PASSWORD=... go run ./tools/schema-drift -md report.md -json report.json
//
// With -capture it writes a schema-only fixture of the device's hardware menus instead, and with
// -fixture it compares the provider with such a file without a device.
//
// See tools/schema-drift/README.md for the full recipe.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"runtime/debug"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/terraform-routeros/terraform-provider-routeros/routeros"
)

func main() {
	var (
		schemaFile   = flag.String("schema", "", "provider schema JSON from `terraform providers schema -json` (default: the schemas compiled into this tool)")
		inspectFile  = flag.String("inspect", "", "restraml inspect.json[.gz] for the device's RouterOS version; marks fields writable/read-only")
		resources    = flag.String("resources", "", "comma-separated resource names and/or menu paths to compare (default: all)")
		statusFields = flag.String("status-fields", "", "comma-separated extra device fields to treat as read-only")
		mdOut        = flag.String("md", "-", "write the Markdown report to this file ('-' = stdout, '' = none)")
		jsonOut      = flag.String("json", "", "write the JSON report to this file ('-' = stdout)")
		all          = flag.Bool("all", false, "include covered fields in the Markdown tables")
		failOnDrift  = flag.Bool("fail-on-missing", false, "exit 2 when any field is classified as missing")
		timeout      = flag.Duration("timeout", 60*time.Second, "HTTP timeout per request")
		concurrency  = flag.Int("concurrency", 4, "parallel GET requests")
		captureFile  = flag.String("capture", "", "write a schema-only fixture of the device's Ethernet, PoE, switch and Wi-Fi menus to this file ('-' = stdout) and exit")
		fixtureFile  = flag.String("fixture", "", "compare with this fixture instead of a live device")
	)
	flag.Parse()
	log.SetFlags(0)
	log.SetOutput(os.Stderr)

	var code int
	var err error
	switch {
	case *captureFile != "" && *fixtureFile != "":
		err = errors.New("-capture reads a device and -fixture replaces one; use one of them")
	case *captureFile != "":
		code, err = runCapture(*captureFile, *timeout)
	case *fixtureFile != "" && *inspectFile != "":
		err = errors.New("-fixture already says which fields are writable; leave -inspect out")
	case *fixtureFile != "":
		code, err = runFixture(*fixtureFile, *schemaFile, *resources, *mdOut, *jsonOut, *all, *failOnDrift)
	default:
		code, err = run(*schemaFile, *inspectFile, *resources, *statusFields, *mdOut, *jsonOut, *all, *failOnDrift, *timeout, *concurrency)
	}
	if err != nil {
		log.Fatalf("schema-drift: %v", err)
	}
	os.Exit(code)
}

func newReport(all bool) *Report {
	return &Report{GeneratedAt: time.Now(), IncludeCovered: all, SchemaSource: "compiled provider" + buildRevision()}
}

// selectMenus returns the provider side of a run: the menus chosen by -resources with the schemas to
// compare. The menu mapping always comes from the compiled provider; attributes optionally from a
// schema JSON so that a released binary can be checked too.
func selectMenus(report *Report, schemaFile, resources string) ([]*MenuGroup, error) {
	provider := routeros.Provider()
	mapping := ProviderResources(provider)
	if schemaFile != "" {
		attrs, err := LoadSchemaJSON(schemaFile)
		if err != nil {
			return nil, err
		}
		report.SchemaSource = "`" + schemaFile + "`"
		filtered := make(map[string]*Resource, len(attrs))
		for name, a := range attrs {
			r, ok := mapping[name]
			if !ok {
				report.Unmapped = append(report.Unmapped, name)
				continue
			}
			cp := *r
			// The same attributes that ProviderResources leaves out.
			cp.Attrs = slices.DeleteFunc(a, func(attr Attr) bool {
				return routeros.IsWriteOnlyVersionAttr(provider.ResourcesMap[name].Schema, attr.Name)
			})
			filtered[name] = &cp
		}
		sort.Strings(report.Unmapped)
		mapping = filtered
	}
	groups, noMenu := GroupByMenu(mapping)
	for _, r := range noMenu {
		report.NoMenu = append(report.NoMenu, r.Name)
	}

	var filter []string
	if resources != "" {
		filter = strings.Split(resources, ",")
	}
	var selected []*MenuGroup
	for _, g := range groups {
		if sel := g.Select(filter); sel != nil {
			selected = append(selected, sel)
		}
	}
	if len(selected) == 0 {
		return nil, fmt.Errorf("no resource matched -resources %q", resources)
	}
	return selected, nil
}

func run(schemaFile, inspectFile, resources, statusFields, mdOut, jsonOut string, all, failOnDrift bool,
	timeout time.Duration, concurrency int) (int, error) {

	// 1. Provider side.
	report := newReport(all)
	selected, err := selectMenus(report, schemaFile, resources)
	if err != nil {
		return 1, err
	}

	// 2. Oracle for writability (optional).
	var inspect *Inspect
	if inspectFile != "" {
		var err error
		if inspect, err = LoadInspect(inspectFile); err != nil {
			return 1, err
		}
		report.InspectSource = "`" + inspectFile + "`"
	}

	// 3. Device side.
	client, err := NewClientFromEnv(timeout)
	if err != nil {
		return 1, err
	}
	report.Device = client.Base
	build, version, err := client.Build()
	if err != nil {
		return 1, fmt.Errorf("reading /system/resource: %w", err)
	}
	report.RouterOS, report.RouterOSBuild = version, build
	log.Printf("device %s runs RouterOS %s; comparing %d menus", client.Base, build, len(selected))

	var extraStatus []string
	if statusFields != "" {
		extraStatus = strings.Split(statusFields, ",")
	}
	comparer := NewComparer(version, inspect, extraStatus)

	// One GET per menu; a menu yields one entry per selected schema, compared or skipped.
	results := make([][]*Comparison, len(selected))
	var wg sync.WaitGroup
	sem := make(chan struct{}, max(concurrency, 1))
	var firstErr error
	var mu sync.Mutex
	for i, g := range selected {
		wg.Add(1)
		go func(i int, g *MenuGroup) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			items, err := client.Get(g.Path)
			switch {
			case errors.Is(err, ErrMenuAbsent):
				results[i] = SkippedComparisons(g, err.Error())
				return
			case err != nil:
				results[i] = FailedComparisons(g, err.Error())
				return
			}
			cmps, err := comparer.Compare(g, items)
			if err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = fmt.Errorf("%s: %w", g.Path, err)
				}
				mu.Unlock()
				return
			}
			results[i] = cmps
		}(i, g)
	}
	wg.Wait()
	if firstErr != nil {
		return 1, firstErr
	}
	for _, cmps := range results {
		report.Menus = append(report.Menus, cmps...)
	}

	// 4. Output.
	return finish(report, mdOut, jsonOut, failOnDrift)
}

// finish writes the reports and turns the summary into the exit code.
func finish(report *Report, mdOut, jsonOut string, failOnDrift bool) (int, error) {
	report.Summarize()
	if mdOut != "" {
		if err := writeTo(mdOut, report.WriteMarkdown); err != nil {
			return 1, err
		}
	}
	if jsonOut != "" {
		if err := writeTo(jsonOut, report.WriteJSON); err != nil {
			return 1, err
		}
	}
	s := report.Summary
	log.Printf("menus %d (compared %d, skipped %d of which failed %d): missing %d, read-only %d, schema-only %d, covered %d",
		s.Menus, s.Compared, s.Skipped, s.Failed, s.Missing, s.ReadOnly, s.SchemaOnly, s.Covered)
	if report.Fixture != nil {
		log.Printf("unsupported on this board: %d", s.Unsupported)
	}
	// A menu the device does not have is a normal skip; a menu that could not be read (401 after a
	// session change, 403, 5xx, timeout, TLS reset, malformed body) makes the comparison incomplete,
	// so the run fails even when nothing was classified as missing. The reports are already written.
	// A fixture says itself which menus the capture could not observe; running again changes nothing.
	switch {
	case s.Failed > 0 && report.Fixture != nil:
		log.Printf("warning: the fixture says nothing about %d menus: %s", s.Failed, failedMenus(report.Menus))
	case s.Failed > 0:
		return 1, fmt.Errorf("%d of %d menus could not be read: %s", s.Failed, s.Menus, failedMenus(report.Menus))
	}
	if s.Compared == 0 {
		log.Printf("warning: nothing was compared; every selected menu is absent on this device")
	}
	if failOnDrift && s.Missing > 0 {
		return 2, nil
	}
	return 0, nil
}

// failedMenus lists the menus whose GET failed, for the exit-1 message. A shared menu has an entry
// per schema but is named once.
func failedMenus(menus []*Comparison) string {
	var out []string
	seen := make(map[string]struct{})
	for _, m := range menus {
		if m == nil || !m.Failed {
			continue
		}
		if _, dup := seen[m.Path]; dup {
			continue
		}
		seen[m.Path] = struct{}{}
		out = append(out, m.Path+" ("+m.Skipped+")")
	}
	return strings.Join(out, "; ")
}

// buildRevision returns " (git <rev>[+dirty])" when the Go toolchain stamped VCS information.
func buildRevision() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	var rev, modified string
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			if s.Value == "true" {
				modified = "+dirty"
			}
		}
	}
	if rev == "" {
		return ""
	}
	if len(rev) > 12 {
		rev = rev[:12]
	}
	return " (git " + rev + modified + ")"
}

func writeTo(dest string, fn func(io.Writer) error) error {
	if dest == "-" {
		return fn(os.Stdout)
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer f.Close()
	return fn(f)
}
