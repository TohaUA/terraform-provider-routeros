// Command packagetests runs the tests that need an extra RouterOS package (see install_packages.sh), and only those.
//
//	go run ./.github/scripts/packagetests [-list] [-filter REGEX]
//
// It reads the test files to find them, so a new test needs no entry here. A test belongs to them if it, or something
// that it uses, does one of these:
//   - it skips with a message that has the word "package" or "installed"
//   - it reads a switch with a name such as ROS_CONTAINER_TESTS
//
// A skip for another reason needs a message that otherReason knows, or the unit test fails.
//
// A test that is skipped fails the run. So a new switch or package also has to be added to the workflow.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type knownFailure struct {
	test  string // a test, or one subtest
	issue int
	// Each subtest has to fail with a text that matches this regular expression. Another failure is a new one.
	message string
	// For a bug that makes the test wait for a long time: it runs alone and is stopped then. The message has to show that it
	// still waited for the same thing.
	limit time.Duration
}

// Released bugs that wait for their fix. A test that passes fails the run while it is in this list, so the fix removes it.
var knownFailures = []knownFailure{
	{test: "TestAccContainerRun", issue: 234, message: "unknown parameter number"},
	{test: "TestAccContainerLists", issue: 236, message: `src = "/tf-acc-a" -> "tf-acc-a"`},
	{test: "TestAccApp7251Deployment/API", issue: 237, message: stoppedApp, limit: 2 * time.Minute},
	{test: "TestAccApp7251Deployment/REST", issue: 237, message: stoppedApp, limit: 2 * time.Minute},
	{test: "TestAccAppCatalog", issue: 238, message: "Step 2/3 error: Error running apply: exit status 1 Error: RouterOS command /app"},
}

// The last state that the test logs before its limit, and where the provider still waits then.
const stoppedApp = `running="false" status="" disabled="true" app-size="" data-size="" panic: test timed out .*routeros\.waitForApp\(`

var (
	skipMessage = regexp.MustCompile(`package|installed`)
	testSwitch  = regexp.MustCompile(`^ROS_[A-Z0-9_]+_TESTS$`)
	otherReason = regexp.MustCompile(`TF_ACC|disposable RouterOS|real hardware|WiFi interface|RouterOS 7\.\d+ router|ROS_VERSION|terraform binary|no BGP sessions|session the router closed|no replacement|another CI job runs it`)
)

func main() {
	list := flag.Bool("list", false, "print the names of the tests and stop")
	filter := flag.String("filter", "", "run only the tests whose name matches this regular expression")
	flag.Parse()

	tests, err := gatedTests("routeros")
	if err != nil {
		fatal(err)
	}
	if *filter != "" {
		re, err := regexp.Compile(*filter)
		if err != nil {
			fatal(err)
		}
		tests = slices.DeleteFunc(tests, func(name string) bool { return !re.MatchString(name) })
	}
	if len(tests) == 0 {
		fatal(fmt.Errorf("no test that needs a package matches %q", *filter))
	}
	fmt.Printf("%d tests need a package:\n  %s\n", len(tests), strings.Join(tests, "\n  "))
	if *list {
		return
	}

	results := map[string]*result{}
	healthy, known := split(tests, knownFailures)
	var problems []string
	if len(healthy) > 0 {
		// TestMain can fail the run although every test passed.
		ok, err := runTests("^("+strings.Join(healthy, "|")+")$", "", 50*time.Minute, results)
		if err != nil {
			fatal(err)
		}
		if !ok {
			problems = append(problems, "The tests without a known failure did not end with success, see the end of their output.")
		}
	}
	for name, skip := range otherSubtests(known) {
		ok, err := runTests("^"+name+"$", skip, 20*time.Minute, results)
		if err != nil {
			fatal(err)
		}
		if !ok {
			problems = append(problems, "Subtests of "+name+" that are not in knownFailures did not end with success.")
		}
	}
	// These run last: they can leave objects on the router.
	for _, k := range known {
		limit := k.limit
		if limit == 0 {
			limit = 20 * time.Minute
		}
		if _, err := runTests(pattern(k.test), "", limit, results); err != nil {
			fatal(err)
		}
	}

	problems = append(problems, judge(healthy, known, results)...)
	for _, problem := range problems {
		fmt.Println("::error::" + problem)
	}
	if len(problems) > 0 {
		os.Exit(1)
	}
	fmt.Println("Every test passed or failed as expected.")
}

