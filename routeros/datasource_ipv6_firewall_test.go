package routeros

import (
	"context"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

const testDatasourceIPv6Firewall = "data.routeros_ipv6_firewall.fw"

func TestAccDatasourceIPv6FirewallTest_basic(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{
					{
						Config: testAccDatasourceIPv6FirewallConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testDatasourceIPv6Firewall),
						),
					},
				},
			})

		})
	}
}

// Each block reads its own menu, alone and next to the others.
func TestDatasourceIPv6FirewallBlocks(t *testing.T) {
	rule := func(id, chain, action string) MikrotikItem {
		return MikrotikItem{
			".id": id, "action": action, "bytes": "0", "chain": chain, "disabled": "false", "dynamic": "false",
			"invalid": "false", "log": "false", "log-prefix": "", "packets": "0",
		}
	}
	menus := map[string][]MikrotikItem{
		"/ipv6/firewall/filter": {rule("*1", "input", "drop"), rule("*2", "forward", "accept")},
		"/ipv6/firewall/mangle": {rule("*3", "prerouting", "mark-packet"), rule("*4", "forward", "accept")},
		"/ipv6/firewall/nat":    {rule("*5", "srcnat", "masquerade"), rule("*6", "dstnat", "accept")},
	}
	filter := func(chain string) []any {
		return []any{map[string]any{KeyFilter: map[string]any{"chain": chain}}}
	}

	for name, tc := range map[string]struct {
		config map[string]any
		want   map[string][]string // the IDs that each block returns
	}{
		"mangle":        {map[string]any{"mangle": filter("prerouting")}, map[string][]string{"mangle": {"*3"}}},
		"nat":           {map[string]any{"nat": filter("srcnat")}, map[string][]string{"nat": {"*5"}}},
		"two of a kind": {map[string]any{"nat": append(filter("dstnat"), filter("srcnat")...)}, map[string][]string{"nat": {"*6", "*5"}}},
		"all": {
			map[string]any{"mangle": []any{map[string]any{}}, "nat": []any{map[string]any{}}, "rules": filter("input")},
			map[string][]string{"mangle": {"*3", "*4"}, "nat": {"*5", "*6"}, "rules": {"*1"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			testTransports(t, func(t *testing.T, transport string) {
				provider := NewProvider()
				newTestTerraform(t, transport, provider, menus)

				d := schema.TestResourceDataRaw(t, DatasourceIPv6Firewall().Schema, tc.config)
				if diags := datasourceIPv6FirewallFilterRead(context.Background(), d, provider.Meta()); len(diags) > 0 {
					t.Fatalf("the read returned %v", diags)
				}
				for _, block := range []string{"mangle", "nat", "rules"} {
					var got []string
					for _, row := range d.Get(block).([]any) {
						got = append(got, row.(map[string]any)["id"].(string))
					}
					if !slices.Equal(got, tc.want[block]) {
						t.Errorf("%s has the rules %q, want %q", block, got, tc.want[block])
					}
				}
			})
		})
	}
}

// RouterOS allows a "!" in front of these numbers. One such rule must not make the whole read fail.
func TestDatasourceIPv6FirewallNegatedNumbers(t *testing.T) {
	row := MikrotikItem{".id": "*1", "dscp": "!10", "ingress-priority": "!1", "priority": "!2"}
	testTransports(t, func(t *testing.T, transport string) {
		provider := NewProvider()
		newTestTerraform(t, transport, provider, map[string][]MikrotikItem{"/ipv6/firewall/mangle": {row}, "/ipv6/firewall/nat": {row}})

		d := schema.TestResourceDataRaw(t, DatasourceIPv6Firewall().Schema, map[string]any{
			"mangle": []any{map[string]any{}}, "nat": []any{map[string]any{}},
		})
		if diags := datasourceIPv6FirewallFilterRead(context.Background(), d, provider.Meta()); len(diags) > 0 {
			t.Fatalf("the read returned %v", diags)
		}
		for attribute, want := range map[string]string{"dscp": "!10", "ingress_priority": "!1", "priority": "!2"} {
			for _, block := range []string{"mangle", "nat"} {
				if got := d.Get(block + ".0." + attribute); got != want {
					t.Errorf("%s.%s = %v, want %s", block, attribute, got, want)
				}
			}
		}
	})
}

func TestDatasourceIPv6FirewallManglePrefixAndHopLimit(t *testing.T) {
	row := MikrotikItem{".id": "*1", "src-prefix": "fd00:1::/48", "dst-prefix": "2001:db8:1::/48", "hop-limit": "less-than:64", "new-hop-limit": "set:64"}
	testTransports(t, func(t *testing.T, transport string) {
		provider := NewProvider()
		newTestTerraform(t, transport, provider, map[string][]MikrotikItem{"/ipv6/firewall/mangle": {row}})

		d := schema.TestResourceDataRaw(t, DatasourceIPv6Firewall().Schema, map[string]any{"mangle": []any{map[string]any{}}})
		if diags := datasourceIPv6FirewallFilterRead(context.Background(), d, provider.Meta()); len(diags) > 0 {
			t.Fatalf("the read returned %v", diags)
		}
		for _, property := range []string{"src-prefix", "dst-prefix", "hop-limit", "new-hop-limit"} {
			if got := d.Get("mangle.0." + KebabToSnake(property)); got != row[property] {
				t.Errorf("%s = %v, want %s", property, got, row[property])
			}
		}
	})
}

func TestDatasourceIPv6FirewallNeedsABlock(t *testing.T) {
	d := schema.TestResourceDataRaw(t, DatasourceIPv6Firewall().Schema, nil)
	if diags := datasourceIPv6FirewallFilterRead(context.Background(), d, nil); !diags.HasError() {
		t.Error("a data source without a block returned no error")
	}
}

func TestAccDatasourceIPv6FirewallMangleAndNat(t *testing.T) {
	const rules = `
resource "routeros_ipv6_firewall_mangle" "test" {
  chain           = "prerouting"
  action          = "mark-packet"
  new_packet_mark = "tf-acc-v6"
  comment         = "tf-acc-v6-mangle"
  dscp            = 10
  disabled        = true
}

resource "routeros_ipv6_firewall_mangle" "npt" {
  chain      = "postrouting"
  action     = "snpt"
  src_prefix = "fd00:1::/48"
  dst_prefix = "2001:db8:1::/48"
  comment    = "tf-acc-v6-npt"
  disabled   = true
}

resource "routeros_ipv6_firewall_mangle" "hop_limit" {
  chain         = "postrouting"
  action        = "change-hop-limit"
  hop_limit     = "less-than:64"
  new_hop_limit = "set:64"
  comment       = "tf-acc-v6-hop-limit"
  disabled      = true
}

resource "routeros_ipv6_firewall_nat" "test" {
  chain    = "srcnat"
  action   = "masquerade"
  comment  = "tf-acc-v6-nat"
  disabled = true
}
`
	const mangle = `
  mangle {
    filter = { comment = routeros_ipv6_firewall_mangle.test.comment }
  }
  mangle {
    filter = { comment = routeros_ipv6_firewall_mangle.npt.comment }
  }
  mangle {
    filter = { comment = routeros_ipv6_firewall_mangle.hop_limit.comment }
  }
`
	const nat = `
  nat {
    filter = { comment = routeros_ipv6_firewall_nat.test.comment }
  }
`
	config := func(blocks string) string {
		return providerConfig + rules + `data "routeros_ipv6_firewall" "fw" {` + blocks + "}\n"
	}
	hasMangle := resource.ComposeTestCheckFunc(
		resource.TestCheckResourceAttr(testDatasourceIPv6Firewall, "mangle.#", "3"),
		resource.TestCheckResourceAttrPair(testDatasourceIPv6Firewall, "mangle.0.id", "routeros_ipv6_firewall_mangle.test", "id"),
		resource.TestCheckResourceAttr(testDatasourceIPv6Firewall, "mangle.0.new_packet_mark", "tf-acc-v6"),
		resource.TestCheckResourceAttr(testDatasourceIPv6Firewall, "mangle.0.disabled", "true"),
		resource.TestCheckResourceAttr(testDatasourceIPv6Firewall, "mangle.1.src_prefix", "fd00:1::/48"),
		resource.TestCheckResourceAttr(testDatasourceIPv6Firewall, "mangle.1.dst_prefix", "2001:db8:1::/48"),
		resource.TestCheckResourceAttr(testDatasourceIPv6Firewall, "mangle.2.hop_limit", "less-than:64"),
		resource.TestCheckResourceAttr(testDatasourceIPv6Firewall, "mangle.2.new_hop_limit", "set:64"),
	)
	hasNat := resource.ComposeTestCheckFunc(
		resource.TestCheckResourceAttr(testDatasourceIPv6Firewall, "nat.#", "1"),
		resource.TestCheckResourceAttrPair(testDatasourceIPv6Firewall, "nat.0.id", "routeros_ipv6_firewall_nat.test", "id"),
		resource.TestCheckResourceAttr(testDatasourceIPv6Firewall, "nat.0.action", "masquerade"),
	)
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{
					{Config: config(mangle), Check: hasMangle},
					{Config: config(nat), Check: hasNat},
					{Config: config(mangle + nat + "  rules {}\n"), Check: resource.ComposeTestCheckFunc(hasMangle, hasNat)},
				},
			})
		})
	}
}

func testAccDatasourceIPv6FirewallConfig() string {
	return providerConfig + `
data "routeros_ipv6_firewall" "fw" {
  rules {}
}
`
}
