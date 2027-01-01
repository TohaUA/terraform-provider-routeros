package routeros

import (
	"math"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// ResourceWifiNetwork manages /interface/wifi/network on RouterOS 7.25.1+.
// https://manual.mikrotik.com/docs/7.25/cli-reference/interface/wifi/network/
func ResourceWifiNetwork() *schema.Resource {
	r := newAPI725Resource("/interface/wifi/network", "list")
	r.Schema["datapath_batman_adv"] = batmanAdv()
	// The reference calls it a number, but RouterOS also has the word.
	count := r.Schema["steering_transition_request_count"]
	count.Type, count.ValidateFunc = schema.TypeString, validateWordOrNumber("unlimited", 0, math.MaxUint32-1)
	count.Description = "Number of unsolicited transition requests to a client: a number or `unlimited`."
	r.Schema[MetaSetUnsetFields] = PropSetUnsetFields("datapath_batman_adv")
	addTransforms(r.Schema, "datapath_batman_adv:datapath.batman-adv")
	r.CustomizeDiff = require726CustomizeDiff("datapath_batman_adv")
	return unsetWifiInputs(r)
}
