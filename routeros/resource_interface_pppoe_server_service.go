package routeros

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
  {
    ".id": "*1",
    "accept-untagged": "true",
    "authentication": "pap,chap,mschap1,mschap2",
    "default-profile": "default",
    "disabled": "true",
    "interface": "ether2",
    "invalid": "false",
    "keepalive-timeout": "10",
    "max-mru": "auto",
    "max-mtu": "auto",
    "max-sessions": "unlimited",
    "mrru": "disabled",
    "one-session-per-host": "false",
    "pado-delay": "0",
    "pppoe-over-vlan-range": "",
    "service-name": ""
  }
*/

// https://manual.mikrotik.com/docs/cli-reference/interface/pppoe-server/server/
//
// RouterOS ignores an unset in this menu. The defaults are those of a new server on RouterOS 7.25.3 and 7.26rc4, so that
// a removed argument goes back to them.
func ResourceInterfacePPPoEServerService() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/interface/pppoe-server/server"),
		MetaId:           PropId(Id),

		"accept_empty_service": {
			Type:        schema.TypeBool,
			Optional:    true,
			Default:     true,
			Description: "Accept a PADI message with an empty service name if no matching PPPoE service is available.",
		},
		"accept_untagged": {
			Type:        schema.TypeBool,
			Optional:    true,
			Default:     true,
			Description: "Accept untagged PPPoE packets on the interface when `pppoe_over_vlan_range` is set.",
		},
		"authentication": {
			Type:     schema.TypeSet,
			Optional: true,
			MinItems: 1,
			Elem: &schema.Schema{
				Type:         schema.TypeString,
				ValidateFunc: validation.StringInSlice([]string{"mschap2", "mschap1", "chap", "pap"}, false),
			},
			Description: "Authentication methods that the server accepts: `mschap2`, `mschap1`, `chap` and `pap`. A new server " +
				"accepts all of them. If you remove this argument, the router keeps the last value.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyComment: PropCommentRw,
		"default_profile": {
			Type:        schema.TypeString,
			Optional:    true,
			Default:     "default",
			Description: "The PPP profile for the tunnels.",
		},
		KeyDisabled: {
			Type:        schema.TypeBool,
			Optional:    true,
			Default:     true,
			Description: "Whether the server is disabled. RouterOS adds a new server disabled, so set `disabled = false` to start it.",
		},
		KeyInterface: {
			Type:        schema.TypeString,
			Required:    true,
			Description: "Interface that the clients are connected to.",
		},
		KeyInvalid: {
			Type:         schema.TypeBool,
			Computed:     true,
			ComputedWhen: []string{KeyDisabled}, // a server that was just enabled can be invalid for a moment
			Description:  "Whether RouterOS considers the server configuration invalid.",
		},
		"keepalive_timeout": {
			Type:     schema.TypeString,
			Optional: true,
			Default:  "10",
			Description: "Time in seconds, without a unit, after which the router starts to send keepalive packets every second. " +
				"A client that sends no traffic and no response for twice this time is disconnected. `disabled` or `0` turns the " +
				"keepalive packets off.",
			ValidateFunc:     validateWordOrNumber("disabled", 0, math.MaxInt32),
			DiffSuppressFunc: zeroPrintedAs("disabled"),
		},
		"max_mru": {
			Type:     schema.TypeString,
			Optional: true,
			Default:  "auto",
			Description: "Maximum Receive Unit: `auto` or 512..16384. The optimal value is the MTU of the interface reduced by 8, " +
				"so 1492 for a 1500-byte Ethernet link.",
			ValidateFunc: validateWordOrNumber("auto", 512, 16384),
		},
		"max_mtu": {
			Type:     schema.TypeString,
			Optional: true,
			Default:  "auto",
			Description: "Maximum Transmission Unit: `auto` or 512..16384. The optimal value is the MTU of the interface reduced " +
				"by 8, so 1492 for a 1500-byte Ethernet link.",
			ValidateFunc: validateWordOrNumber("auto", 512, 16384),
		},
		"max_sessions": {
			Type:             schema.TypeString,
			Optional:         true,
			Default:          "unlimited",
			Description:      "Maximum number of clients that the server accepts: `unlimited` or a number. `0` is the same as `unlimited`.",
			ValidateFunc:     validateWordOrNumber("unlimited", 0, math.MaxUint32),
			DiffSuppressFunc: zeroPrintedAs("unlimited"),
		},
		"mrru": {
			Type:     schema.TypeString,
			Optional: true,
			Default:  "disabled",
			Description: "Maximum packet size that can be received on the link: `disabled` or 1500..16384. A packet that is bigger " +
				"than the tunnel MTU is split into multiple packets, so that full-size IP or Ethernet packets can be sent over the " +
				"tunnel.",
			ValidateFunc: validateWordOrNumber("disabled", 1500, 16384),
		},
		"one_session_per_host": {
			Type:     schema.TypeBool,
			Optional: true,
			Default:  false,
			Description: "Allow only one session per host, determined by the MAC address. If a host starts a new session, the old " +
				"one is closed.",
		},
		"pado_delay": {
			Type:         schema.TypeInt,
			Optional:     true,
			Default:      0,
			Description:  "Delay in milliseconds before the PADO response: 0..10000.",
			ValidateFunc: validation.IntBetween(0, 10000),
		},
		"pppoe_over_vlan_range": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "VLAN IDs of the 802.1Q tagged packets that the server accepts, as IDs and ranges separated by commas. " +
				"For example: `100-115,120,122,128-130`. The server replies on the same VLAN. Untagged packets are accepted too, " +
				"unless `accept_untagged` is `false`. On a VLAN interface this gives a QinQ setup, where the inner VLAN tag should be 802.1Q.",
			ValidateFunc: validateParsed(normalizeVLANRanges),
			DiffSuppressFunc: func(_, old, new string, _ *schema.ResourceData) bool {
				normalized, err := normalizeVLANRanges(new)
				return err == nil && normalized == old
			},
		},
		"service_name": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "The PPPoE service name. The server accepts a client whose PADI message has this service name. An " +
				"interface can have several servers with different service names.",
		},
	}

	read := DefaultRead(resSchema)

	return &schema.Resource{
		Description: "Manages a PPPoE server, an entry of `/interface/pppoe-server/server`. To give the connection of a user a " +
			"fixed interface name, use `routeros_interface_pppoe_server`.",
		CreateContext: DefaultCreate(resSchema),
		ReadContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			// RouterOS prints this property only while it is `no`.
			if err := d.Set("accept_empty_service", true); err != nil {
				return diag.FromErr(err)
			}
			return read(ctx, d, m)
		},
		UpdateContext: DefaultUpdate(resSchema),
		DeleteContext: DefaultDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema: resSchema,
	}
}

