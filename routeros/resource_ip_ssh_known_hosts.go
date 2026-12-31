package routeros

import (
	"context"
	"net/netip"
	"strings"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// ResourceIpSSHKnownHost manages /ip/ssh/known-hosts on RouterOS 7.25.1+.
// https://manual.mikrotik.com/docs/7.25/cli-reference/ip/ssh/known-hosts/
func ResourceIpSSHKnownHost() *schema.Resource {
	r := newAPI725Resource("/ip/ssh/known-hosts", "list")
	find := r.Importer.StateContext
	r.Importer.StateContext = func(ctx context.Context, d *schema.ResourceData, m interface{}) ([]*schema.ResourceData, error) {
		// RouterOS prints an IPv4 host as it is, but finds it only as an IPv6 address.
		if host, ok := strings.CutPrefix(d.Id(), "host="); ok {
			if address, err := netip.ParseAddr(host); err == nil && address.Is4() {
				d.SetId("host=::ffff:" + host)
			}
		}
		return find(ctx, d, m)
	}
	return r
}
