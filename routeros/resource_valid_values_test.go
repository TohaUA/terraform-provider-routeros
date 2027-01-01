package routeros

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

func acceptsValue(t *testing.T, typeName, attribute, value string) bool {
	t.Helper()
	s := Provider().ResourcesMap[typeName].Schema[attribute]
	if element, ok := s.Elem.(*schema.Schema); ok {
		s = element
	}
	switch {
	case s.ValidateFunc != nil:
		_, errs := s.ValidateFunc(value, attribute)
		return len(errs) == 0
	case s.ValidateDiagFunc != nil:
		return !s.ValidateDiagFunc(value, cty.GetAttrPath(attribute)).HasError()
	}
	return true
}

// The values of issue #187. RouterOS 7.25.3 and 7.26rc4 refuse each value in refused.
func TestValidatorsFollowRouterOS(t *testing.T) {
	use := []string{"default", "no", "yes", "require", "required"}
	for _, tc := range []struct {
		typeName, attribute string
		accepted, refused   []string
	}{
		{"routeros_interface_vxlan", "group", []string{"239.1.1.1", "ff05::1", "FF05:0:0:0:0:0:0:1"}, []string{"IPv4", "IPv6"}},
		{"routeros_interface_vxlan", "dont_fragment", []string{"auto", "disabled", "enabled", "inherit"}, nil},
		{"routeros_capsman_channel", "extension_channel", []string{"Ce", "XX", "XXXX", "XXXXXXXX", "disabled"}, []string{"xx", "xxxx", "xxxxxxxx"}},
		{"routeros_capsman_configuration", "guard_interval", []string{"any", "long"}, []string{"any "}},
		{"routeros_interface_bonding", "arp", []string{"disabled", "enabled", "local-proxy-arp", "proxy-arp", "reply-only"}, nil},
		{"routeros_ppp_profile", "use_encryption", use, nil},
		{"routeros_ppp_profile", "use_ipv6", use, nil},
		{"routeros_ppp_profile", "use_mpls", use, nil},
		{"routeros_routing_ospf_interface_template", "type",
			[]string{"broadcast", "nbma", "ptp", "ptp-unnumbered", "ptmp", "ptmp-broadcast"}, []string{"virtual-link"}},
		{"routeros_ipv6_firewall_mangle", "action", []string{
			"accept", "add-dst-to-address-list", "add-src-to-address-list", "change-dscp", "change-hop-limit", "change-mss", "dnpt",
			"drop", "jump", "log", "mark-connection", "mark-packet", "mark-routing", "passthrough", "return", "set-priority",
			"sniff-pc", "sniff-tzsp", "snpt",
		}, []string{"change-ttl", "clear-df", "fasttrack-connection", "route", "strip-ipv4-options"}},
		{"routeros_interface_l2tp_client", "l2tp_proto_version", []string{"l2tpv2", "l2tpv3-ip", "l2tpv3-udp"}, []string{"l2tpv"}},
		{"routeros_ip_ipsec_peer", "exchange_mode", []string{"aggressive", "ike2", "main"}, []string{"base"}},
	} {
		t.Run(tc.typeName+"/"+tc.attribute, func(t *testing.T) {
			for _, value := range tc.accepted {
				if !acceptsValue(t, tc.typeName, tc.attribute, value) {
					t.Errorf("%q is refused", value)
				}
			}
			for _, value := range tc.refused {
				if acceptsValue(t, tc.typeName, tc.attribute, value) {
					t.Errorf("%q is accepted", value)
				}
			}
		})
	}
}

