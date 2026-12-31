package routeros

import (
	"maps"
	"slices"
)

// servedNames are the names of a lane, or of all of them.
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
