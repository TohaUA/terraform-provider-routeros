package routeros

import (
	"fmt"
	"maps"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// RouterOS prints these values in another form than the configured one. The reported forms are those of 7.25.3 and 7.26rc4.
func TestOtherFormIsNoChange(t *testing.T) {
	for _, tc := range []struct {
		resource, attribute, configured, reported string
		same                                      bool
	}{
		{"routeros_ip_firewall_connection_tracking", "loose_tcp_tracking", "yes", "true", true},
		{"routeros_ip_firewall_connection_tracking", "loose_tcp_tracking", "no", "false", true},
		{"routeros_ip_firewall_connection_tracking", "loose_tcp_tracking", "yes", "false", false},
		{"routeros_ip_cloud", "update_time", "yes", "true", true},
		{"routeros_ip_cloud", "update_time", "no", "false", true},
		{"routeros_ip_cloud", "update_time", "no", "true", false},
		{"routeros_ip_cloud", "ddns_enabled", "true", "yes", true},
		{"routeros_ip_cloud", "ddns_enabled", "yes", "auto", false},
		{"routeros_ip_ipsec_peer", "address", "192.0.2.1", "192.0.2.1/32", true},
		{"routeros_ip_ipsec_peer", "address", "2001:db8::1", "2001:db8::1/128", true},
		{"routeros_ip_ipsec_peer", "address", "2001:DB8:0::2/128", "2001:db8::2/128", true},
		{"routeros_ip_ipsec_peer", "address", "192.0.2.1", "192.0.2.2/32", false},
		{"routeros_ip_ipsec_peer", "address", "192.0.2.0/24", "192.0.2.0/25", false},
		{"routeros_ip_ipsec_peer", "address", "vpn.example.com", "192.0.2.1/32", false},
		{"routeros_ip_ipsec_peer", "address", "vpn.example.com", "vpn.example.org", false},
		{"routeros_ip_dhcp_relay", "delay_threshold", "0s", "none", true},
		{"routeros_ip_dhcp_relay", "delay_threshold", "0", "none", true},
		{"routeros_ip_dhcp_relay", "delay_threshold", "500ms", "none", true},
		{"routeros_ip_dhcp_relay", "delay_threshold", "90s", "1m30s", true},
		{"routeros_ip_dhcp_relay", "delay_threshold", "1s", "none", false},
		{"routeros_ip_dhcp_relay", "delay_threshold", "none", "1s", false},
	} {
		for _, transport := range testNames {
			l := newLife(t, tc.resource, transport)
			config := l.config(requiredWith(l, tc.attribute, cty.StringVal(tc.configured)))
			if err := l.step(config); err != nil {
				t.Fatal(err)
			}
			l.router.rows[entryOf(l)][SnakeToKebab(tc.attribute)] = tc.reported
			if err := l.read(); err != nil {
				t.Fatal(err)
			}
			_, planned, _, err := l.plan(config)
			if err != nil {
				t.Fatal(err)
			}
			want := cty.StringVal(tc.configured)
			if tc.same {
				want = cty.StringVal(tc.reported)
			}
			if got := planned.GetAttr(tc.attribute); !got.RawEquals(want) {
				t.Errorf("%s %s = %q over %s, the router reports %q: the plan has %#v", tc.resource, tc.attribute, tc.configured, transport, tc.reported, got)
			}
		}
	}
}

// requiredWith returns values for the required arguments, and this one.
func requiredWith(l *life, attribute string, value cty.Value) map[string]cty.Value {
	arguments := map[string]cty.Value{}
	for name, s := range l.r.Schema {
		if s.Required {
			arguments[name], _, _ = samples(s, s.AttributeType())
		}
	}
	arguments[attribute] = value
	return arguments
}

// entryOf returns the ID of the entry of a life, also for a menu without entries.
func entryOf(l *life) string {
	if id := l.state.GetAttr("id").AsString(); l.router.rows[id] != nil {
		return id
	}
	return "*1"
}

// entriesAfter applies each configuration, and returns the entry on the router after it. The next plan has to be empty.
func entriesAfter(t *testing.T, l *life, configs ...map[string]cty.Value) (entries []MikrotikItem) {
	t.Helper()
	for _, arguments := range configs {
		config := l.config(arguments)
		if err := l.step(config); err != nil {
			t.Fatal(err)
		}
		if err := l.read(); err != nil {
			t.Fatal(err)
		}
		if action, _, _, err := l.plan(config); err != nil || action != "nothing" {
			t.Errorf("%#v: the next plan is %s, error %v", arguments, action, err)
		}
		entries = append(entries, maps.Clone(l.router.rows[entryOf(l)]))
	}
	return entries
}

// Every update without ddns_enabled sent an empty value, which RouterOS refuses.
func TestIpCloudWithoutDDNS(t *testing.T) {
	for _, transport := range testNames {
		l := newLife(t, "routeros_ip_cloud", transport)
		l.router.always = MikrotikItem{"ddns-enabled": "auto"}
		entriesAfter(t, l, map[string]cty.Value{"ddns_update_interval": cty.StringVal("10m")}, map[string]cty.Value{"ddns_update_interval": cty.StringVal("20m")})
		for _, set := range l.router.sets {
			if value, ok := set["ddns-enabled"]; ok && value != "auto" {
				t.Errorf("sent ddns-enabled=%q over %s", value, transport)
			}
		}
	}
}

// accStep is the arguments of a resource, and what the router has after the apply. The plan after it has to be empty.
type accStep struct {
	arguments string
	want      MikrotikItem
	not       string // a property that must not be false
}

func testAccSteps(t *testing.T, provider, typeName, menu, filter string, steps ...accStep) {
	t.Helper()
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			var filters []string
			if filter != "" {
				filters = []string{filter}
			}
			var test []resource.TestStep
			for _, step := range steps {
				test = append(test, resource.TestStep{
					Config: provider + "\nresource \"" + typeName + "\" \"test\" {\n" + step.arguments + "\n}\n",
					Check: func(state *terraform.State) error {
						if err := testAccMenuHas(menu, filters, step.want)(state); err != nil || step.not == "" {
							return err
						}
						if testAccMenuHas(menu, filters, MikrotikItem{step.not: "false"})(state) == nil {
							return fmt.Errorf("%s has %s = false", menu, step.not)
						}
						return nil
					},
				})
			}
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, transport)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps:                    test,
			})
		})
	}
}

