package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// https://manual.mikrotik.com/docs/7.25/cli-reference/interface/ethernet/switch/rule/reset-counters-all/
func ResourceEthernetSwitchRuleResetCountersAll() *schema.Resource {
	return newAPI725Action("/interface/ethernet/switch/rule/reset-counters-all")
}
