package routeros

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// The Registry has this provider as TohaUA/routeros. An example with the old source installs the upstream provider.
func TestDocumentationUsesOwnSource(t *testing.T) {
	upstream := regexp.MustCompile(`(?m)^.*\bsource\s*=\s*"(registry\.terraform\.io/)?terraform-routeros/routeros"\s*$`)
	own, files := regexp.MustCompile(`(?m)^\s*source\s*=\s*"TohaUA/routeros"\s*$`), 0

	for _, root := range []string{"../README.md", "../docs", "../examples", "../templates", "../tools/importer"} {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			text, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if line := upstream.Find(text); line != nil {
				t.Errorf("%s uses the upstream provider: %s", path, line)
			}
			if own.Match(text) {
				files++
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files == 0 {
		t.Error("no file uses TohaUA/routeros, so this test looks at the wrong place")
	}
}
