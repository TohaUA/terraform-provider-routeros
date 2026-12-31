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
const message = "needs the y package"
const name = "ROS_OTHER_TESTS"
type router struct{}
func (router) need(t *testing.T) { t.Skip("zerotier is not installed") }
func helper(t *testing.T) { t.Skip("the wireless package is not installed") }
func between(t *testing.T) { helper(t) }
var variable = func(t *testing.T) { helper(t) }
func TestThroughHelpers(t *testing.T) { t.Run("x", func(t *testing.T) { between(t) }) }
func TestThroughMethod(t *testing.T) { router{}.need(t) }
func TestThroughVariable(t *testing.T) { variable(t) }
func TestSwitch(t *testing.T) { if os.Getenv("ROS_NEW_TESTS") != "1" { t.Skip("off") } }
func TestSwitchConstant(t *testing.T) { if os.Getenv(name) != "1" { t.Skip("TF_ACC") } }
func TestMessageConstant(t *testing.T) { t.Skip(message) }
func TestMessageVariable(t *testing.T) { reason := "needs the x package"; t.Skip(reason) }
func TestHardware(t *testing.T) { t.Skip("the resource is only available on real hardware") }
func TestUnclear(t *testing.T) { t.Skip("the router has no /zerotier") }
func TestNoMessage(t *testing.T) { t.SkipNow() }
func TestNoSkip(t *testing.T) { t.Log("the package is not installed") }
`
	file, err := parser.ParseFile(token.NewFileSet(), "a_test.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	tests, unclear := findGated([]*ast.File{file})
	want := []string{"TestMessageConstant", "TestMessageVariable", "TestSwitch", "TestSwitchConstant", "TestThroughHelpers", "TestThroughMethod", "TestThroughVariable"}
	if !slices.Equal(tests, want) {
		t.Errorf("found %q, want %q", tests, want)
	}
	if want := []string{"TestNoMessage", "TestUnclear"}; !slices.Equal(unclear, want) {
		t.Errorf("unclear %q, want %q", unclear, want)
	}
}

func TestTestsOfTheProvider(t *testing.T) {
	files, err := parseTests("../../../routeros")
	if err != nil {
		t.Fatal(err)
	}
	tests, unclear := findGated(files)
	for _, name := range unclear {
		t.Errorf(`%s skips for a reason that is not known here. If it needs a RouterOS package, say "package" in the message. Else add the reason to otherReason.`, name)
	}
	for _, k := range knownFailures {
		if name, _, _ := strings.Cut(k.test, "/"); !slices.Contains(tests, name) {
			t.Errorf("%s is in knownFailures, but is not one of the tests that need a package", name)
		}
	}
}

func TestJudge(t *testing.T) {
	all := []knownFailure{
		{test: "TestKnown", issue: 7, message: "unknown parameter number"},
		{test: "TestSlow/API", issue: 8, message: "still waiting panic: test timed out .*waitForApp", limit: time.Minute},
	}
	event := func(action, test, output string) string {
		return `{"Action":"` + action + `","Test":"` + test + `","Output":"` + output + `"}` + "\n"
	}
	const message = `│ unknown parameter\n│ number\n`
	api, rest := event("output", "TestKnown/API", message)+event("fail", "TestKnown/API", ""), event("output", "TestKnown/REST", message)+event("fail", "TestKnown/REST", "")
	for _, tc := range []struct{ name, test, events, want string }{
		{"pass", "TestA", event("pass", "TestA", ""), ""},
		{"fail", "TestA", event("fail", "TestA", ""), "TestA failed."},
		{"skip", "TestA", event("skip", "TestA", ""), "TestA was skipped."},
		{"skipped subtest", "TestA", event("skip", "TestA/API", "") + event("pass", "TestA", ""), "TestA/API was skipped."},
		{"no result", "TestA", event("run", "TestA", ""), "TestA did not run to its end."},
		{"build failure", "TestA", "x.go:1: syntax error", "TestA did not run to its end."},
		{"known failure", "TestKnown", api + rest + event("fail", "TestKnown", ""), ""},
		{"another failure", "TestKnown", event("fail", "TestKnown", ""), "TestKnown failed without the message"},
		{"another failure over REST", "TestKnown", api + event("fail", "TestKnown/REST", "") + event("fail", "TestKnown", ""), "TestKnown/REST failed without the message"},
		{"fixed", "TestKnown", event("pass", "TestKnown", ""), "TestKnown passes now."},
		{"fixed over REST", "TestKnown", api + event("pass", "TestKnown/REST", "") + event("fail", "TestKnown", ""), "TestKnown/REST passes now."},
		{"known failure is skipped", "TestKnown", event("skip", "TestKnown", ""), "TestKnown was skipped."},
		{"known failure does not run", "TestKnown", "x.go:1: syntax error", "TestKnown did not run."},
		{"stopped at the limit", "TestSlow", event("output", "TestSlow/API", `still waiting\npanic: test timed out\nwaitForApp(`), ""},
		{"stopped at another place", "TestSlow", event("output", "TestSlow/API", `still waiting\npanic: test timed out`), "TestSlow/API failed without the message"},
		{"known failure without an end", "TestKnown", event("output", "TestKnown/API", message), "TestKnown/API did not run to its end."},
		{"stopped in another state", "TestSlow", event("output", "TestSlow/API", `still waiting\nnew state\npanic: test timed out\nwaitForApp(`), "TestSlow/API failed without the message"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			results := map[string]*result{}
			if err := readResults(strings.NewReader(tc.events), io.Discard, results); err != nil {
				t.Fatal(err)
			}
			healthy, known := split([]string{tc.test}, all)
			problems := judge(healthy, known, results)
			if tc.want == "" && len(problems) > 0 || tc.want != "" && (len(problems) != 1 || !strings.HasPrefix(problems[0], tc.want)) {
				t.Errorf("got %q, want %q", problems, tc.want)
			}
		})
	}
}

func TestOtherSubtestsStillRun(t *testing.T) {
	got := otherSubtests([]knownFailure{{test: "TestA/API"}, {test: "TestA/REST"}, {test: "TestB"}, {test: "TestC/REST"}})
	if len(got) != 2 || got["TestA"] != "^TestA$/^API$|^TestA$/^REST$" || got["TestC"] != "^TestC$/^REST$" {
		t.Errorf("got %q", got)
	}
}
