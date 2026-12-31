// Command packagetests runs the tests that need an extra RouterOS package (see install_packages.sh), and only those.
//
//	go run ./.github/scripts/packagetests [-list] [-filter REGEX]
//
// It reads the test files to find them, so a new test needs no entry here. A test belongs to them if it, or a function
// that it uses, does one of these:
//   - it skips with a message that has the word "package" or "not installed"
//   - it reads a switch with a name such as ROS_CONTAINER_TESTS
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
	test  string
	issue int
	// The test has to fail with this text. Another failure is a new one.
	message string
	// For a bug that makes the test wait for a long time: it is stopped then. It has to be enough for the fixed test.
	limit time.Duration
}

// Released bugs that wait for their fix. A test that passes fails the run while it is in this list, so the fix removes it.
var knownFailures = []knownFailure{
	{test: "TestAccContainerRun", issue: 234, message: "unknown parameter number"},
	{test: "TestAccContainerLists", issue: 236, message: `src = "/tf-acc-a" -> "tf-acc-a"`},
	{test: "TestAccApp7251Deployment", issue: 237, message: `running="false" status="" disabled="true"`, limit: 5 * time.Minute},
	{test: "TestAccAppCatalog", issue: 238, message: "Step 2/3 error: Error running apply: exit status 1 Error: RouterOS command /app"},
}

var (
	skipMessage = regexp.MustCompile(`\bpackage\b|not installed`)
	testSwitch  = regexp.MustCompile(`^ROS_[A-Z0-9_]+_TESTS$`)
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
	for _, group := range groups(tests, knownFailures) {
		if err := runTests(group, results); err != nil {
			fatal(err)
		}
	}

	problems := judge(tests, results, knownFailures)
	for _, problem := range problems {
		fmt.Println("::error::" + problem)
	}
	if len(problems) > 0 {
		os.Exit(1)
	}
	fmt.Println("Every test passed or failed as expected.")
}

type testGroup struct {
	tests []string
	limit time.Duration
}

// groups puts every test with its own limit into a run of its own, after all others: it can leave its objects on the router.
func groups(tests []string, known []knownFailure) []testGroup {
	first := testGroup{limit: 50 * time.Minute}
	var own []testGroup
	for _, name := range tests {
		i := slices.IndexFunc(known, func(k knownFailure) bool { return k.test == name && k.limit > 0 })
		if i < 0 {
			first.tests = append(first.tests, name)
		} else {
			own = append(own, testGroup{[]string{name}, known[i].limit})
		}
	}
	if len(first.tests) == 0 {
		return own
	}
	return append([]testGroup{first}, own...)
}

func runTests(group testGroup, results map[string]*result) error {
	cmd := exec.Command("go", "test", "-json", "-count=1", "-parallel=1", "-timeout", group.limit.String(),
		"-run", "^("+strings.Join(group.tests, "|")+")$", "./routeros")
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	if err := readResults(stdout, os.Stdout, results); err != nil {
		return err
	}
	// The exit code says nothing here: a known failure sets it too.
	_ = cmd.Wait()
	return nil
}

func fatal(err error) {
	fmt.Println("::error::" + err.Error())
	os.Exit(1)
}

func gatedTests(dir string) ([]string, error) {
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
	return findGated(files), nil
}

func findGated(files []*ast.File) []string {
	bodies := map[string]*ast.BlockStmt{}
	for _, file := range files {
		for _, decl := range file.Decls {
			if f, ok := decl.(*ast.FuncDecl); ok && f.Recv == nil && f.Body != nil {
				bodies[f.Name.Name] = f.Body
			}
		}
	}
	gated := map[string]bool{}
	for name, body := range bodies {
		gated[name] = hasGate(body)
	}
	for changed := true; changed; {
		changed = false
		for name, body := range bodies {
			if gated[name] {
				continue
			}
			ast.Inspect(body, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok && gated[id.Name] {
					gated[name], changed = true, true
				}
				return !gated[name]
			})
		}
	}
	var tests []string
	for _, name := range slices.Sorted(maps.Keys(gated)) {
		if gated[name] && strings.HasPrefix(name, "Test") {
			tests = append(tests, name)
		}
	}
	return tests
}

func hasGate(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BasicLit:
			found = found || slices.ContainsFunc(texts(n), testSwitch.MatchString)
		case *ast.CallExpr:
			if f, ok := n.Fun.(*ast.SelectorExpr); ok && (f.Sel.Name == "Skip" || f.Sel.Name == "Skipf") {
				messages := texts(n)
				if len(messages) == 0 {
					// The message is a variable: look at every text of the function.
					messages = texts(body)
				}
				found = found || slices.ContainsFunc(messages, skipMessage.MatchString)
			}
		}
		return !found
	})
	return found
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

func judge(tests []string, results map[string]*result, known []knownFailure) []string {
	var problems []string
	for _, name := range slices.Sorted(maps.Keys(results)) {
		if results[name].action == "skip" {
			problems = append(problems, name+" was skipped. This job exists to run it.")
		}
	}
	for _, name := range tests {
		action := ""
		if r := results[name]; r != nil {
			action = r.action
		}
		i := slices.IndexFunc(known, func(k knownFailure) bool { return k.test == name })
		if action == "" && i >= 0 && known[i].limit > 0 && results[name] != nil {
			action = "fail" // stopped at the limit
		}
		switch {
		case action == "skip":
		case action == "":
			problems = append(problems, name+" did not run to its end.")
		case action == "fail" && i < 0:
			problems = append(problems, name+" failed.")
		case action == "fail" && !strings.Contains(failureText(name, results), known[i].message):
			problems = append(problems, fmt.Sprintf("%s failed without the message %q of its known failure, issue #%d.", name, known[i].message, known[i].issue))
		case action == "fail":
			fmt.Printf("::warning::%s failed as expected, see issue #%d.\n", name, known[i].issue)
		case i >= 0:
			problems = append(problems, fmt.Sprintf("%s passes now. Remove it from knownFailures in .github/scripts/packagetests/main.go, see issue #%d.", name, known[i].issue))
		}
	}
	return problems
}

// failureText is the output of a test and its subtests in one line, without the frame that Terraform draws around an error.
func failureText(name string, results map[string]*result) string {
	var text strings.Builder
	for _, key := range slices.Sorted(maps.Keys(results)) {
		if key == name || strings.HasPrefix(key, name+"/") {
			text.WriteString(results[key].output.String())
		}
	}
	return strings.Join(strings.Fields(strings.ReplaceAll(text.String(), "│", " ")), " ")
}
