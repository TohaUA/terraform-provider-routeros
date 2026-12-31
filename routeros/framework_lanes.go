package routeros

import (
	"maps"
	"slices"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// servedNames are the names that the Framework serves. SDKv2 serves the others.
type servedNames struct{ resources, dataSources []string }

// frameworkLanes has the names of each lane, in the file of the lane: framework_lane_<lane>.go. A move adds a name there and
// nowhere else, so two lanes never change the same file. See tools/framework-parity/README.md.
var frameworkLanes = map[string]servedNames{
	"digits":     frameworkLaneDigits,
	"interfaces": frameworkLaneInterfaces,
	"ip":         frameworkLaneIP,
	"pilot":      frameworkLanePilot,
	"routing":    frameworkLaneRouting,
	"system":     frameworkLaneSystem,
	"tunnels":    frameworkLaneTunnels,
	"wifi":       frameworkLaneWifi,
}

func frameworkNames() servedNames {
	var served servedNames
	for _, lane := range slices.Sorted(maps.Keys(frameworkLanes)) {
		served.resources = append(served.resources, frameworkLanes[lane].resources...)
		served.dataSources = append(served.dataSources, frameworkLanes[lane].dataSources...)
	}
	return served
}

func without(declared map[string]*schema.Resource, names []string) map[string]*schema.Resource {
	rest := maps.Clone(declared)
	for _, name := range names {
		delete(rest, name)
	}
	return rest
}
