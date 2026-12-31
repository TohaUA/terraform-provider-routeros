package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

func ResourceWifiRadioSettings() *schema.Resource {
	r := newAPI725Resource("/interface/wifi/radio/settings", "singleton")
	r.Schema["wifi_band"].ValidateFunc = validation.Any(validation.StringInSlice([]string{""}, false), r.Schema["wifi_band"].ValidateFunc)
	r.Schema[MetaSetUnsetFields] = PropSetUnsetFields("wifi_band", "default_country")
	r.Schema["default_country"] = &schema.Schema{
		Type:     schema.TypeString,
		Optional: true,
		Description: "Regulatory domain for radios whose master interface has no country set, for example " +
			"`Netherlands`. Requires RouterOS 7.26 or later." + removedWithRecord,
		DiffSuppressFunc: AlwaysPresentNotUserProvided,
	}
	r.CustomizeDiff = require726CustomizeDiff("default_country")
	return unsetRemoved(protectWifi7Inputs(r, []string{"external_antenna", "wifi_band", "default_country"}))
}