// The values of issue #187 for hardware. RouterOS 7.25.3 and 7.26rc4 with the wireless package refuse the values in refused, without
// a radio. No radio has shown the form that it returns. A virtual router has no menu for w60g and CRS: these values are from the manual.
func TestHardwareValidatorsFollowRouterOS(t *testing.T) {
	wireless, w60g := "routeros_interface_wireless", "routeros_interface_w60g"
	mcs := []string{"none", "mcs0-7", "mcs0-8", "mcs0-9", "mcs0-9,mcs0-8,none"}
	rates := []string{"1Mbps", "2Mbps", "5.5Mbps", "11Mbps"}
	bands := []string{"58320", "60480", "62640", "64800", "66000", "66960", "auto"}
	for _, tc := range []struct {
		typeName, attribute string
		accepted, refused   []string
	}{
		{wireless, "secondary_frequency", []string{"", "5180", "auto", "5180,5500"}, []string{"integer", "disabled"}},
		{wireless, "vht_basic_mcs", mcs, []string{"`mcs0-8`"}},
		{wireless, "vht_supported_mcs", mcs, []string{"`mcs0-8`"}},
		{wireless, "interworking_profile", []string{"disabled", "profile1", "enabled"}, nil}, // a profile can have the name enabled
		{wireless, "arp", []string{"disabled", "enabled", "local-proxy-arp", "proxy-arp", "reply-only"}, []string{"proxy"}},
		{wireless, "multicast_helper", []string{"default", "dhcp", "disabled", "full"}, nil},
		{wireless, "basic_rates_b", rates, []string{"5Mbps"}},
		{wireless, "supported_rates_b", rates, []string{"5Mbps"}},
		{wireless, "skip_dfs_channels", []string{"10min-cac", "all", "disabled"}, []string{"string"}},
		{w60g, "frequency", bands, nil},
		{w60g, "scan_list", bands, nil},
		// Nothing shows that RouterOS refuses protocols, which was the only value until now.
		{"routeros_interface_ethernet_switch_crs_ingress_vlan_translation", "protocol", []string{"length", "llc-bpdu", "2048", "protocols"}, nil},
	} {
		t.Run(tc.typeName+"/"+tc.attribute, func(t *testing.T) {
			for _, value := range tc.accepted {
				if !acceptsValue(t, tc.typeName, tc.attribute, value) {
					t.Errorf("%q is refused", value)
				}
			}
			for _, value := range tc.refused {
				if acceptsValue(t, tc.typeName, tc.attribute, value) {
					t.Errorf("%q is accepted", value)
				}
			}
		})
	}
}

// RouterOS returns one form for two spellings of a value. That must not plan a change, but another value must.
func TestValueReturnedInAnotherForm(t *testing.T) {
	vxlan := unsetConfig{"name": cty.StringVal("vxlan1"), "vni": cty.NumberIntVal(10)}
	profile := unsetConfig{"name": cty.StringVal("profile1")}
	for _, tc := range []struct {
		typeName, attribute, wire, configured, returned, other string
		required                                               unsetConfig
	}{
		{"routeros_interface_vxlan", "dont_fragment", "dont-fragment", "inherit", "auto", "enabled", vxlan},
		{"routeros_interface_vxlan", "group", "group", "FF05:0:0:0:0:0:0:1", "ff05::1", "ff05::2", vxlan},
		{"routeros_ppp_profile", "use_encryption", "use-encryption", "require", "required", "yes", profile},
		{"routeros_ppp_profile", "use_ipv6", "use-ipv6", "require", "required", "no", profile},
		{"routeros_ppp_profile", "use_mpls", "use-mpls", "require", "required", "default", profile},
	} {
		t.Run(tc.typeName+"/"+tc.attribute, func(t *testing.T) {
			forEachUnsetTransport(t, tc.typeName, func(t *testing.T, core *unsetCore) {
				config := func(value string) unsetConfig {
					c := unsetConfig{tc.attribute: cty.StringVal(value)}
					for name, v := range tc.required {
						c[name] = v
					}
					return c
				}
				core.apply(config(tc.configured))
				core.router.hand(MikrotikItem{tc.wire: tc.returned})
				core.wantNoChange(config(tc.configured))
				core.wantNoChange(config(tc.returned))

				core.apply(config(tc.other))
				if args, _ := core.router.lastSet(t); args[tc.wire] != tc.other {
					t.Errorf("the update sent %s=%q, want %q", tc.wire, args[tc.wire], tc.other)
				}
			})
		})
	}
}

