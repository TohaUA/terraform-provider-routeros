package routeros

import (
	"context"
	"net/netip"
	"strings"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/customdiff"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

/*
[
  {
    ".id": "*1",
    "actual-interface": "ether1",
    "address": "fe80::5605:abff:fecd:1231/64",
    "advertise": "false",
    "disabled": "false",
    "dynamic": "true",
    "eui-64": "false",
    "from-pool": "",
    "interface": "ether1",
    "invalid": "false",
    "link-local": "true",
    "no-dad": "false"
  }
]
*/

// ResourceIPv6Address https://manual.mikrotik.com/docs/cli-reference/ipv6/address/
func ResourceIPv6Address() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/ipv6/address"),
		MetaId:           PropId(Id),

		"address": {
			Type:         schema.TypeString,
			Optional:     true,
			Computed:     true,
			ComputedWhen: []string{"from_pool"}, // and see CustomizeDiff
			Description: "IPv6 address. Using the eui_64 and from_pool options can transform the original address! " +
				"[See docs](https://manual.mikrotik.com/docs/cli-reference/ipv6/address/)",
			AtLeastOneOf: []string{"address", "from_pool"},
			DiffSuppressFunc: func(k, old, new string, d *schema.ResourceData) bool {
				if old == new {
					return true
				}

				if old == "" || new == "" {
					return false
				}

				if !strings.Contains(new, "/") {
					pool, before := rawConfigAttr(d.GetRawConfig(), "from_pool"), rawConfigAttr(d.GetRawState(), "from_pool")
					if pool.IsNull() {
						return isThe64Of(old, new, false)
					}
					// For another pool RouterOS must get the last part again, and not the address from the old pool.
					return pool.IsKnown() && pool.RawEquals(before) && isThe64Of(old, new, true)
				}

				return isCompletedFrom(old, new, mayBeSet(d, "eui_64"), mayBeSet(d, "from_pool"))
			},
		},
		"advertise": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "Whether to enable stateless address configuration. The prefix of that address is " +
				"automatically advertised to hosts using ICMPv6 protocol. The option is set by default for addresses " +
				"with prefix length 64.",
			DiffSuppressFunc: func(k, old, new string, d *schema.ResourceData) bool {
				return AlwaysPresentNotUserProvided(k, old, new, d) && !leaves64(d)
			},
		},
		"actual_interface": { // RO
			Type:         schema.TypeString,
			Computed:     true,
			ComputedWhen: []string{KeyInterface},
			Description:  "Name of the actual interface the logical one is bound to.",
		},
		"auto_link_local": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "If newly created address is manual link-local address this setting allows to override " +
				"dynamically created IPv6 link-local address.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyComment:  PropCommentRw,
		KeyDisabled: PropDisabledRw,
		KeyDynamic:  PropDynamicRo,
		"deprecated": {
			Type:        schema.TypeBool,
			Computed:    true,
			Description: "Whether address is deprecated",
		},
		"eui_64": {
			Type:        schema.TypeBool,
			Optional:    true,
			Description: "Whether to calculate EUI-64 address and use it as last 64 bits of the IPv6 address.",
		},
		"from_pool": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Name of the pool from which prefix will be taken to construct IPv6 address taking last part " +
				"of the address from address property.",
			AtLeastOneOf: []string{"address", "from_pool"},
		},
		"global": { // RO
			Type:         schema.TypeBool,
			Computed:     true,
			ComputedWhen: []string{"address", "from_pool"},
			Description:  "Whether address is global.",
		},
		KeyInterface: PropInterfaceRw,
		KeyInvalid:   computedWhen(PropInvalidRo, KeyInterface, KeyDisabled),
		"link_local": { //RO
			Type:         schema.TypeBool,
			Computed:     true,
			ComputedWhen: []string{"address", "from_pool"},
			Description:  "Whether address is link local.",
		},
		"no_dad": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "If set indicates that address is anycast address and Duplicate Address Detection should " +
				"not be performed.",
		},
		"slave": {
			Type:         schema.TypeBool,
			Computed:     true,
			ComputedWhen: []string{KeyInterface},
			Description:  "Whether address belongs to an interface which is a slave port to some other master interface",
		},
		KeyVrf: computedWhen(PropVrfRo, KeyInterface),
	}
	return &schema.Resource{
		CreateContext: DefaultCreate(resSchema),
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: DefaultUpdate(resSchema),
		DeleteContext: DefaultDelete(resSchema),
		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		// With EUI-64 the address has the MAC address of the interface, so it can change when EUI-64 is turned on and when the
		// interface changes. This is no ComputedWhen, because other resources refer to the address, and the router keeps it on a
		// move without EUI-64 and when EUI-64 is turned off. A configured prefix keeps the old address in the state until the next
		// refresh: Terraform accepts no unknown value for it.
		CustomizeDiff: customdiff.ComputedIf("address", func(_ context.Context, d *schema.ResourceDiff, _ interface{}) bool {
			changes := func(key string) bool { return d.HasChange(key) || !d.NewValueKnown(key) }
			return d.Id() != "" && (changes(KeyInterface) || changes("eui_64")) &&
				(d.Get("eui_64").(bool) || !d.NewValueKnown("eui_64")) && d.GetRawConfig().GetAttr("address").IsNull()
		}),

		Schema: resSchema,
	}
}

