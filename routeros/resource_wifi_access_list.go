package routeros

import (
	"context"
	"maps"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
{
    ".id": "*1",
    "action": "accept",
    "allow-signal-out-of-range": "always",
    "client-isolation": "true",
    "disabled": "false",
    "interface": "2ghz",
    "mac-address": "00:00:00:00:00:00",
    "mac-address-mask": "00:00:00:00:00:00",
    "passphrase": "password",
    "radius-accounting": "true",
    "signal-range": "-120..-85",
    "ssid-regexp": "something",
    "time": "6m-20m,sun,sat",
    "vlan-id": "none"
}
*/

// https://manual.mikrotik.com/docs/cli-reference/interface/wifi/access-list/
func ResourceWifiAccessList() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/interface/wifi/access-list"),
		MetaId:           PropId(Id),
		// Empty here on purpose. The update handler below skips `place_before`
		// on its own copy of this map; see the comment there.
		MetaSkipFields: PropSkipFields(),

		"action": {
			Type:         schema.TypeString,
			Optional:     true,
			Default:      "accept",
			Description:  "An action to take when a client matches.",
			ValidateFunc: validation.StringInSlice([]string{"accept", "reject", "query-radius"}, false),
		},
		"allow_signal_out_of_range": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "An option that permits the client's signal to be out of the range always or for some time interval.",
		},
		"client_isolation": {
			Type:        schema.TypeBool,
			Optional:    true,
			Description: "An option that specifies whether to deny forwarding data between clients connected to the same interface.",
		},
		KeyComment: PropCommentRw,
		"days": {
			Type:     schema.TypeSet,
			Optional: true,
			MinItems: 1,
			Elem: &schema.Schema{
				Type:         schema.TypeString,
				ValidateFunc: validation.StringInSlice([]string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}, false),
			},
			Description:      "Days of the week on which `time` matches: `sun`, `mon`, `tue`, `wed`, `thu`, `fri`, `sat`." + removedWithoutEmpty + ".",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyDisabled: PropDisabledRw,
		"interface": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Interface name to compare with an interface to which the client actually connects to.",
		},
		"last_logged_in": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Last time this client logged in.",
		},
		"last_logged_out": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Last time this client logged out.",
		},
		"mac_address": {
			Type:         schema.TypeString,
			Optional:     true,
			Description:  "MAC address of the client.",
			ValidateFunc: ValidationMacAddress,
		},
		"mac_address_mask": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "MAC address mask to apply when comparing clients' addresses.",
		},
		"match_count": {
			Type:        schema.TypeInt,
			Computed:    true,
			Description: "Number of times this entry was matched.",
		},
		"multi_passphrase_group": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Name of the multi-passphrase group for the matched clients, see `routeros_wifi_security_multi_passphrase`." +
				removedWithRecord,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyPlaceBefore: PropPlaceBefore,
		"passphrase": {
			Type:        schema.TypeString,
			Sensitive:   true,
			WriteOnly:   true,
			Optional:    true,
			Description: "PSK passphrase for the client if some PSK authentication algorithm is used. This is a write-only attribute (not stored in plan or state); increment `passphrase_wo_version` to update it.",
		},
		"passphrase_wo_version": PropWriteOnlyVersion("passphrase"),
		"radius_accounting": {
			Type:        schema.TypeBool,
			Optional:    true,
			Description: "An option that specifies if RADIUS traffic accounting should be used in case of RADIUS authentication of the client.",
		},
		"signal_range": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "The range in which the client signal must fall.",
		},
		"ssid_regexp": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "The regular expression to compare the actual SSID the client connects to.",
		},
		"time": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Time of the day when the rule is applicable.",
		},
		KeyVlanId: PropVlanIdRw("VLAN ID to use for VLAN tagging or `none`.", false),
	}

	resSchema[MetaSetUnsetFields] = PropSetUnsetFields("multi_passphrase_group")

	return unsetWifiInputs(&schema.Resource{
		CreateContext: DefaultCreate(resSchema),
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			// place_before only positions a new entry, so an update must not
			// send it. Skip it on a copy of the schema made for this call:
			// resSchema is shared by every invocation and Terraform applies
			// resources in parallel, so writing its skip list here made a
			// concurrent create drop place-before and land at the end of the list.
			s := maps.Clone(resSchema)
			s[MetaSkipFields] = PropSkipFields(KeyPlaceBefore)

			return ResourceUpdate(ctx, s, d, m)
		},
		DeleteContext: DefaultDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema: resSchema,
	})
}
