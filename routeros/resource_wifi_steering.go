package routeros

import (
	"fmt"
	"math"
	"math/big"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
{
    ".id": "*1",
    "disabled": "false",
    "name": "steering1",
    "neighbor-group": "something",
    "rrm": "true",
    "wnm": "true"
}
*/

// https://manual.mikrotik.com/docs/cli-reference/interface/wifi/steering/
func ResourceWifiSteering() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/interface/wifi/steering"),
		MetaId:           PropId(Id),

		KeyComment:  PropCommentRw,
		KeyDisabled: PropDisabledRw,
		KeyName:     PropName("Name of the steering profile."),
		"neighbor_group": {
			Type:        schema.TypeList,
			Optional:    true,
			Elem:        &schema.Schema{Type: schema.TypeString},
			Description: "Neighbor group of potential roaming candidates.",
		},
		"probe_delay_2g": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "RouterOS property `2g-probe-delay`: whether a 2.4 GHz AP ignores the first probe requests of a client if its neighbor group has a 5 GHz AP." + removedWithoutEmpty + ".",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"rrm": {
			Type:        schema.TypeBool,
			Optional:    true,
			Description: "An option to enable sending 802.11k neighbor reports.",
		},
		"transition_request_count": steeringString("Number of unsolicited transition requests to a client: a number or `unlimited`.",
			validateWordOrNumber("unlimited", 0, math.MaxUint32-1), AlwaysPresentNotUserProvided),
		"transition_request_period": steeringString("Time between unsolicited transition requests to the same client, in whole seconds, for example `30s`.",
			validateParsed(parseWholeSeconds), sameWholeSeconds("0s")),
		"transition_threshold": {
			Type:             schema.TypeInt,
			Optional:         true,
			Description:      "Signal in dBm, for example `-80`. The AP suggests another AP to a client whose signal stays below it for `transition_threshold_time`." + removedWithoutEmpty + ".",
			ValidateFunc:     validation.IntBetween(math.MinInt32, math.MaxInt32),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"transition_threshold_time": steeringString("How long the signal of a client has to stay below `transition_threshold`, in whole seconds, for example `10s`.",
			validateParsed(parseWholeSeconds), sameWholeSeconds("0s")),
		"transition_time": steeringString("How long a client can stay below the threshold before the AP disconnects it: a time in whole seconds, `immediate` or `unlimited`. "+
			"RouterOS stores `0s` as `immediate`.",
			validation.Any(validation.StringInSlice([]string{"immediate", "unlimited"}, false), validateParsed(parseWholeSeconds)),
			sameWholeSeconds("immediate")),
		"wnm": {
			Type:        schema.TypeBool,
			Optional:    true,
			Description: "An option to enable sending 802.11v BSS transition management requests.",
		},
	}

	resSchema[MetaTransformSet] = PropTransformSet("probe_delay_2g:2g-probe-delay")
	resSchema[MetaSetUnsetFields] = PropSetUnsetFields("transition_request_count", "transition_request_period",
		"transition_threshold_time", "transition_time")

	return unsetWifiInputs(&schema.Resource{
		CreateContext: DefaultCreate(resSchema),
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: DefaultUpdate(resSchema),
		DeleteContext: DefaultDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema: resSchema,
	})
}

func steeringString(description string, validate schema.SchemaValidateFunc, same schema.SchemaDiffSuppressFunc) *schema.Schema {
	return &schema.Schema{
		Type:             schema.TypeString,
		Optional:         true,
		Description:      description + removedWithRecord,
		ValidateFunc:     validation.Any(validation.StringInSlice([]string{""}, false), validate),
		DiffSuppressFunc: same,
	}
}

// parseWholeSeconds refuses a fraction, which RouterOS cuts off, and the longest time, which it can take for `unlimited`.
func parseWholeSeconds(value string) (int64, error) {
	seconds, err := parseDuration(value)
	if err != nil {
		return 0, err
	}
	whole, accuracy := seconds.Int64()
	if accuracy != big.Exact || whole == maxDurationSeconds {
		return 0, fmt.Errorf("expected a time in whole seconds, shorter than %d seconds", int64(maxDurationSeconds))
	}
	return whole, nil
}

// sameWholeSeconds compares times. zero is what RouterOS prints for 0s.
func sameWholeSeconds(zero string) schema.SchemaDiffSuppressFunc {
	return func(k, old, new string, d *schema.ResourceData) bool {
		if AlwaysPresentNotUserProvided(k, old, new, d) {
			return true
		}
		if old == zero {
			old = "0s"
		}
		if new == zero {
			new = "0s"
		}
		oldSeconds, oldErr := parseWholeSeconds(old)
		newSeconds, newErr := parseWholeSeconds(new)
		return oldErr == nil && newErr == nil && oldSeconds == newSeconds
	}
}
