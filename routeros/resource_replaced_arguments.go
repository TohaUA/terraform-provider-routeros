package routeros

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// Some arguments have a name that RouterOS 7 does not have in the menu. They are deprecated, and one rule holds for all of
// them. As long as the configuration sets one, it goes to the router as it is, and RouterOS refuses the command, also if the
// argument that replaces it is set. To leave it out would be worse: a firewall rule without its matcher matches everything.
// Without it in the configuration nothing is sent, not even the value that an older RouterOS version left in the state.

// refusedArgument is the deprecation message. instead names what to use, and is empty if there is nothing.
func refusedArgument(instead string) string {
	const refused = "RouterOS 7.25 does not have this property and refuses the command while it is set. "
	if instead == "" {
		return refused + "Remove it, there is no replacement."
	}
	return refused + "Use " + instead + " instead."
}

// withoutRemoved returns s for one update, which skips those of the names that the configuration does not set.
func withoutRemoved(s map[string]*schema.Schema, d *schema.ResourceData, names ...string) map[string]*schema.Schema {
	var removed []string
	for _, name := range names {
		if !isConfigured(d, name) {
			removed = append(removed, name)
		}
	}
	return schemaWithSkipFields(s, removed...)
}

func updateWithoutRemoved(s map[string]*schema.Schema, names ...string) schema.UpdateContextFunc {
	return func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		return ResourceUpdate(ctx, withoutRemoved(s, d, names...), d, m)
	}
}

// notInOutputBlock is AlwaysPresentNotUserProvided for an attribute of the output block, which that one does not look into.
func notInOutputBlock(k, _, _ string, d *schema.ResourceData) bool {
	block := rawConfigAttr(d.GetRawConfig(), "output")
	if block.IsNull() || !block.IsKnown() || block.LengthInt() == 0 {
		return true
	}
	return rawConfigAttr(block.AsValueSlice()[0], k[strings.LastIndex(k, ".")+1:]).IsNull()
}
