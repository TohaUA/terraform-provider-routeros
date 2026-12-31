package main

import (
	"slices"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/terraform-routeros/terraform-provider-routeros/routeros"
)

// The export has the RouterOS name, the configuration needs the Terraform name, and the search for the ID the RouterOS name.
func TestImporterFindsRenamedAttributes(t *testing.T) {
	provider := routeros.NewProvider()
	for _, tc := range []struct{ export, attribute, search string }{
		{"/caps-man access-list add mac-address-mask=FF:FF:FF:00:00:00\n", "mac_mask", "mac-address-mask=FF:FF:FF:00:00:00"},
		{"/ip traffic-flow ipfix set ip-total-length=no\n", "ip_total_lenght", "ip-total-length=no"},
		{"/system leds add modem-signal-threshold=-91\n", "modem_signal_treshold", "modem-signal-threshold=-91"},
		// HCL has no names that start with a digit, so the value is only good for the search.
		{"/interface wifi interworking add name=test 3gpp-info-raw=0a0b\n", "", "3gpp-info-raw=0a0b"},
	} {
		t.Run(tc.search, func(t *testing.T) {
			var search []string
			text := generateHCL(tc.export, provider, func(_ string, filter, extra []string) string {
				search = slices.Concat(filter, extra)
				return "*1"
			}, "192.0.2.1", "admin")

			file, diags := hclsyntax.ParseConfig([]byte(text), "test.tf", hcl.Pos{Line: 1, Column: 1})
			if diags.HasErrors() {
				t.Fatalf("invalid HCL: %s\n%s", diags.Error(), text)
			}
			if !slices.Contains(search, tc.search) {
				t.Errorf("the ID search has %q, want %q", search, tc.search)
			}
			if tc.attribute == "" {
				return
			}
			for _, block := range file.Body.(*hclsyntax.Body).Blocks {
				if block.Type == "resource" && block.Body.Attributes[tc.attribute] == nil {
					t.Errorf("%s is not in the resource:\n%s", tc.attribute, text)
				}
			}
		})
	}
}