// split returns the tests that have to pass, and the known failures among the tests.
func split(tests []string, all []knownFailure) (healthy []string, known []knownFailure) {
	top := func(k knownFailure) string { name, _, _ := strings.Cut(k.test, "/"); return name }
	for _, name := range tests {
		if !slices.ContainsFunc(all, func(k knownFailure) bool { return top(k) == name }) {
			healthy = append(healthy, name)
		}
	}
	for _, k := range all {
		if slices.Contains(tests, top(k)) {
			known = append(known, k)
		}
	}
	return healthy, known
}

// otherSubtests returns the tests of which only some subtests are known failures, with the pattern of these. So the others
// still run.
func otherSubtests(known []knownFailure) map[string]string {
	skip := map[string]string{}
	for _, k := range known {
		if name, _, ok := strings.Cut(k.test, "/"); ok {
			if skip[name] != "" {
				skip[name] += "|"
			}
			skip[name] += pattern(k.test)
		}
	}
	return skip
}

func pattern(test string) string { return "^" + strings.ReplaceAll(test, "/", "$/^") + "$" }

func runTests(run, skip string, limit time.Duration, results map[string]*result) (ok bool, err error) {
	cmd := exec.Command("go", "test", "-json", "-count=1", "-parallel=1", "-timeout", limit.String(), "-run", run, "-skip", skip, "./routeros")
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return false, err
	}
	if err := cmd.Start(); err != nil {
		return false, err
	}
	if err := readResults(stdout, os.Stdout, results); err != nil {
		return false, err
	}
	return cmd.Wait() == nil, nil
}

func fatal(err error) {
	fmt.Println("::error::" + err.Error())
	os.Exit(1)
}

func gatedTests(dir string) ([]string, error) {
	files, err := parseTests(dir)
	if err != nil {
		return nil, err
	}
	tests, _ := findGated(files)
	return tests, nil
}

