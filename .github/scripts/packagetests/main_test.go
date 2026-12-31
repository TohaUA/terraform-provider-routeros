package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestFindGated(t *testing.T) {
	const source = `package p
func helper(t *testing.T) { t.Skip("the wireless package is not installed") }
func between(t *testing.T) { helper(t) }
func TestThroughHelpers(t *testing.T) { t.Run("x", func(t *testing.T) { between(t) }) }
func TestSwitch(t *testing.T) { if os.Getenv("ROS_NEW_TESTS") != "1" { t.Skip("off") } }
func TestVariable(t *testing.T) { reason := "needs the x package"; t.Skip(reason) }
func TestHardware(t *testing.T) { t.Skip("the resource is only available on real hardware") }
func TestOther(t *testing.T) { t.Log("the package is not installed") }
`
	file, err := parser.ParseFile(token.NewFileSet(), "a_test.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := findGated([]*ast.File{file}), []string{"TestSwitch", "TestThroughHelpers", "TestVariable"}; !slices.Equal(got, want) {
		t.Errorf("found %q, want %q", got, want)
	}
}

// Also fails if a renamed test stays in the list.
func TestKnownFailuresAreGatedTests(t *testing.T) {
	tests, err := gatedTests("../../../routeros")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range knownFailures {
		if !slices.Contains(tests, k.test) {
			t.Errorf("%s is not one of the tests that need a package", k.test)
		}
	}
}

func TestJudge(t *testing.T) {
	known := []knownFailure{
		{test: "TestKnown", issue: 7, message: "unknown parameter number"},
		{test: "TestSlow", issue: 8, message: "still waiting", limit: time.Minute},
	}
	for _, tc := range []struct{ name, test, events, want string }{
		{"pass", "TestA", `{"Action":"pass","Test":"TestA"}`, ""},
		{"fail", "TestA", `{"Action":"fail","Test":"TestA"}`, "TestA failed."},
		{"skip", "TestA", `{"Action":"skip","Test":"TestA"}`, "TestA was skipped."},
		{"skipped subtest", "TestA", `{"Action":"skip","Test":"TestA/API"}` + "\n" + `{"Action":"pass","Test":"TestA"}`, "TestA/API was skipped."},
		{"no result", "TestA", `{"Action":"run","Test":"TestA"}`, "TestA did not run to its end."},
		{"build failure", "TestA", "x.go:1: syntax error", "TestA did not run to its end."},
		{
			"known failure", "TestKnown",
			`{"Action":"output","Test":"TestKnown/API","Output":"│ unknown parameter\n│ number\n"}` + "\n" + `{"Action":"fail","Test":"TestKnown"}`, "",
		},
		{"another failure", "TestKnown", `{"Action":"fail","Test":"TestKnown"}`, "TestKnown failed without the message"},
		{"known failure at its limit", "TestSlow", `{"Action":"output","Test":"TestSlow","Output":"still waiting\n"}`, ""},
		{"another failure at the limit", "TestSlow", `{"Action":"run","Test":"TestSlow"}`, "TestSlow failed without the message"},
		{"known failure does not run", "TestSlow", "x.go:1: syntax error", "TestSlow did not run to its end."},
		{"known failure is fixed", "TestKnown", `{"Action":"pass","Test":"TestKnown"}`, "TestKnown passes now."},
		{"known failure is skipped", "TestKnown", `{"Action":"skip","Test":"TestKnown"}`, "TestKnown was skipped."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			results := map[string]*result{}
			if err := readResults(strings.NewReader(tc.events), io.Discard, results); err != nil {
				t.Fatal(err)
			}
			problems := judge([]string{tc.test}, results, known)
			if tc.want == "" && len(problems) > 0 || tc.want != "" && (len(problems) != 1 || !strings.HasPrefix(problems[0], tc.want)) {
				t.Errorf("got %q, want %q", problems, tc.want)
			}
		})
	}
}

func TestGroups(t *testing.T) {
	got := groups([]string{"TestA", "TestSlow", "TestZ"}, []knownFailure{{test: "TestSlow", limit: time.Minute}, {test: "TestZ"}})
	if len(got) != 2 || !slices.Equal(got[0].tests, []string{"TestA", "TestZ"}) || !slices.Equal(got[1].tests, []string{"TestSlow"}) || got[1].limit != time.Minute {
		t.Errorf("got %v", got)
	}
}
