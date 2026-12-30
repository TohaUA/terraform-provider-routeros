package routeros

import (
	"context"
	"fmt"
	"strings"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// The handlers below serve a resource whose rules RouterOS evaluates in order. Its schema has place_before, the ID of the
// rule that must follow, and enforce_order, which makes a refresh compare the live order. Only a create sends place-before;
// an existing rule is moved instead.

func orderedRuleReadSchema(resSchema map[string]*schema.Schema) map[string]*schema.Schema {
	return schemaWithSkipFields(resSchema, "enforce_order")
}

func findFirewallRuleAndAnchorIndex(rules []MikrotikItem, ruleID, anchorID string) (int, int) {
	ruleIdx, anchorIdx := -1, -1
	for i, r := range rules {
		id := r[".id"]
		if id == ruleID {
			ruleIdx = i
		}
		if id == anchorID {
			anchorIdx = i
		}
	}
	return ruleIdx, anchorIdx
}

func orderedRuleCreate(ctx context.Context, resSchema map[string]*schema.Schema, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	enforceOrder := d.Get("enforce_order").(bool)
	anchor := strings.TrimSpace(d.Get(KeyPlaceBefore).(string))
	if enforceOrder && anchor == "" {
		return diag.Errorf("enforce_order requires place_before to be set")
	}

	diags := ResourceCreate(ctx, schemaWithSkipFields(resSchema, "enforce_order"), d, m)
	if diags.HasError() || d.Id() == "" {
		return diags
	}

	if enforceOrder {
		return orderedRuleRead(ctx, resSchema, d, m)
	}
	return diags
}

func orderedRuleRead(ctx context.Context, resSchema map[string]*schema.Schema, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	diags := ResourceRead(ctx, orderedRuleReadSchema(resSchema), d, m)
	if diags.HasError() || d.Id() == "" {
		return diags
	}

	if !d.Get("enforce_order").(bool) {
		return diags
	}
	anchor := strings.TrimSpace(d.Get(KeyPlaceBefore).(string))
	if anchor == "" {
		return diags
	}

	rules, err := ReadItems(nil, resSchema[MetaResourcePath].Default.(string), m.(Client))
	if err != nil {
		return append(diags, diag.FromErr(err)...)
	}

	ruleIdx, anchorIdx := findFirewallRuleAndAnchorIndex(*rules, d.Id(), anchor)
	if ruleIdx >= 0 && anchorIdx >= 0 && ruleIdx < anchorIdx {
		return diags
	}

	if err := d.Set(KeyPlaceBefore, ""); err != nil {
		return append(diags, diag.FromErr(err)...)
	}
	return diags
}

func orderedRuleNeedsMove(c Client, path, ruleID, anchor string) (bool, error) {
	if anchor == ruleID {
		return false, fmt.Errorf("rule %q cannot use itself as place_before anchor", ruleID)
	}
	rules, err := ReadItems(nil, path, c)
	if err != nil {
		return false, err
	}
	ruleIdx, anchorIdx := findFirewallRuleAndAnchorIndex(*rules, ruleID, anchor)
	if anchorIdx == -1 {
		return false, fmt.Errorf("anchor rule %q not found in %s", anchor, path)
	}
	if ruleIdx == -1 {
		return false, fmt.Errorf("managed rule %q not found in %s", ruleID, path)
	}
	return ruleIdx > anchorIdx, nil
}

func orderedRuleUpdate(ctx context.Context, resSchema map[string]*schema.Schema, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	path := resSchema[MetaResourcePath].Default.(string)
	enforceOrder := d.Get("enforce_order").(bool)
	anchor := strings.TrimSpace(d.Get(KeyPlaceBefore).(string))
	if enforceOrder && anchor == "" {
		d.Partial(true)
		return diag.Errorf("enforce_order requires place_before to be set")
	}

	checkOrder := anchor != "" && (d.HasChange(KeyPlaceBefore) || enforceOrder)
	var needsMove bool
	if checkOrder {
		var err error
		needsMove, err = orderedRuleNeedsMove(m.(Client), path, d.Id(), anchor)
		if err != nil {
			// No writes yet. Keep the prior state instead of persisting planned properties.
			d.Partial(true)
			return diag.FromErr(err)
		}
	}

	hasOrderChange := d.HasChange(KeyPlaceBefore) || d.HasChange("enforce_order")
	hasNonOrderChange := false
	for k := range resSchema {
		if strings.HasPrefix(k, "___") || k == KeyPlaceBefore || k == "enforce_order" {
			continue
		}
		if d.HasChange(k) {
			hasNonOrderChange = true
			break
		}
	}

	// A property update may have succeeded. Read it back and leave the unconfirmed
	// order pending, even when enforce_order is off and refresh skips ordering.
	orderPending := func(diags diag.Diagnostics) diag.Diagnostics {
		if setErr := d.Set(KeyPlaceBefore, ""); setErr != nil {
			diags = append(diags, diag.FromErr(setErr)...)
		}
		return append(diags, orderedRuleRead(ctx, resSchema, d, m)...)
	}
	orderFailure := func(err error) diag.Diagnostics {
		return orderPending(diag.FromErr(err))
	}

	if hasNonOrderChange || !hasOrderChange {
		// place_before and enforce_order must not be sent on property updates.
		// Copy via schemaWithSkipFields so resSchema stays concurrency-safe.
		diags := ResourceUpdate(ctx, schemaWithSkipFields(resSchema, KeyPlaceBefore, "enforce_order"), d, m)
		if diags.HasError() {
			// The write may have been rejected or applied with a lost reply. The read
			// only sets fields the router returns, so drop the planned values first:
			// a matcher the router never accepted must stay planned, not in state.
			for k := range resSchema {
				if strings.HasPrefix(k, "___") || k == KeyPlaceBefore || k == "enforce_order" || !d.HasChange(k) {
					continue
				}
				old, _ := d.GetChange(k)
				if err := d.Set(k, old); err != nil {
					diags = append(diags, diag.FromErr(err)...)
				}
			}
			if checkOrder {
				// Keep the order change pending as well.
				return orderPending(diags)
			}
			return append(diags, orderedRuleRead(ctx, resSchema, d, m)...)
		}
		if checkOrder {
			// Recheck both IDs and their relative order after the property write.
			var err error
			needsMove, err = orderedRuleNeedsMove(m.(Client), path, d.Id(), anchor)
			if err != nil {
				return orderFailure(err)
			}
		}
	}

	if needsMove {
		c := m.(Client)
		movePath := path
		if c.GetTransport() == TransportREST {
			movePath += "/move"
		}
		if err := c.SendRequest(crudMove, &URL{Path: movePath}, MikrotikItem{
			"numbers":     d.Id(),
			"destination": anchor,
		}, nil); err != nil {
			return orderFailure(fmt.Errorf("failed to move rule %q before anchor rule %q: %w", d.Id(), anchor, err))
		}

		stillNeedsMove, err := orderedRuleNeedsMove(c, path, d.Id(), anchor)
		if err != nil {
			return orderFailure(err)
		}
		if stillNeedsMove {
			return orderFailure(fmt.Errorf("rule %q was not ordered before anchor rule %q in %s after move", d.Id(), anchor, path))
		}
	}

	return orderedRuleRead(ctx, resSchema, d, m)
}
