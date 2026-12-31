package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
	{
	  ".id": "*1",
	  "band": "2ghz-b",
	  "control-channel-width": "5mhz",
	  "extension-channel": "disabled",
	  "frequency": "2112",
	  "name": "channel1",
	  "reselect-interval": "10m",
	  "save-selected": "true",
	  "secondary-frequency": "disabled",
	  "skip-dfs-channels": "true",
	  "tx-power": "-20"
	}
*/

// https://manual.mikrotik.com/docs/cli-reference/caps-man/channel/
func ResourceCapsManChannel() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/caps-man/channel"),
		MetaId:           PropId(Id),

		"band": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Define operational radio frequency band and mode taken from hardware capability of wireless card.",
			ValidateFunc: validation.StringInSlice([]string{"2ghz-b", "2ghz-b/g", "2ghz-b/g/n", "2ghz-g/n", "2ghz-onlyg", "2ghz-onlyn",
				"5ghz-a", "5ghz-a/n", "5ghz-a/n/ac", "5ghz-n/ac", "5ghz-onlyac", "5ghz-onlyn"}, false),
		},
		KeyComment: PropCommentRw,
		"control_channel_width": {
			Type:         schema.TypeString,
			Optional:     true,
			Description:  "Control channel width.",
			ValidateFunc: validation.StringInSlice([]string{"5mhz", "10mhz", "20mhz", "40mhz-turbo"}, false),
		},
		"extension_channel": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Extension channel configuration. (E.g. Ce = extension channel is above Control channel, " +
				"eC = extension channel is below Control channel)",
			ValidateFunc: validation.StringInSlice([]string{"Ce", "Ceee", "Ceeeeeee", "eC", "eCee", "eCeeeeee",
				"eeCe", "eeCeeeee", "eeeC", "eeeCeeee", "eeeeCeee", "eeeeeCee", "eeeeeeCe", "eeeeeeeC",
				"XX", "XXXX", "XXXXXXXX", "disabled"}, false),
		},
		"frequency": {
			Type:     schema.TypeList,
			Optional: true,
			Elem: &schema.Schema{
				Type: schema.TypeInt,
			},
			Description: "Channel frequency value in MHz on which AP will operate. If left blank, CAPsMAN will " +
				"automatically determine the best frequency that is least occupied.",
		},
		KeyName: PropNameForceNewRw,
		"reselect_interval": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "The interval after which the least occupied frequency is chosen, can be defined as a random " +
				"interval, ex. as '30m..60m'. Works only if channel.frequency is left blank.",
			// We may need to write a custom DiffSuppressFunc.
			// DiffSuppressFunc: TimeEquall, not for time ranges
		},
		"save_selected": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "If channel frequency is chosen automatically and channel.reselect-interval is used, then " +
				"saves the last picked frequency.",
		},
		"secondary_frequency": {
			Type:     schema.TypeList,
			Optional: true,
			Elem: &schema.Schema{
				Type: schema.TypeString,
			},
			Description: "Specifies the second frequency that will be used for 80+80MHz configuration. " +
				"Set it to `disabled` in order to disable 80+80MHz capability.",
		},
		"skip_dfs_channels": {
			Type:        schema.TypeBool,
			Optional:    true,
			Description: "If channel.frequency is left blank, the selection will skip DFS channels.",
		},
		"tx_power": {
			Type:     schema.TypeInt,
			Optional: true,
			Description: "TX  Power for CAP interface (for the whole interface not for individual  chains) in dBm. " +
				"It is not possible to set higher than allowed by country  regulations or interface. By " +
				"default max allowed by country or  interface is used.",
			ValidateFunc: validation.IntBetween(-30, 40),
		},
		"width": {
			Type:        schema.TypeString,
			Optional:    true,
			Deprecated:  "The RouterOS 7.25 reference does not have this property. Use control_channel_width instead.",
			Description: "RouterOS 7.25 documents no such property for a CAPsMAN channel. Use `control_channel_width`.",
		},
	}

	return &schema.Resource{
		CreateContext: DefaultCreate(resSchema),
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: updateWithoutRemoved(resSchema),
		DeleteContext: DefaultDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema:        resSchema,
		SchemaVersion: 2,
	}
}