// validateWordOrNumber accepts word or a number, written as RouterOS prints it.
func validateWordOrNumber(word string, minimum, maximum uint64) func(interface{}, string) ([]string, []error) {
	return validateParsed(func(value string) (string, error) {
		number, err := strconv.ParseUint(value, 10, 64)
		if value != word && (err != nil || number < minimum || number > maximum || strconv.FormatUint(number, 10) != value) {
			return "", fmt.Errorf("expected %q or a number from %d to %d, got %q", word, minimum, maximum, value)
		}
		return value, nil
	})
}

// zeroPrintedAs suppresses the difference between a configured 0 and the word that RouterOS prints for it.
func zeroPrintedAs(word string) schema.SchemaDiffSuppressFunc {
	return func(_, old, new string, _ *schema.ResourceData) bool { return old == word && new == "0" }
}

var reVLANRange = regexp.MustCompile(`^ *(\+?(?:0x[0-9a-fA-F]+|\d+))(?:- *(\+?(?:0x[0-9a-fA-F]+|\d+)))?$`)

// normalizeVLANRanges writes VLAN IDs and ranges as RouterOS prints them: "100-115, 7-7" becomes "100-115,7". The order,
// overlaps and repetitions stay. RouterOS reads 010 as the octal 8 and skips empty items.
func normalizeVLANRanges(value string) (string, error) {
	var ranges []string
	for _, item := range strings.Split(value, ",") {
		if item == "" {
			continue
		}
		match := reVLANRange.FindStringSubmatch(item)
		if match == nil {
			return "", fmt.Errorf("expected VLAN IDs and ranges such as 100-115,120, got %q", item)
		}
		if match[2] == "" {
			match[2] = match[1]
		}
		first, firstErr := strconv.ParseInt(match[1], 0, 64)
		last, lastErr := strconv.ParseInt(match[2], 0, 64)
		if firstErr != nil || lastErr != nil || first < 1 || last > 4094 || first > last {
			return "", fmt.Errorf("expected VLAN IDs from 1 to 4094, the smaller one first, got %q", item)
		}
		normalized := strconv.FormatInt(first, 10)
		if last != first {
			normalized += "-" + strconv.FormatInt(last, 10)
		}
		ranges = append(ranges, normalized)
	}

	return strings.Join(ranges, ","), nil
}
