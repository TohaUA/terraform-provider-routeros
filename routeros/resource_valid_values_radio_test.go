package routeros

import (
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// The values of issue #187 for wireless, w60g and CRS hardware. The refused values of routeros_interface_wireless are refused by
// RouterOS 7.25.3 and 7.26rc4 too. Virtual routers have no menu for the other two resources.
func TestHardwareValidatorsFollowRouterOS(t *testing.T) {
	wireless, w60g := "routeros_interface_wireless", "routeros_interface_w60g"
	mcs := []string{"none", "mcs0-7", "mcs0-8", "mcs0-9", "mcs0-9,mcs0-8,none"}
	bands := []string{"58320", "60480", "62640", "64800", "66000", "66960", "auto"}
	for _, tc := range []struct {
		typeName, attribute string
		accepted, refused   []string
	}{
		{wireless, "secondary_frequency", []string{"", "5180", "auto", "5180,5500"}, []string{"integer", "disabled"}},
		{wireless, "vht_basic_mcs", mcs, []string{"`mcs0-8`"}},
		{wireless, "vht_supported_mcs", mcs, []string{"`mcs0-8`"}},
		{wireless, "interworking_profile", []string{"disabled", "profile1", "enabled"}, nil}, // a profile can have the name enabled
		{wireless, "multicast_helper", []string{"default", "dhcp", "disabled", "full"}, nil},
		{wireless, "basic_rates_b", []string{"1Mbps", "2Mbps", "5.5Mbps", "11Mbps"}, []string{"5Mbps"}},
		{wireless, "skip_dfs_channels", []string{"10min-cac", "all", "disabled"}, []string{"string"}},
		{w60g, "frequency", bands, nil},
		{w60g, "scan_list", bands, nil},
		{"routeros_interface_ethernet_switch_crs_ingress_vlan_translation", "protocol", []string{"length", "llc-bpdu", "2048", "protocols"}, nil},
	} {
		t.Run(tc.typeName+"/"+tc.attribute, func(t *testing.T) {
			s := Provider().ResourcesMap[tc.typeName].Schema[tc.attribute]
			if element, ok := s.Elem.(*schema.Schema); ok {
				s = element
			}
			accepts := func(value string) bool {
				if s.ValidateFunc != nil {
					_, errs := s.ValidateFunc(value, tc.attribute)
					return len(errs) == 0
				}
				return s.ValidateDiagFunc == nil || !s.ValidateDiagFunc(value, cty.GetAttrPath(tc.attribute)).HasError()
			}
			for _, value := range tc.accepted {
				if !accepts(value) {
					t.Errorf("%q is refused", value)
				}
			}
			for _, value := range tc.refused {
				if accepts(value) {
					t.Errorf("%q is accepted", value)
				}
			}
		})
	}
}
