package main

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/terraform-routeros/terraform-provider-routeros/routeros"
)

var (
	reFakeGet   = regexp.MustCompile(`^:put \[(/.+?) get \[ find (.*) \]\]$`)
	reFakeCount = regexp.MustCompile(`^:put \[:len \[(/.+?) find (.*)\]\]$`)
)

// fakeRouter holds the entries of one menu as raw RouterOS values. Its "get" fails unless exactly one entry matches, and a
// property that the menu does not have is an error.
type fakeRouter struct {
	path     string
	entries  []map[string]string
	commands []string
}

func (r *fakeRouter) Run(cmd string) (string, error) {
	r.commands = append(r.commands, cmd)

	m, isGet := reFakeGet.FindStringSubmatch(cmd), true
	if m == nil {
		m, isGet = reFakeCount.FindStringSubmatch(cmd), false
	}
	if m == nil || m[1] != r.path {
		return "", fmt.Errorf("unexpected command %q", cmd)
	}

	var found []string
	for _, entry := range r.entries {
		matches := true
		for _, want := range scanAttributePairs(m[2]) {
			value, ok := entry[want.Key]
			if !ok {
				return "", errors.New("exit status 1")
			}
			matches = matches && value == want.RawValue
		}
		if matches {
			found = append(found, entry[".id"])
		}
	}

	if !isGet {
		return fmt.Sprintf("%d\r\n", len(found)), nil
	}
	if len(found) != 1 {
		return "", errors.New("exit status 1")
	}
	return ".id=" + found[0] + ";disabled=false\r\n", nil
}

func bridgeHost(id, dynamic, vid, comment string) map[string]string {
	return map[string]string{
		".id": id, "dynamic": dynamic, "vid": vid, "comment": comment, "disabled": "no",
		"bridge": "bridge1", "interface": "ether2", "mac-address": "00:11:22:33:44:55",
	}
}

func importIDs(t *testing.T, router *fakeRouter, export string) (ids []string, hclText string) {
	t.Helper()
	hclText = generateHCL(export, routeros.NewProvider(), func(path string, filter, extra []string) string {
		return GetResourceId(router, path, filter, extra)
	}, "192.168.88.1", "admin")
	for _, m := range regexp.MustCompile(`(?m)^  id = "(.*)"$`).FindAllStringSubmatch(hclText, -1) {
		ids = append(ids, m[1])
	}
	return ids, hclText
}

func TestImporterIDOfEntriesThatShareRequiredFields(t *testing.T) {
	const add = `/interface bridge host add bridge=bridge1 interface=ether2 mac-address=00:11:22:33:44:55`

	for _, tc := range []struct {
		name    string
		entries []map[string]string
		export  []string
		want    []string
	}{
		{
			name:    "one other field differs",
			entries: []map[string]string{bridgeHost("*1", "no", "10", `""`), bridgeHost("*2", "no", "20", `""`)},
			export:  []string{add + " vid=10", add + " vid=20"},
			want:    []string{"*1", "*2"},
		},
		{
			name: "only two other fields together are unique",
			entries: []map[string]string{
				bridgeHost("*1", "no", "10", `"a \$b] c"`), bridgeHost("*2", "no", "20", `"a \$b] c"`), bridgeHost("*3", "no", "10", "x"),
			},
			export: []string{add + ` comment="a \$b] c" vid=10`},
			want:   []string{"*1"},
		},
		{
			name:    "a learned entry has the same fields",
			entries: []map[string]string{bridgeHost("*1", "yes", "10", `""`), bridgeHost("*2", "no", "10", `""`)},
			export:  []string{add},
			want:    []string{"*2"},
		},
		{
			name:    "a field that finds nothing is ignored",
			entries: []map[string]string{bridgeHost("*1", "no", "10", "other"), bridgeHost("*2", "no", "20", "other")},
			export:  []string{add + " comment=mine vid=20"},
			want:    []string{"*2"},
		},
		{
			name:    "the exported fields are not enough",
			entries: []map[string]string{bridgeHost("*1", "no", "10", `""`), bridgeHost("*2", "no", "0", `""`)},
			export:  []string{add + " vid=10", add},
			want:    []string{"*1", "?"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := &fakeRouter{path: "/interface bridge host", entries: tc.entries}
			ids, hclText := importIDs(t, router, strings.Join(tc.export, "\n"))
			if !slices.Equal(ids, tc.want) {
				t.Fatalf("import IDs = %q, want %q\ncommands:\n%s", ids, tc.want, strings.Join(router.commands, "\n"))
			}
			const note = "# No unique ID was found"
			if got, want := strings.Contains(hclText, note), slices.Contains(tc.want, "?"); got != want {
				t.Fatalf("output has the note about a manual ID: %v, want %v\n%s", got, want, hclText)
			}
		})
	}
}

