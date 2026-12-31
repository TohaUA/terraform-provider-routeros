package routeros

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The provider no longer has terraform-plugin-sdk. It is in go.mod only because terraform-plugin-testing imports it, and that is only
// for tests.
func TestSDKIsGone(t *testing.T) {
	gone := regexp.MustCompile(`^github\.com/hashicorp/terraform-plugin-(sdk|mux)(/|$)`)
	files := 0
	err := filepath.WalkDir("..", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && path != ".." && strings.HasPrefix(entry.Name(), ".") && entry.Name() != ".github" {
			return filepath.SkipDir
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		files++
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range file.Imports {
			if name, err := strconv.Unquote(spec.Path.Value); err != nil || gone.MatchString(name) {
				t.Errorf("%s imports %s", path, spec.Path.Value)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files < 100 {
		t.Errorf("looked only at %d files", files)
	}

	list := exec.Command("go", "list", "-deps", ".")
	list.Dir = ".."
	packages, err := list.Output()
	if err != nil {
		t.Fatal(err)
	}
	notInBinary := regexp.MustCompile(`^github\.com/hashicorp/terraform-plugin-(sdk|mux|testing)(/|$)`)
	served := false
	for name := range strings.FieldsSeq(string(packages)) {
		served = served || strings.HasSuffix(name, "/terraform-provider-routeros/routeros")
		if notInBinary.MatchString(name) {
			t.Errorf("the provider binary has %s", name)
		}
	}
	if !served {
		t.Error("go list does not show the provider")
	}
}