func TestVxlanGroupIsRemovedWithItsInterface(t *testing.T) {
	forEachUnsetTransport(t, "routeros_interface_vxlan", func(t *testing.T, core *unsetCore) {
		without := unsetConfig{"name": cty.StringVal("vxlan1"), "vni": cty.NumberIntVal(10)}
		core.apply(unsetConfig{
			"name": cty.StringVal("vxlan1"), "vni": cty.NumberIntVal(10),
			"group": cty.StringVal("239.1.1.1"), "interface": cty.StringVal("ether1"),
		})
		core.apply(without)

		args, unset := core.router.lastSet(t)
		for _, name := range []string{"group", "interface"} {
			if value, ok := args[name]; ok || !slices.Contains(unset, name) {
				t.Errorf("the update sent %s=%q and unset %q", name, value, unset)
			}
		}
		core.wantNoChange(without)
	})
}

// Each step fails when the plan after the apply is not empty, so it also shows that the returned form plans no change.
func TestAccValidValues(t *testing.T) {
	type step struct{ config, attribute, returned string }
	ospf := `
resource "routeros_routing_ospf_instance" "values" {
  name = "valid-values"
}
resource "routeros_routing_ospf_area" "values" {
  name     = "valid-values"
  instance = routeros_routing_ospf_instance.values.name
}
`
	for _, tc := range []struct {
		typeName, menu  string
		wireless        bool
		required, other string
		steps           []step
	}{
		{typeName: "routeros_interface_vxlan", menu: "/interface/vxlan", required: "name = \"valid-values\"\nvni = 187", steps: []step{
			{`dont_fragment = "auto"`, "dont_fragment", "auto"},
			{`dont_fragment = "enabled"`, "dont_fragment", "enabled"},
			{`dont_fragment = "inherit"`, "dont_fragment", "auto"},
			{"interface = \"ether1\"\ngroup = \"239.1.1.1\"", "group", "239.1.1.1"},
			{"interface = \"ether1\"\ngroup = \"239.1.1.2\"", "group", "239.1.1.2"},
			{"interface = \"ether1\"\ngroup = \"FF05:0:0:0:0:0:0:1\"\nvteps_ip_version = \"ipv6\"", "group", "ff05::1"},
			{"", "group", ""},
		}},
		{typeName: "routeros_interface_bonding", menu: "/interface/bonding", required: "name = \"valid-values\"\nslaves = [\"ether3\", \"ether4\"]", steps: []step{
			{`arp = "local-proxy-arp"`, "arp", "local-proxy-arp"},
		}},
		{typeName: "routeros_ppp_profile", menu: "/ppp/profile", required: `name = "valid-values"`, steps: []step{
			{"use_encryption = \"required\"\nuse_ipv6 = \"required\"\nuse_mpls = \"required\"", "use_encryption", "required"},
			{"use_encryption = \"yes\"\nuse_ipv6 = \"yes\"\nuse_mpls = \"yes\"", "use_mpls", "yes"},
			{"use_encryption = \"require\"\nuse_ipv6 = \"require\"\nuse_mpls = \"require\"", "use_ipv6", "required"},
		}},
		{typeName: "routeros_routing_ospf_interface_template", menu: "/routing/ospf/interface-template", other: ospf,
			required: "area = routeros_routing_ospf_area.values.name\ninterfaces = [\"ether3\"]", steps: []step{
				{`type = "ptmp-broadcast"`, "type", "ptmp-broadcast"},
			}},
		{typeName: "routeros_ipv6_firewall_mangle", menu: "/ipv6/firewall/mangle", steps: []step{
			{"chain = \"prerouting\"\naction = \"drop\"\ndisabled = true", "action", "drop"},
			{"chain = \"prerouting\"\naction = \"change-hop-limit\"\ndisabled = true", "action", "change-hop-limit"},
			{"chain = \"prerouting\"\naction = \"dnpt\"\ndisabled = true", "action", "dnpt"},
			{"chain = \"postrouting\"\naction = \"snpt\"\ndisabled = true", "action", "snpt"},
		}},
		{typeName: "routeros_capsman_channel", menu: "/caps-man/channel", wireless: true, required: `name = "valid-values"`, steps: []step{
			{`extension_channel = "XX"`, "extension_channel", "XX"},
			{`extension_channel = "XXXX"`, "extension_channel", "XXXX"},
			{`extension_channel = "XXXXXXXX"`, "extension_channel", "XXXXXXXX"},
		}},
		{typeName: "routeros_capsman_configuration", menu: "/caps-man/configuration", wireless: true, required: `name = "valid-values"`, steps: []step{
			{`guard_interval = "any"`, "guard_interval", "any"},
		}},
	} {
		for _, name := range testNames {
			t.Run(tc.typeName+"/"+name, func(t *testing.T) {
				testAccPreCheck(t)
				testSetTransportEnv(t, name)
				if tc.wireless {
					skipWithoutWirelessPackage(t)
				}
				address := tc.typeName + ".values"
				var steps []resource.TestStep
				for _, s := range tc.steps {
					var row MikrotikItem
					check := resource.ComposeTestCheckFunc(
						testCheckResourceExists(address, tc.menu, &row),
						func(*terraform.State) error {
							if got := row[SnakeToKebab(s.attribute)]; got != s.returned {
								return fmt.Errorf("the router has %s = %q, want %q", s.attribute, got, s.returned)
							}
							return nil
						},
					)
					steps = append(steps, resource.TestStep{
						Config: fmt.Sprintf("%s%s\nresource %q \"values\" {\n%s\n%s\n}\n", providerConfig, tc.other, tc.typeName, tc.required, s.config),
						Check:  check,
					})
				}
				resource.Test(t, resource.TestCase{
					ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
					CheckDestroy:             testCheckResourceDestroy(tc.menu, tc.typeName),
					Steps:                    steps,
				})
			})
		}
	}
}