func TestImporterIDSearchLeavesSecretsOut(t *testing.T) {
	var logged bytes.Buffer
	out, level := log.Out, log.GetLevel()
	log.SetOutput(&logged)
	log.SetLevel(logrus.DebugLevel)
	t.Cleanup(func() { log.SetOutput(out); log.SetLevel(level) })

	// The export has no required field, so every entry matches at first.
	entry := func(id, comment string) map[string]string {
		return map[string]string{".id": id, "dynamic": "no", "comment": comment, "passphrase": "TOPSECRET"}
	}
	router := &fakeRouter{path: "/interface wifi security", entries: []map[string]string{entry("*1", "one"), entry("*2", "two")}}
	ids, _ := importIDs(t, router, "/interface wifi security set 1 passphrase=TOPSECRET comment=two")

	if !slices.Equal(ids, []string{"*2"}) {
		t.Fatalf("import IDs = %q, want *2\ncommands:\n%s", ids, strings.Join(router.commands, "\n"))
	}
	if commands := strings.Join(router.commands, "\n"); strings.Contains(commands, "TOPSECRET") {
		t.Errorf("a search holds the secret:\n%s", commands)
	}
	if strings.Contains(logged.String(), "TOPSECRET") {
		t.Errorf("the log holds the secret:\n%s", logged.String())
	}
}

// Two instances can have the same name in an export only by mistake, but then the search must not use the secret key.
func TestImporterIDSearchLeavesZerotierIdentityOut(t *testing.T) {
	entry := func(id, comment string) map[string]string {
		return map[string]string{".id": id, "dynamic": "no", "name": "zt1", "comment": comment, "identity": "TOPSECRET"}
	}
	router := &fakeRouter{path: "/zerotier", entries: []map[string]string{entry("*1", "one"), entry("*2", "two")}}
	ids, _ := importIDs(t, router, "/zerotier add name=zt1 identity=TOPSECRET comment=two")

	if !slices.Equal(ids, []string{"*2"}) {
		t.Errorf("import IDs = %q, want *2", ids)
	}
	if commands := strings.Join(router.commands, "\n"); strings.Contains(commands, "TOPSECRET") {
		t.Errorf("a search holds the secret:\n%s", commands)
	}
}

// The main filter can hold a secret, which must not get into the log.
func TestImporterIDLogsOnlyNames(t *testing.T) {
	var logged bytes.Buffer
	out, level := log.Out, log.GetLevel()
	log.SetOutput(&logged)
	log.SetLevel(logrus.DebugLevel)
	t.Cleanup(func() { log.SetOutput(out); log.SetLevel(level) })

	entry := map[string]string{".id": "*1", "name": "a", "password": "TOPSECRET"}
	router := &fakeRouter{path: "/interface sstp-client", entries: []map[string]string{entry}}
	for name, want := range map[string]string{"a": "*1", "b": "?"} {
		if id := GetResourceId(router, router.path, []string{"name=" + name, "password=TOPSECRET"}, nil); id != want {
			t.Errorf("ID of %s = %q, want %q", name, id, want)
		}
	}
	if text := logged.String(); strings.Contains(text, "TOPSECRET") || !strings.Contains(text, "password") {
		t.Errorf("the log has the secret, or not the names:\n%s", text)
	}
}