// leaves64 is true if the configured address has another prefix length than 64. RouterOS refuses such a change as long as it
// advertises the address, which it does on its own for a new /64. Without a length it takes 64, also with a pool of /60.
func leaves64(d *schema.ResourceData) bool {
	address := rawConfigAttr(d.GetRawConfig(), "address")
	if address.IsNull() || !address.IsKnown() {
		return false
	}
	_, length, ok := strings.Cut(address.AsString(), "/")
	return ok && length != "64"
}

// mayBeSet is true for an argument that the configuration sets, and for one that is not known yet. False counts as not set.
func mayBeSet(d *schema.ResourceData, name string) bool {
	value := rawConfigAttr(d.GetRawConfig(), name)
	return !value.IsNull() && (!value.IsKnown() || !schema.IsZero(value))
}

// isCompletedFrom says that reported is the configured address, or what RouterOS made from it:
//
//	eui_64:    "fc00:3::/64" -> "fc00:3::5c30:77ff:fe61:33ac/64"
//	from_pool: "::1/64"      -> "fc00:3::1/64"
func isCompletedFrom(reported, configured string, eui64, fromPool bool) bool {
	got, err := netip.ParsePrefix(reported)
	if err != nil {
		return false
	}
	want, err := netip.ParsePrefix(configured)
	if err != nil || got.Bits() != want.Bits() {
		return false
	}
	return got == want || eui64 && got.Masked() == want ||
		fromPool && want.Masked().Addr().IsUnspecified() && hostBits(got) == hostBits(want)
}

// hostBits returns the address with zeros for the prefix.
func hostBits(prefix netip.Prefix) [16]byte {
	host, network := prefix.Addr().As16(), prefix.Masked().Addr().As16()
	for i := range host {
		host[i] ^= network[i]
	}
	return host
}

// isThe64Of says that RouterOS made reported from an address without a prefix length. It takes 64: "fc00:3::1" -> "fc00:3::1/64". With
// a pool, the address has only the last 64 bits: "::1" -> "fc00:3::1/64".
func isThe64Of(reported, address string, fromPool bool) bool {
	prefix, err := netip.ParsePrefix(reported)
	if err != nil || prefix.Bits() != 64 {
		return false
	}
	host, err := netip.ParseAddr(address)
	if err != nil {
		return false
	}
	if prefix.Addr() == host {
		return true
	}
	got, want := prefix.Addr().As16(), host.As16()
	return fromPool && [8]byte(want[:8]) == [8]byte{} && [8]byte(got[8:]) == [8]byte(want[8:])
}
