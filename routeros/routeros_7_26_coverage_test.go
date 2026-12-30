package routeros

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

type changes726 struct {
	Path           string
	Added, Removed struct{ Params, Flags []string }
}

type registration726 struct{ Kind, Address string }

type reference726 struct {
	URL, SHA256 string
	Flags       map[string]string
	Fields      []struct {
		Wire, Type, Default string
		Enum                []string
		ReadOnly            bool
	}
}

type menu726 struct {
	registration726
	reference726
	Baseline                          reference726
	Owner, Handling, Status, Evidence string
}

// A missing observation is unobserved. Never infer device access from a CLI table.
type observation726 struct {
	Build, Board, Package, Transport, Path, Operation, Wire, Access string
}

type inventory726 struct {
	Version, Baseline, Source, SHA256 string
	Menus                             map[string]*menu726
	Observations                      []observation726
	Delta                             struct {
		ChangedCommands                []changes726
		AddedCommands, RemovedCommands []string
	}
}

func TestRouterOS726Inventory(t *testing.T) {
	data, err := os.ReadFile("../tools/schema_changes/routeros-7.26-api.json")
	if err != nil {
		t.Fatal(err)
	}
	var inv inventory726
	if err := json.Unmarshal(data, &inv); err != nil {
		t.Fatal(err)
	}
	d := inv.Delta
	counts := [6]int{len(d.ChangedCommands), len(d.AddedCommands), len(d.RemovedCommands)}
	for _, c := range d.ChangedCommands {
		counts[3] += len(c.Added.Params)
		counts[4] += len(c.Added.Flags)
		counts[5] += len(c.Removed.Params)
	}
	if want := [6]int{49, 59, 2, 96, 2, 16}; counts != want {
		t.Fatalf("7.25 to 7.26 delta counts %v, want %v", counts, want)
	}

	index := map[registration726]*schema.Resource{}
	p := Provider()
	for kind, registry := range map[string]map[string]*schema.Resource{"resource": p.ResourcesMap, "data": p.DataSourcesMap} {
		for address, r := range registry {
			index[registration726{kind, address}] = r
		}
	}
	if err := inv.validate(index); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		mutate func(*inventory726)
		want   string
	}{
		{"wrong kind", func(i *inventory726) { i.Menus["system/resource/hardware"].Kind = "resource" }, "wrong registration"},
		{"missing flag", func(i *inventory726) { delete(i.Menus["interface/vrrp"].Flags, "H") }, "missing flag"},
		{"duplicate owner", func(i *inventory726) { i.Menus["ip/service"].Address = "routeros_interface_bridge" }, "duplicate owner"},
		{"exclusion without evidence", func(i *inventory726) { i.Menus["cmr"].Status = "excluded" }, "exclusion"},
		{"pending is not implemented", func(i *inventory726) {
			i.Menus["interface/wifi"].Status = "implemented"
			i.Observations = nil
		}, "missing observations"},
		{"unrelated device field", func(i *inventory726) {
			i.Menus["interface/wifi"].Status = "implemented"
			i.Observations = []observation726{{Build: "7.26rc4", Board: "fixture", Package: "wifi", Transport: "api", Path: "interface/wifi", Operation: "set", Wire: "name", Access: "writable"}}
		}, "missing observations"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var corrupt inventory726
			if err := json.Unmarshal(data, &corrupt); err != nil {
				t.Fatal(err)
			}
			tc.mutate(&corrupt)
			if err := corrupt.validate(index); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
	// The helpers are only worth anything if validate actually calls them.
	t.Run("validate applies operation checks", func(t *testing.T) {
		var inv inventory726
		if err := json.Unmarshal(data, &inv); err != nil {
			t.Fatal(err)
		}
		const path = "system/resource/hardware"
		menu := inv.Menus[path]
		menu.Status = "implemented"
		// The registered schema does not cover 7.26 yet, so stand in a computed-only one.
		computed := maps.Clone(index)
		computed[menu.registration726] = &schema.Resource{Schema: map[string]*schema.Schema{
			MetaResourcePath: PropResourcePath("/" + path),
			"overcurrent":    {Type: schema.TypeInt, Computed: true},
		}}
		observe := func(access string) error {
			inv.Observations = nil
			for _, field := range menu.Fields {
				inv.Observations = append(inv.Observations, observation726{Build: "7.26rc4", Board: "fixture", Package: "system", Transport: "api", Path: path, Operation: "print", Wire: field.Wire, Access: access})
			}
			return inv.validate(computed)
		}
		if err := observe("read-only"); err != nil {
			t.Fatal(err)
		}
		if err := observe("writable"); err == nil || !strings.Contains(err.Error(), "uncovered observation") {
			t.Fatalf("computed-only match for writable observation: %v", err)
		}
		menu.Status = "pending"
		inv.Observations = []observation726{{Build: "7.26rc4", Board: "fixture", Package: "system", Transport: "api", Path: "interface/ethernet", Operation: "set", Wire: "bandwidth", Access: "writable"}}
		if err := inv.validate(computed); err == nil || !strings.Contains(err.Error(), "removed property") {
			t.Fatalf("removed property accepted as writable: %v", err)
		}
	})
	t.Run("operation checks", func(t *testing.T) {
		s := map[string]*schema.Schema{
			"counter":        {Type: schema.TypeInt, Computed: true},
			"name":           {Type: schema.TypeString, Required: true},
			MetaTransformSet: PropTransformSet("name: alias"),
		}
		if covers726(s, "counter", "writable") {
			t.Fatal("computed-only match for writable key")
		}
		if !covers726(s, "counter", "read-only") || !covers726(s, "alias", "writable") {
			t.Fatal("computed field or alias not resolved")
		}
		if !covers726(p.ResourcesMap["routeros_wifi"].Schema, "datapath.batman-adv", "writable") {
			t.Fatal("dotted map not resolved")
		}
		if err := inv.checkRequest("interface/ethernet", []string{"name", "bandwidth"}); err == nil {
			t.Fatal("removed property sent")
		}
		if err := inv.checkRequest("interface/ethernet", []string{"name"}); err != nil {
			t.Fatal(err)
		}
		if err := inv.checkRequest("iot/lora/send", nil); err == nil {
			t.Fatal("removed command sent")
		}
	})
}

func (ref reference726) has(wire string, values ...string) bool {
	for _, field := range ref.Fields {
		if field.Wire != wire || field.Type == "" {
			continue
		}
		for _, v := range values {
			if !slices.Contains(field.Enum, v) {
				return false
			}
		}
		return true
	}
	return false
}

func (i inventory726) validate(index map[registration726]*schema.Resource) error {
	if i.Version != "7.26" || i.Baseline != "7.25" || i.Source != "https://manual.mikrotik.com/cli-compare.json" || len(i.SHA256) != 64 {
		return fmt.Errorf("unexpected comparison source")
	}
	owners := map[registration726]string{}
	for path, m := range i.Menus {
		if m == nil || m.Owner == "" || m.Handling == "" {
			return fmt.Errorf("missing owner or handling for %s", path)
		}
		if m.Address == "" && m.Kind == "" {
			continue
		}
		if prev, ok := owners[m.registration726]; ok {
			return fmt.Errorf("duplicate owner %v for %s and %s", m.registration726, path, prev)
		}
		owners[m.registration726] = path
	}
	paths := append(slices.Clone(i.Delta.AddedCommands), i.Delta.RemovedCommands...)
	tls := []string{"ip/service", "interface/ovpn-client", "interface/ovpn-server/server", "interface/sstp-client", "interface/sstp-server/server"}
	paths = append(paths, tls...)
	for _, change := range i.Delta.ChangedCommands {
		paths = append(paths, change.Path)
	}
	if len(paths) != len(i.Menus) {
		return fmt.Errorf("expected %d menus", len(paths))
	}
	for _, path := range paths {
		m := i.Menus[path]
		if m == nil {
			return fmt.Errorf("missing menu %s", path)
		}
		if !slices.Contains(i.Delta.RemovedCommands, path) && !m.validSource(path, "") {
			return fmt.Errorf("missing reference %s", path)
		}
		if slices.Contains(i.Delta.RemovedCommands, path) && !m.Baseline.validSource(path, "7.25/") {
			return fmt.Errorf("missing baseline %s", path)
		}
		r := index[m.registration726]
		if m.Address != "" || m.Kind != "" {
			if r == nil || r.Schema[MetaResourcePath] == nil || r.Schema[MetaResourcePath].Default != "/"+path {
				return fmt.Errorf("wrong registration %v for %s", m.registration726, path)
			}
			if m.Handling == "action" && (m.Kind != "resource" || r.Schema["triggers"] == nil) {
				return fmt.Errorf("missing action triggers for %s", path)
			}
		}
		switch m.Status {
		case "pending":
		case "excluded":
			if strings.TrimSpace(m.Evidence) == "" {
				return fmt.Errorf("exclusion without evidence for %s", path)
			}
		case "implemented":
			if r == nil {
				return fmt.Errorf("missing registration for %s", path)
			}
			observed := func(wire string) bool {
				return slices.ContainsFunc(i.Observations, func(o observation726) bool {
					return o.Path == path && (wire == "" || o.Wire == wire) && (o.Access == "writable" || o.Access == "read-only")
				})
			}
			if !observed("") {
				return fmt.Errorf("missing observations for %s", path)
			}
			for _, field := range m.Fields {
				if !observed(field.Wire) {
					return fmt.Errorf("missing observations for %s/%s", path, field.Wire)
				}
			}
			for _, c := range i.Delta.ChangedCommands {
				if c.Path == path {
					for _, flag := range c.Added.Flags {
						if !observed(m.Flags[flag]) {
							return fmt.Errorf("missing observations for flag %s/%s", path, flag)
						}
					}
				}
			}
		default:
			return fmt.Errorf("unknown status for %s", path)
		}
	}
	for _, change := range i.Delta.ChangedCommands {
		m := i.Menus[change.Path]
		for _, wire := range change.Added.Params {
			if !m.has(wire) {
				return fmt.Errorf("missing field %s/%s", change.Path, wire)
			}
		}
		for _, flag := range change.Added.Flags {
			if m.Flags[flag] == "" {
				return fmt.Errorf("missing flag %s/%s", change.Path, flag)
			}
		}
		for _, wire := range change.Removed.Params {
			if !m.Baseline.validSource(change.Path, "7.25/") || !m.Baseline.has(wire) {
				return fmt.Errorf("missing baseline %s/%s", change.Path, wire)
			}
		}
	}
	for _, path := range append(tls, "tool/e-mail", "tool/e-mail/send", "tool/fetch") {
		if !i.Menus[path].has("tls-version", "any", "min-1.2", "min-1.3", "only-1.2", "only-1.3") {
			return fmt.Errorf("missing TLS options for %s", path)
		}
	}
	if !i.Menus["certificate"].has("key-size", "secp256r1", "prime256v1") {
		return fmt.Errorf("missing certificate aliases")
	}
	fallback := false
	for _, f := range i.Menus["interface/bridge"].Fields {
		if f.Wire == "mlag-lacp-fallback" && f.Default == "no" {
			fallback = true
		}
	}
	if !fallback {
		return fmt.Errorf("missing MLAG fallback default")
	}
	seen := map[observation726]bool{}
	for _, o := range i.Observations {
		m := i.Menus[o.Path]
		if m == nil || o.Build == "" || o.Board == "" || o.Package == "" || o.Operation == "" || o.Wire == "" || (o.Transport != "api" && o.Transport != "rest") || !slices.Contains([]string{"writable", "read-only", "unsupported", "unobserved"}, o.Access) {
			return fmt.Errorf("invalid observation for %s", o.Path)
		}
		key := o
		key.Access = ""
		if seen[key] {
			return fmt.Errorf("duplicate observation for %v", key)
		}
		seen[key] = true
		if o.Access == "writable" {
			if err := i.checkRequest(o.Path, []string{o.Wire}); err != nil {
				return err
			}
		}
		if m.Status == "implemented" && (o.Access == "writable" || o.Access == "read-only") {
			if !covers726(index[m.registration726].Schema, o.Wire, o.Access) {
				return fmt.Errorf("uncovered observation %v", o)
			}
		}
	}
	return nil
}

func (ref reference726) validSource(path, prefix string) bool {
	return ref.URL == "https://manual.mikrotik.com/docs/"+prefix+"cli-reference/"+path+"/" && len(ref.SHA256) == 64
}

func covers726(s map[string]*schema.Schema, wire, access string) bool {
	fields := s
	if data := s["data"]; data != nil && data.Type == schema.TypeList {
		if nested, ok := data.Elem.(*schema.Resource); ok {
			fields = nested.Schema
		}
	}
	f := fields[KebabToSnake(wire)]
	if ts := s[MetaTransformSet]; ts != nil {
		if name, ok := loadTransformSet(ts.Default.(string), true)[wire]; ok {
			f = fields[name]
		}
	}
	if path := s[MetaResourcePath]; path != nil {
		for name, target := range driftAttributeSlice.GetDriftMap(path.Default.(string), false) {
			if target == wire {
				f = fields[name]
			}
		}
	}
	if prefix, _, ok := strings.Cut(wire, "."); ok && f == nil {
		f = fields[KebabToSnake(prefix)]
		if f == nil || f.Type != schema.TypeMap {
			return false
		}
	}
	return f != nil && (access == "writable" && (f.Optional || f.Required) || access == "read-only" && f.Computed)
}

// Request fixtures pass the actual emitted wire keys, including map entries.
func (i inventory726) checkRequest(path string, keys []string) error {
	if slices.Contains(i.Delta.RemovedCommands, path) {
		return fmt.Errorf("removed command %s", path)
	}
	for _, c := range i.Delta.ChangedCommands {
		if c.Path == path {
			for _, key := range keys {
				if slices.Contains(c.Removed.Params, key) {
					return fmt.Errorf("removed property %s/%s", path, key)
				}
			}
		}
	}
	return nil
}
