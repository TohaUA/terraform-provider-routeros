package routeros

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func catalog726Field(t *testing.T, path, wire string) routerOS726Field {
	t.Helper()
	fields := routerOS726Reference[path].Operations[routerOS726Documented]
	i := slices.IndexFunc(fields, func(f routerOS726Field) bool { return f.Wire == wire })
	if i < 0 {
		t.Fatalf("missing %s/%s", path, wire)
	}
	return fields[i]
}

func TestRouterOS726Catalog(t *testing.T) {
	// A documented argument keeps its metadata but is not writable until observed.
	f := catalog726Field(t, "/interface/bridge", "mlag-lacp-fallback")
	if f.Access != "unobserved" || f.Default != "no" || f.Kind == "" {
		t.Fatalf("documented argument: %+v", f)
	}
	if f := catalog726Field(t, "/system/resource/hardware", "overcurrent"); f.Access != "read-only" {
		t.Fatalf("read-only result: %+v", f)
	}
	if got := routerOS726Reference["/interface/vrrp"].Flags["H"]; got == "" {
		t.Fatal("missing flag /interface/vrrp H")
	}
	if !slices.Contains(routerOS726Removed["/interface/ethernet"].Params, "bandwidth") {
		t.Fatal("missing removed input /interface/ethernet/bandwidth")
	}
	for _, fields := range routerOS726Reference["/interface/ethernet"].Operations {
		if slices.ContainsFunc(fields, func(f routerOS726Field) bool { return f.Wire == "bandwidth" }) {
			t.Fatal("removed input is still in the reference")
		}
	}
	if _, ok := routerOS726Reference["/iot/lora/send"]; ok || !routerOS726Removed["/iot/lora/send"].Command {
		t.Fatal("removed command /iot/lora/send must only be in the removal lookup")
	}
	// The pinned snapshot has no device observations, so nothing may be writable.
	for path, menu := range routerOS726Reference {
		for operation, fields := range menu.Operations {
			for _, f := range fields {
				if f.Access == "writable" && (f.Build == "" || operation == routerOS726Documented) {
					t.Fatalf("unverified writable input %s/%s", path, f.Wire)
				}
			}
		}
	}
}

// Only a device observation can make an input writable.
func TestRouterOS726CatalogGenerator(t *testing.T) {
	data, err := os.ReadFile("../tools/schema_changes/routeros-7.26-api.json")
	if err != nil {
		t.Fatal(err)
	}
	generate := func(t *testing.T, path, wire, access string) (string, error) {
		t.Helper()
		var snapshot map[string]any
		if err := json.Unmarshal(data, &snapshot); err != nil {
			t.Fatal(err)
		}
		snapshot["observations"] = []observation726{{Build: "7.26rc4", Board: "fixture", Package: "system", Transport: "api", Path: path, Operation: "set", Wire: wire, Access: access}}
		fixture, err := json.Marshal(snapshot)
		if err != nil {
			t.Fatal(err)
		}
		input, output := filepath.Join(t.TempDir(), "in.json"), filepath.Join(t.TempDir(), "out.go")
		if err := os.WriteFile(input, fixture, 0o600); err != nil {
			t.Fatal(err)
		}
		log, err := exec.Command("go", "run", "../tools/schema_changes/generate_7_26.go", "-input", input, "-output", output).CombinedOutput()
		if err != nil {
			return string(log), err
		}
		out, err := os.ReadFile(output)
		if err != nil {
			t.Fatal(err)
		}
		return string(out), nil
	}

	out, err := generate(t, "interface/bridge", "mlag-lacp-fallback", "writable")
	if err != nil {
		t.Fatal(out)
	}
	want := `{Wire: "mlag-lacp-fallback", Kind: "bool", Default: "no", Access: "writable", Build: "7.26rc4", Board: "fixture", Package: "system", Transport: "api"}`
	if !strings.Contains(out, want) {
		t.Fatalf("missing observed record %s", want)
	}

	for _, tc := range []struct{ name, path, wire, access, want string }{
		{"removed input", "interface/ethernet", "bandwidth", "writable", "removed"},
		{"removed command", "iot/lora/send", "payload", "writable", "removed"},
		{"read-only result", "system/resource/hardware", "overcurrent", "writable", "read-only"},
		{"unknown path", "no/such/menu", "name", "writable", "unknown menu"},
		{"unknown access", "interface/bridge", "name", "verified", "invalid observation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := generate(t, tc.path, tc.wire, tc.access)
			if err == nil || !strings.Contains(out, tc.want) {
				t.Fatalf("want %q failure, got %v: %.200s", tc.want, err, out)
			}
		})
	}
}

// The committed catalog must be what the generator produces from the pinned
// snapshot, so an edit to either one without the other fails here.
func TestRouterOS726CatalogIsFresh(t *testing.T) {
	output := filepath.Join(t.TempDir(), "catalog.go")
	log, err := exec.Command("go", "run", "../tools/schema_changes/generate_7_26.go",
		"-input", "../tools/schema_changes/routeros-7.26-api.json", "-output", output).CombinedOutput()
	if err != nil {
		t.Fatalf("generate: %v\n%s", err, log)
	}
	got, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("routeros_7_26_catalog.go")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatal("routeros_7_26_catalog.go is stale: run go generate for the 7.26 catalog")
	}
}
