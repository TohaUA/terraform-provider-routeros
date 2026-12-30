package routeros

import (
	"context"
	"errors"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

const wifiSnifferNoSettings = "`/interface/wifi/sniffer` is a RouterOS command that captures Wi-Fi frames, not a menu with " +
	"settings. There are no settings to change, read or import, so this resource cannot work"

const wifiSnifferDeprecated = wifiSnifferNoSettings + ". Remove it from the configuration: Terraform then only takes it out of " +
	"the state and sends nothing to the router."

// ResourceWifiSniffer keeps an existing state readable and removable. It never sends a command.
// https://manual.mikrotik.com/docs/7.25/cli-reference/interface/wifi/sniffer/
func ResourceWifiSniffer() *schema.Resource {
	r := newAPI725Resource("/interface/wifi/sniffer", "singleton")
	r.Description = "**Deprecated.** " + wifiSnifferDeprecated +
		" [CLI reference](https://manual.mikrotik.com/docs/7.25/cli-reference/interface/wifi/sniffer/)."
	r.DeprecationMessage = wifiSnifferDeprecated

	r.CreateContext = func(context.Context, *schema.ResourceData, any) diag.Diagnostics {
		return diag.Errorf(wifiSnifferNoSettings)
	}
	r.UpdateContext = func(_ context.Context, d *schema.ResourceData, _ any) diag.Diagnostics {
		d.Partial(true) // no read corrects the state after the failure
		return diag.Errorf(wifiSnifferNoSettings)
	}
	r.ReadContext = schema.NoopContext
	r.DeleteContext = schema.NoopContext
	r.Importer.StateContext = func(context.Context, *schema.ResourceData, any) ([]*schema.ResourceData, error) {
		return nil, errors.New(wifiSnifferNoSettings)
	}

	return r
}
