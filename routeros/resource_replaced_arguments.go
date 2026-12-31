package routeros

import (
	"context"
	"slices"
	"strings"

	"github.com/hashicorp/go-cty/cty"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// Some arguments have a name that RouterOS 7 does not have in the menu, or only reports. They are deprecated, and one rule holds for all of
// them. As long as the configuration sets one, an update sends it as it is, and RouterOS refuses the command, also if the
// argument that replaces it is set. To leave it out would be worse: a firewall rule without its matcher matches everything.
// Without it in the configuration nothing is sent, not even the value that an older RouterOS version left in the state.
// After a refused update the state stays as it was, see setsRefused.

// refusedArguments lists them for each menu.
var refusedArguments = map[string][]string{
	"/caps-man/channel":                {"width"},
	"/interface/ethernet/pon":          {"olt_max_mtu", "status"}, // from RouterOS 7.26
	"/interface/vxlan/vteps":           {"port"},
	"/interface/wifi/interworking":     {"asra"},
	"/ip/dhcp-client":                  {"use_reconfigure"},
	"/ip/dhcp-client/option":           {"raw_value"},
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

// setsRefused says that an update has sent one of them, so that it cannot have changed the router: RouterOS refuses the whole
// command. If the planned values stayed in the state after that, the next plan could be empty, because a read keeps the value of
// what RouterOS does not print. A write-only argument is only sent with a new version.
func setsRefused(r *schema.Resource, prior, planned, config cty.Value) bool {
	return slices.ContainsFunc(refusedArguments[resourceMenu(r)], func(name string) bool {
		version := name + writeOnlyVersionSuffix
		return !config.GetAttr(name).IsNull() &&
			(!r.Schema[name].WriteOnly || !prior.GetAttr(version).RawEquals(planned.GetAttr(version)))
	})
}

// refusedArgument is the deprecation message. instead names what to use, and is empty if there is nothing.
func refusedArgument(instead string) string {
	const refused = "RouterOS 7.25 does not have this property and refuses every create or update that sends it. "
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

// updateWithoutUnset sends the named attributes only if the configuration sets them. The state has what the router reports for
// them, and to write that back is refused or does harm.
func updateWithoutUnset(s map[string]*schema.Schema, names ...string) schema.UpdateContextFunc {
	return func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		skip := slices.DeleteFunc(slices.Clone(names), func(name string) bool { return isConfigured(d, name) })
		return ResourceUpdate(ctx, schemaWithSkipFields(s, skip...), d, m)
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
