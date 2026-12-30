package routeros

import (
	"context"
	"slices"
	"strings"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// Some arguments have a name that RouterOS 7 does not have in the menu. They are deprecated, and one rule holds for all of
// them. As long as the configuration sets one, it goes to the router as it is, and RouterOS refuses the command, also if the
// argument that replaces it is set. To leave it out would be worse: a firewall rule without its matcher matches everything.
// Without it in the configuration nothing is sent, not even the value that an older RouterOS version left in the state.
// After a refused update the state stays as it was, see setsRefused.

// refusedArguments lists them for each menu.
var refusedArguments = map[string][]string{
	"/caps-man/channel":                {"width"},
	"/interface/wifi/interworking":     {"asra"},
	"/ip/dhcp-client":                  {"use_reconfigure"},
	"/ip/firewall/filter":              {"routing_table"},
	"/ip/hotspot/profile":              {"https_redirect"},
	"/ip/settings":                     {"route_cache"},
	"/ipv6/firewall/mangle":            {"new_ttl", "ttl"},
	"/ipv6/firewall/nat":               {"randomise_ports", "ttl"},
	"/ipv6/nd":                         {"dns_servers"},
	"/routing/bgp/template":            {"as_override", "remove_private_as"},
	"/routing/ospf/interface-template": {"authentication_key", "vlink_neighbor_id", "vlink_transit_area"},
	"/tool/netwatch":                   {"http_code_max", "http_code_min"},
}

// setsRefused says that an update with config cannot have changed the router: RouterOS refuses the whole command. If the
// planned values stayed in the state after that, the next plan would be empty, because RouterOS never prints an argument that
// it does not have. A write-only argument is not in the state, and updateFailed already restores its version.
func setsRefused(r *schema.Resource, config cty.Value) bool {
	return slices.ContainsFunc(refusedArguments[resourceMenu(r)], func(name string) bool {
		return !r.Schema[name].WriteOnly && !config.GetAttr(name).IsNull()
	})
}

// refusedArgument is the deprecation message. instead names what to use, and is empty if there is nothing.
func refusedArgument(instead string) string {
	const refused = "RouterOS 7.25 does not have this property and refuses the command while it is set. "
	if instead == "" {
		return refused + "Remove it, there is no replacement."
	}
	return refused + "Use " + instead + " instead."
}

// withoutRemoved returns s for one update, which skips the refusedArguments that the configuration does not set.
func withoutRemoved(s map[string]*schema.Schema, d *schema.ResourceData) map[string]*schema.Schema {
	var removed []string
	for _, name := range refusedArguments[s[MetaResourcePath].Default.(string)] {
		if !isConfigured(d, name) {
			removed = append(removed, name)
		}
	}
	return schemaWithSkipFields(s, removed...)
}

func updateWithoutRemoved(s map[string]*schema.Schema) schema.UpdateContextFunc {
	return func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		return ResourceUpdate(ctx, withoutRemoved(s, d), d, m)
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