func TestAccOtherFormIsNoChange(t *testing.T) {
	t.Run("loose_tcp_tracking", func(t *testing.T) {
		testAccSteps(t, providerConfig, "routeros_ip_firewall_connection_tracking", "/ip/firewall/connection/tracking", "",
			accStep{`loose_tcp_tracking = "no"`, MikrotikItem{"loose-tcp-tracking": "false"}, ""},
			accStep{`loose_tcp_tracking = "yes"`, MikrotikItem{"loose-tcp-tracking": "true"}, ""})
	})
	t.Run("ip_cloud", func(t *testing.T) {
		testAccSteps(t, providerConfig, "routeros_ip_cloud", "/ip/cloud", "",
			accStep{`update_time = "no"`, MikrotikItem{"update-time": "false"}, ""},
			accStep{`update_time = "yes"`, MikrotikItem{"update-time": "true"}, ""},
			accStep{"update_time = \"yes\"\nddns_update_interval = \"10m\"", MikrotikItem{"ddns-update-interval": "10m"}, ""},
			accStep{"", MikrotikItem{"ddns-enabled": "auto", "update-time": "true"}, ""})
	})
	t.Run("ipsec_peer", func(t *testing.T) {
		testAccSteps(t, providerConfig, "routeros_ip_ipsec_peer", "/ip/ipsec/peer", "name=other-form",
			accStep{"name = \"other-form\"\naddress = \"192.0.2.1\"", MikrotikItem{"address": "192.0.2.1/32"}, ""},
			accStep{"name = \"other-form\"\naddress = \"2001:DB8:0::2\"", MikrotikItem{"address": "2001:db8::2/128"}, ""},
			accStep{"name = \"other-form\"\naddress = \"192.0.2.0/24\"", MikrotikItem{"address": "192.0.2.0/24"}, ""})
	})
	t.Run("dhcp_relay", func(t *testing.T) {
		const relay = "name = \"other-form\"\ninterface = \"bridge\"\ndhcp_server = \"192.0.2.1\"\ndelay_threshold = "
		testAccSteps(t, providerConfig, "routeros_ip_dhcp_relay", "/ip/dhcp-relay", "name=other-form",
			accStep{relay + `"0s"`, MikrotikItem{"delay-threshold": "none"}, ""},
			accStep{relay + `"10s"`, MikrotikItem{"delay-threshold": "10s"}, ""},
			accStep{relay + `"0s"`, MikrotikItem{"delay-threshold": "none"}, ""})
	})
}
