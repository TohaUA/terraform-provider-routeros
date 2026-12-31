package fwadapter

import (
	"context"
	"fmt"
	"maps"
	"strings"

	fwdiag "github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	rschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

// The Framework refuses an attribute name that begins with a digit, such as 3gpp_raw. Terraform does not.
//
// This relies on behaviour of terraform-plugin-framework v1.19.0 that is not documented: it checks the names only while it
// answers GetProviderSchema, and it asks each resource for its schema with the context of that call. So only that answer has
// _3gpp_raw, until RestoreDigitNames puts the real name back, and every other call works with the real name.

type digitNamesKey struct{}

// WithDigitNames returns a context for GetProviderSchema. RestoreDigitNames has to follow for each resource.
func WithDigitNames(ctx context.Context) context.Context {
	return context.WithValue(ctx, digitNamesKey{}, true)
}

func hasDigit(name string) bool { return name != "" && name[0] >= '0' && name[0] <= '9' }

// hideDigitNames changes only the attributes of the resource itself, so the Framework still refuses such a name in a block.
func hideDigitNames(ctx context.Context, attributes map[string]rschema.Attribute, diags *fwdiag.Diagnostics) {
	if ctx.Value(digitNamesKey{}) == nil {
		return
	}
	hidden := map[string]rschema.Attribute{}
	for name, attribute := range attributes {
		if rest, ok := strings.CutPrefix(name, "_"); ok && hasDigit(rest) {
			diags.AddAttributeError(path.Root(name), "Invalid attribute name",
				fmt.Sprintf("%q cannot be told from %q, see internal/fwadapter/digits.go.", name, rest))
		}
		if hasDigit(name) {
			hidden["_"+name] = attribute
			delete(attributes, name)
		}
	}
	maps.Copy(attributes, hidden)
}

// RestoreDigitNames gives Terraform the real names of a resource.
func RestoreDigitNames(announced *tfprotov6.SchemaBlock) {
	for _, attribute := range announced.Attributes {
		if rest, ok := strings.CutPrefix(attribute.Name, "_"); ok && hasDigit(rest) {
			attribute.Name = rest
		}
	}
}