func parseTests(dir string) ([]*ast.File, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
	if err != nil {
		return nil, err
	}
	var files []*ast.File
	for _, path := range paths {
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	return files, nil
}

// findGated returns the tests that need a package, and the declarations with a skip that has no known reason.
func findGated(files []*ast.File) (tests, unclear []string) {
	// Functions, methods, constants and variables by their name. Two methods with one name count as one.
	decls := map[string][]ast.Node{}
	for _, file := range files {
		for _, decl := range file.Decls {
			switch decl := decl.(type) {
			case *ast.FuncDecl:
				if decl.Body != nil {
					decls[decl.Name.Name] = append(decls[decl.Name.Name], decl.Body)
				}
			case *ast.GenDecl:
				for _, spec := range decl.Specs {
					if value, ok := spec.(*ast.ValueSpec); ok {
						for _, name := range value.Names {
							decls[name.Name] = append(decls[name.Name], value)
						}
					}
				}
			}
		}
	}
	gated := map[string]bool{}
	for name, nodes := range decls {
		for _, node := range nodes {
			gate, clear := inspectGate(node, decls)
			gated[name] = gated[name] || gate
			if !clear {
				unclear = append(unclear, name)
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for name, nodes := range decls {
			for _, node := range nodes {
				if !gated[name] && slices.ContainsFunc(names(node), func(used string) bool { return gated[used] }) {
					gated[name], changed = true, true
				}
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(gated)) {
		if gated[name] && strings.HasPrefix(name, "Test") {
			tests = append(tests, name)
		}
	}
	slices.Sort(unclear)
	return tests, unclear
}

// inspectGate says whether the node itself needs a package, and whether every skip in it has a known reason.
func inspectGate(node ast.Node, decls map[string][]ast.Node) (gate, clear bool) {
	clear = true
	gate = slices.ContainsFunc(texts(node), testSwitch.MatchString)
	ast.Inspect(node, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		f, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || !slices.Contains([]string{"Skip", "Skipf", "SkipNow"}, f.Sel.Name) {
			return true
		}
		messages := texts(call)
		if len(messages) == 0 {
			// The message is a constant or a variable: look at every text that it can be.
			messages = texts(node)
			for _, name := range names(call) {
				for _, decl := range decls[name] {
					messages = append(messages, texts(decl)...)
				}
			}
		}
		if slices.ContainsFunc(messages, skipMessage.MatchString) {
			gate = true
		} else if !slices.ContainsFunc(messages, otherReason.MatchString) {
			clear = false
		}
		return true
	})
	return gate, clear || gate
}

func names(node ast.Node) []string {
	var all []string
	ast.Inspect(node, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			all = append(all, id.Name)
		}
		return true
	})
	return all
}

func texts(node ast.Node) []string {
	var all []string
	ast.Inspect(node, func(n ast.Node) bool {
		if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if text, err := strconv.Unquote(lit.Value); err == nil {
				all = append(all, text)
			}
		}
		return true
	})
	return all
}

type result struct {
	action string // pass, fail or skip; empty if the test did not end
	output strings.Builder
}

// readResults copies the output of the tests to log. The key of the results is the full name of a test or subtest.
func readResults(events io.Reader, log io.Writer, results map[string]*result) error {
	lines := bufio.NewReader(events)
	for {
		line, err := lines.ReadBytes('\n')
		if len(line) > 0 {
			var event struct{ Action, Test, Output string }
			if json.Unmarshal(line, &event) != nil {
				event.Output = string(line)
			}
			fmt.Fprint(log, event.Output)
			if event.Test != "" {
				r := results[event.Test]
				if r == nil {
					r = &result{}
					results[event.Test] = r
				}
				r.output.WriteString(event.Output)
				if slices.Contains([]string{"pass", "fail", "skip"}, event.Action) {
					r.action = event.Action
				}
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func judge(healthy []string, known []knownFailure, results map[string]*result) []string {
	var problems []string
	for _, name := range slices.Sorted(maps.Keys(results)) {
		if results[name].action == "skip" {
			problems = append(problems, name+" was skipped. This job exists to run it.")
		}
	}
	for _, name := range healthy {
		switch r := results[name]; {
		case r == nil || r.action == "":
			problems = append(problems, name+" did not run to its end.")
		case r.action == "fail":
			problems = append(problems, name+" failed.")
		}
	}
	for _, k := range known {
		parts := leaves(k.test, results)
		if len(parts) == 0 {
			problems = append(problems, k.test+" did not run.")
		}
		for _, name := range parts {
			switch r := results[name]; {
			case r.action == "skip":
			case r.action == "pass":
				problems = append(problems, fmt.Sprintf("%s passes now. Correct knownFailures in .github/scripts/packagetests/main.go, see issue #%d.", name, k.issue))
			case r.action == "" && k.limit == 0:
				problems = append(problems, name+" did not run to its end.")
			case !regexp.MustCompile(k.message).MatchString(oneLine(r.output.String())):
				problems = append(problems, fmt.Sprintf("%s failed without the message %q of its known failure, issue #%d.", name, k.message, k.issue))
			default:
				fmt.Printf("::warning::%s failed as expected, see issue #%d.\n", name, k.issue)
			}
		}
	}
	return problems
}

// leaves returns the test if it has no subtests, or else its innermost subtests.
func leaves(test string, results map[string]*result) []string {
	var found []string
	for _, name := range slices.Sorted(maps.Keys(results)) {
		inner := name == test || strings.HasPrefix(name, test+"/")
		for other := range results {
			inner = inner && !strings.HasPrefix(other, name+"/")
		}
		if inner {
			found = append(found, name)
		}
	}
	return found
}

// oneLine also removes the frame that Terraform draws around an error.
func oneLine(text string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(text, "│", " ")), " ")
}
