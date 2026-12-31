package routeros

import (
	"context"
	"strings"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
  {
    ".id": "*1",
    ".nextid": "*FFFFFFFF",
    "action": "lookup",
    "disabled": "false",
    "dst-address": "2.2.2.0/24",
    "inactive": "false",
    "interface": "bridge1",
    "routing-mark": "main",
    "src-address": "1.1.1.1/32",
    "table": "main"
  }
*/

// https://manual.mikrotik.com/docs/cli-reference/routing/rule/
func ResourceRoutingRule() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/routing/rule"),
		MetaId:           PropId(Id),

		"action": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "An action to take on the matching packet:\n  * drop - silently drop the packet.\n  * lookup - perform a " +
				"lookup in routing tables.\n  * lookup-only-in-table - perform lookup only in the specified routing table " +
				"(see table parameter).\n  * unreachable - generate ICMP unreachable message and send it back to the source.",
			ValidateFunc:     validation.StringInSlice([]string{"drop", "lookup", "lookup-only-in-table", "unreachable"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyComment: PropCommentRw,
		"dst_address": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "The destination address of the packet to match.",
		},
		KeyDisabled: PropDisabledRw,
		"enforce_order": {
			Type:     schema.TypeBool,
			Optional: true,
			Default:  false,
			Description: "Keep this rule in front of the `place_before` rule, which is then required. When `true`, every " +
				"refresh compares the order on the router, and a rule found behind `place_before` is planned and moved in " +
				"place. When `false`, a changed order on the router is not detected. In a chain of rules, moving one rule " +
				"can leave an earlier one behind it. The next plan shows this, so repeat the apply until the plan is empty.",
		},
		KeyInactive: computedWhen(PropInactiveRo, KeyDisabled),
		"interface": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Incoming interface to match.",
		},
		"min_prefix": {
			Type:     schema.TypeInt,
			Optional: true,
			Description: "Equivalent to Linux IP rule `suppress_prefixlength`. For example to suppress the default route " +
				"in the routing decision set the value to 0.",
		},
		KeyPlaceBefore: {
			Type:     schema.TypeString,
			Optional: true,
			Description: "ID of an existing rule. A new rule is created in front of it. Without this attribute, RouterOS " +
				"adds a new rule at the end of the list. If the ID changes later, the rule is moved in place when it is " +
				"behind the new `place_before` rule; it is not created again.",
		},
		"routing_mark": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Match specific routing mark.",
		},
		"src_address": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "The source address of the packet to match.",
		},
		"table": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Name of the routing table to use for lookup.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
	}

	return &schema.Resource{
		CreateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			// Reject a wrong anchor before the write, instead of leaving a rule in the wrong place.
			if anchor := strings.TrimSpace(d.Get(KeyPlaceBefore).(string)); anchor != "" {
				path := resSchema[MetaResourcePath].Default.(string)
				rules, err := ReadItems(nil, path, m.(Client))
				if err != nil {
					return diag.FromErr(err)
				}
				if _, anchorIdx := findFirewallRuleAndAnchorIndex(*rules, "", anchor); anchorIdx == -1 {
					return diag.Errorf("anchor rule %q not found in %s", anchor, path)
				}
			}
			return orderedRuleCreate(ctx, resSchema, d, m)
		},
		ReadContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			return orderedRuleRead(ctx, resSchema, d, m)
		},
		UpdateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			return orderedRuleUpdate(ctx, resSchema, d, m)
		},
		DeleteContext: DefaultDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema: resSchema,
	}
}