// Without a radio RouterOS only takes a virtual interface, with the ID *0 as its master. It stores these values, and has no
// secondary frequency, rates or MCS for such an interface.
func TestAccWirelessValuesOfAVirtualInterface(t *testing.T) {
	testAccPreCheck(t)
	skipWithoutWirelessPackage(t)
	client := configureTestAccClient(t)
	const profiles = "/interface/wireless/interworking-profiles"
	profile, err := CreateItem(context.Background(), MikrotikItem{"name": "tf-acc-profile"}, profiles, client)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := DeleteItem(&ItemId{Id, profile.GetID(Id)}, profiles, client); err != nil {
			t.Error(err)
		}
	})
	arguments := func(helper, profile string) string {
		return fmt.Sprintf(`
  name                 = "tf-acc-virtual"
  mode                 = "ap-bridge"
  master_interface     = "*0"
  mac_address          = "02:00:00:00:77:01"
  disabled             = true
  multicast_helper     = %q
  interworking_profile = %q`, helper, profile)
	}
	testAccSteps(t, providerConfig, "routeros_interface_wireless", "/interface/wireless", "name=tf-acc-virtual",
		accStep{arguments("dhcp", "tf-acc-profile"), MikrotikItem{"multicast-helper": "dhcp", "interworking-profile": "tf-acc-profile"}, ""},
		accStep{arguments("dhcp", "disabled") + "\n  arp = \"local-proxy-arp\"", MikrotikItem{"arp": "local-proxy-arp"}, ""},
		accStep{arguments("dhcp", "disabled") + "\n  arp = \"reply-only\"", MikrotikItem{"arp": "reply-only"}, ""},
		accStep{arguments("full", "disabled"), MikrotikItem{"multicast-helper": "full", "interworking-profile": "disabled"}, ""},
		accStep{arguments("dhcp", "disabled"), MikrotikItem{"multicast-helper": "dhcp"}, ""})
}

// CAPsMAN of the old wireless drivers is part of the optional wireless package.
func skipWithoutWirelessPackage(t *testing.T) {
	t.Helper()
	client, diags := NewClient(context.Background(), schema.TestResourceDataRaw(t, Provider().Schema, map[string]any{"insecure": true}))
	if diags.HasError() {
		t.Fatal(diags)
	}
	packages, err := ReadItemsFiltered([]string{"name=wireless"}, "/system/package", client.(Client))
	if err != nil {
		t.Fatal(err)
	}
	// After a check for updates, RouterOS also lists the packages that it could download.
	if !slices.ContainsFunc(*packages, func(row MikrotikItem) bool { return row["available"] != "true" }) {
		t.Skip("the wireless package is not installed")
	}
}
