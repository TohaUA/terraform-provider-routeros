package routeros

import (
	"maps"
	"regexp"
	"strconv"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
{
  ".id": "*1",
  "default": "true",
  "disabled": "false",
  "interface": "sfp1",
  "leds": "sfp-led",
  "type": "interface-activity"
}
*/

// https://manual.mikrotik.com/docs/cli-reference/system/leds/
func ResourceSystemLed() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/system/leds"),
		MetaId:           PropId(Id),
		MetaTransformSet: PropTransformSet("modem_signal_treshold: modem-signal-threshold"),

		KeyDefault:  PropDefaultRo,
		KeyDisabled: PropDisabledRw,
		"interface": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "An option to set the interface to which the LED is connected.",
			ValidateFunc:     validation.StringIsNotWhiteSpace,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"leds": {
			Type:        schema.TypeList,
			Optional:    true,
			Elem:        &schema.Schema{Type: schema.TypeString},
			Description: "An option to set the LED name.",
		},
		"modem_signal_treshold": {
			Type:             schema.TypeInt,
			Optional:         true,
			Description:      "Signal strength threshold of the modem, from -113 to -51 (RouterOS `modem-signal-threshold`). Not tested on a device with a LED.",
			ValidateFunc:     validation.IntBetween(-113, -51),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"type": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "An option to set the LED type.",
			ValidateFunc: validation.StringInSlice([]string{
				"align-down", "align-left", "align-right", "align-up", "ap-cap", "fan-fault", "flash-access",
				"interface-activity", "interface-receive", "interface-speed", "interface-speed-1G",
				"interface-speed-25G", "interface-status", "interface-transmit",
				"modem-signal", "modem-technology", "off", "on", "poe-fault", "poe-out",
				"wireless-signal-strength", "wireless-status",
			}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
	}

	return &schema.Resource{
		CreateContext: DefaultCreate(resSchema),
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: DefaultUpdate(resSchema),
		DeleteContext: DefaultDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema: resSchema,
	}
}

var ledThreshold = regexp.MustCompile(`^-?\d+`)

// normalizeLedRead takes only the number of modem-signal-threshold. No device has shown how RouterOS prints it, and with a unit, as in
// -91dBm, the read would fail. Without a number the property is left out.
func normalizeLedRead(item MikrotikItem, s map[string]*schema.Schema) MikrotikItem {
	const property = "modem-signal-threshold"
	value, present := item[property]
	if path, ok := s[MetaResourcePath]; !present || !ok || path.Default != "/system/leds" {
		return item
	}
	normalized := maps.Clone(item)
	normalized[property] = ledThreshold.FindString(value)
	if _, err := strconv.Atoi(normalized[property]); err != nil {
		delete(normalized, property)
	}
	return normalized
}
