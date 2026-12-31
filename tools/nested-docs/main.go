// The command nested-docs completes the generated pages. A block that is Optional and Computed is an attribute in
// terraform-plugin-framework, and the schema of such an attribute has no room for the descriptions of its arguments, so
// tfplugindocs lists them without. This takes them from our own schema. It also writes that the attribute is a block, because
// that is how a configuration has it.
package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/routeros"
)

func main() {
	for resource, r := range routeros.NewProvider().ResourcesMap {
		for name, s := range attributesFromBlocks(r) {
			path := filepath.Join("docs", "resources", strings.TrimPrefix(resource, "routeros_")+".md")
			page, err := os.ReadFile(path)
			if err != nil {
				log.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(describe(string(page), name, s)), 0o644); err != nil {
				log.Fatal(err)
			}
		}
	}
}

// attributesFromBlocks returns the blocks that the Framework serves as attributes and that a configuration can have.
func attributesFromBlocks(r *schema.Resource) map[string]*schema.Schema {
	result := map[string]*schema.Schema{}
	for name, s := range r.Schema {
		if _, ok := s.Elem.(*schema.Resource); ok && s.Computed && !s.ReadOnly() {
			result[name] = s
		}
	}
	return result
}

// describe adds the descriptions to the arguments of one attribute that have none on the page.
func describe(page, name string, attribute *schema.Schema) string {
	kind := "Block List"
	if attribute.Type == schema.TypeSet {
		kind = "Block Set"
	}
	if attribute.MaxItems > 0 {
		kind += fmt.Sprintf(", Max: %d", attribute.MaxItems)
	}
	for _, generated := range []string{"List of Object", "Set of Object"} {
		page = strings.Replace(page, "\n- `"+name+"` ("+generated, "\n- `"+name+"` ("+kind, 1)
	}

	block := attribute.Elem.(*schema.Resource)
	lines := strings.Split(page, "\n")
	inside := false
	for i, line := range lines {
		if strings.HasPrefix(line, "#") || strings.HasPrefix(line, "<a id=") {
			inside = line == "### Nested Schema for `"+name+"`"
			continue
		}
		argument, _, ok := strings.Cut(strings.TrimPrefix(line, "- `"), "` (")
		s := block.Schema[argument]
		if inside && ok && s != nil && strings.HasSuffix(line, ")") && strings.Count(line, "(") == 1 {
			lines[i] = strings.TrimSpace(line + " " + strings.TrimSpace(s.Description))
		}
	}
	return strings.Join(lines, "\n")
}
