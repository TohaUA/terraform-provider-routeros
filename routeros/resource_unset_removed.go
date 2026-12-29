package routeros

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/go-cty/cty/msgpack"
	"github.com/hashicorp/terraform-plugin-go/tfprotov5"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

// This file unsets what a configuration no longer sets, for the menus of unsetOnRemoval.
//
// The state holds everything the router prints, so it cannot tell a value that was removed from the configuration from
// one that was never in it, and AlwaysPresentNotUserProvided has to hide both. The difference is therefore recorded: an
// apply writes the names of the keys it set from the configuration into the private data of the resource, which Terraform
// keeps next to the state. A plan drops a recorded key that the configuration has no more, and the update unsets what the
// plan dropped. There is no record after an import or in the state of an older provider version: such a plan drops only
// the attributes without a suppression, as it always did.
//
// A key is an attribute ("country") or an element of an inline map ("channel.frequency").

// configuredKeysField is the field of the private data that holds the record. It has names only, never a value: one of
// them can be "security.passphrase".
const configuredKeysField = "routeros_configured"

// sentMark stands before a recorded key that a failed update has sent. The router can have it all the same, if only the
// reply got lost. The next read compares the values and decides; until then the key does not count as configured.
const sentMark = "?"

type keyValues map[string]cty.Value

func (k keyValues) has(key string) bool {
	_, ok := k[key]
	return ok
}

// setKeys returns the keys of object that are not null. A map that is not known yet is one key, the name of the map.
func setKeys(object cty.Value, names []string) keyValues {
	keys := keyValues{}
	for _, name := range names {
		value := object.GetAttr(name)
		switch {
		case value.IsNull():
		case value.Type().IsMapType() && value.IsKnown():
			for element, elementValue := range value.AsValueMap() {
				if !elementValue.IsNull() {
					keys[name+"."+element] = elementValue
				}
			}
		default:
			keys[name] = value
		}
	}

	return keys
}

// heldKeys is setKeys for a state, where an empty string, list or set attribute means that the router has no value.
func heldKeys(state cty.Value, names []string) keyValues {
	keys := setKeys(state, names)
	maps.DeleteFunc(keys, func(key string, value cty.Value) bool {
		if strings.Contains(key, ".") || !value.IsKnown() {
			return false
		}
		return value.RawEquals(cty.StringVal("")) || value.Type().IsCollectionType() && value.LengthInt() == 0
	})

	return keys
}

// removedKeys returns the recorded keys that state still holds and config does not set any more.
func removedKeys(state, config cty.Value, names, recorded []string) []string {
	held, configured := heldKeys(state, names), setKeys(config, names)

	var removed []string
	for _, key := range recorded {
		mapName, _, _ := strings.Cut(key, ".") // a map that is not known yet can have any key
		if held.has(key) && !configured.has(key) && !configured.has(mapName) {
			removed = append(removed, key)
		}
	}

	return removed
}

// droppedKeys returns the keys that the plan takes away from the resource. An empty value in the configuration is a value:
// it goes to the router as it is.
func droppedKeys(prior, planned, config cty.Value, names []string) []string {
	kept, configured := heldKeys(planned, names), setKeys(config, names)

	var dropped []string
	for key := range heldKeys(prior, names) {
		if !kept.has(key) && !configured.has(key) {
			dropped = append(dropped, key)
		}
	}

	return dropped
}

// appliedKeys returns the keys that an apply has set from the configuration. The plan has another value than the
// configuration where ignore_changes keeps the one of the router, or where the suppression takes both for the same, as
// for 1h and 60m.
func appliedKeys(r *schema.Resource, planned, config cty.Value, names []string) []string {
	d := r.Data(&terraform.InstanceState{RawConfig: config})
	plannedKeys := setKeys(planned, names)

	var applied []string
	for key, value := range setKeys(config, names) {
		plannedValue, ok := plannedKeys[key]
		if ok && (!plannedValue.IsKnown() || sameValue(r, d, key, plannedValue, value)) {
			applied = append(applied, key)
		}
	}

	return applied
}

// sameValue also takes two values for the same if the suppression of the attribute does.
func sameValue(r *schema.Resource, d *schema.ResourceData, key string, old, value cty.Value) bool {
	if old.RawEquals(value) {
		return true
	}
	mapName, _, _ := strings.Cut(key, ".")
	suppress := r.Schema[mapName].DiffSuppressFunc

	return value.Type() == cty.String && suppress != nil && suppress(key, old.AsString(), value.AsString(), d)
}

// confirmedKeys returns the recorded keys that the router still has after a read. A key with the sentMark needs the value
// that was sent, which the state before the read holds.
func confirmedKeys(r *schema.Resource, before, state cty.Value, names, recorded []string) []string {
	d := r.Data(&terraform.InstanceState{RawConfig: before})
	sent, held := heldKeys(before, names), heldKeys(state, names)

	var confirmed []string
	for _, key := range recorded {
		key, marked := strings.CutPrefix(key, sentMark)
		if held.has(key) && (!marked || sent.has(key) && sameValue(r, d, key, held[key], sent[key])) {
			confirmed = append(confirmed, key)
		}
	}

	return confirmed
}

// withPriorElements puts back what the SDK takes out of a map. The suppression hides the removal of an element that is not
// in the configuration, but for `{}` the SDK plans an empty map all the same, with nothing left of the router.
func withPriorElements(planned, prior cty.Value, names []string) cty.Value {
	attrs := planned.AsValueMap()
	for _, name := range names {
		value, priorValue := attrs[name], prior.GetAttr(name)
		if !value.Type().IsMapType() || !value.IsKnown() || priorValue.IsNull() || priorValue.LengthInt() == 0 {
			continue
		}
		elements := priorValue.AsValueMap()
		if !value.IsNull() {
			maps.Copy(elements, value.AsValueMap())
		}
		attrs[name] = cty.MapVal(elements)
	}

	return cty.ObjectVal(attrs)
}

// withoutKeys removes keys from object. What remains of an emptied attribute, null or an empty collection, is taken from
// like.
func withoutKeys(object, like cty.Value, keys []string) cty.Value {
	attrs := object.AsValueMap()
	for _, key := range keys {
		name, element, isElement := strings.Cut(key, ".")
		if !isElement {
			attrs[name] = like.GetAttr(name)
			continue
		}

		value := attrs[name]
		if value.IsNull() || !value.IsKnown() {
			continue
		}
		elements := value.AsValueMap()
		delete(elements, element)
		switch {
		case len(elements) != 0:
			attrs[name] = cty.MapVal(elements)
		case like.GetAttr(name).IsNull():
			attrs[name] = cty.NullVal(value.Type())
		default:
			attrs[name] = cty.MapValEmpty(value.Type().ElementType())
		}
	}

	return cty.ObjectVal(attrs)
}

func recordedKeys(private []byte) []string {
	var data map[string]json.RawMessage
	var keys []string
	if json.Unmarshal(private, &data) != nil || json.Unmarshal(data[configuredKeysField], &keys) != nil {
		return nil
	}

	return keys
}

// recordKeys replaces the record and keeps the other private data, which belongs to the SDK.
func recordKeys(private []byte, keys []string) ([]byte, error) {
	data := map[string]json.RawMessage{}
	if len(private) != 0 {
		if err := json.Unmarshal(private, &data); err != nil {
			return nil, err
		}
	}
	if data == nil { // the SDK writes "null" after an apply
		data = map[string]json.RawMessage{}
	}

	delete(data, configuredKeysField)
	if len(keys) != 0 {
		slices.Sort(keys)
		record, err := json.Marshal(slices.Compact(keys))
		if err != nil {
			return nil, err
		}
		data[configuredKeysField] = record
	}

	return json.Marshal(data)
}

// unsetOnRemovalOf returns no names for a resource that this file does not concern.
func (s *sdkServer) unsetOnRemovalOf(typeName string) (*schema.Resource, []string) {
	r := s.provider.ResourcesMap[typeName]
	if r == nil || r.Schema[MetaResourcePath] == nil {
		return nil, nil
	}
	path, _ := r.Schema[MetaResourcePath].Default.(string)

	return r, unsetOnRemoval[path]
}

func unpackStates(r *schema.Resource, packed ...*tfprotov5.DynamicValue) ([]cty.Value, error) {
	blockType := r.CoreConfigSchema().ImpliedType()

	states := make([]cty.Value, len(packed))
	for i, value := range packed {
		state, err := msgpack.Unmarshal(value.MsgPack, blockType)
		if err != nil {
			return nil, err
		}
		states[i] = state
	}

	return states, nil
}

func packState(r *schema.Resource, state cty.Value) (*tfprotov5.DynamicValue, error) {
	packed, err := msgpack.Marshal(state, r.CoreConfigSchema().ImpliedType())
	if err != nil {
		return nil, err
	}

	return &tfprotov5.DynamicValue{MsgPack: packed}, nil
}

// ReadResource finds out which keys of a failed update the router has. It also forgets a recorded key that the new state
// has no more, because the same key can come back later, set by somebody else.
func (s *sdkServer) ReadResource(ctx context.Context, req *tfprotov5.ReadResourceRequest) (*tfprotov5.ReadResourceResponse, error) {
	r, names := s.unsetOnRemovalOf(req.TypeName)
	recorded := recordedKeys(req.Private)
	if len(names) == 0 || len(recorded) == 0 {
		return s.ProviderServer.ReadResource(ctx, req)
	}

	states, err := unpackStates(r, req.CurrentState)
	if err != nil {
		return nil, err
	}
	before := states[0]
	if before.IsNull() {
		return s.ProviderServer.ReadResource(ctx, req)
	}

	// A read keeps the old value of an attribute that the router does not print. After a failed update that is the value
	// that was sent, so it must not be there: only the router can confirm it.
	var sent []string
	for _, key := range recorded {
		if key, marked := strings.CutPrefix(key, sentMark); marked {
			sent = append(sent, key)
		}
	}
	if len(sent) != 0 {
		attrs := map[string]cty.Value{}
		for name, attrType := range before.Type().AttributeTypes() {
			attrs[name] = cty.NullVal(attrType)
		}
		current, err := packState(r, withoutKeys(before, cty.ObjectVal(attrs), sent))
		if err != nil {
			return nil, err
		}
		withoutSent := *req
		withoutSent.CurrentState = current
		req = &withoutSent
	}

	resp, err := s.ProviderServer.ReadResource(ctx, req)
	if err != nil || resp.NewState == nil {
		return resp, err
	}
	if states, err = unpackStates(r, resp.NewState); err != nil {
		return nil, err
	}
	if states[0].IsNull() {
		return resp, nil
	}
	resp.Private, err = recordKeys(resp.Private, confirmedKeys(r, before, states[0], names, recorded))

	return resp, err
}

// PlanResourceChange plans the removal of the recorded keys that the configuration does not set any more. CustomizeDiff
// cannot do it: it neither sees the private data nor changes an attribute that is not Computed.
func (s *sdkServer) PlanResourceChange(ctx context.Context, req *tfprotov5.PlanResourceChangeRequest) (*tfprotov5.PlanResourceChangeResponse, error) {
	resp, err := s.ProviderServer.PlanResourceChange(ctx, req)
	r, names := s.unsetOnRemovalOf(req.TypeName)
	if err != nil || names == nil || resp.PlannedState == nil {
		return resp, err
	}

	states, err := unpackStates(r, req.PriorState, req.Config, resp.PlannedState)
	if err != nil {
		return nil, err
	}
	prior, config, planned := states[0], states[1], states[2]
	if prior.IsNull() || planned.IsNull() {
		return resp, nil
	}

	recorded := recordedKeys(req.PriorPrivate)
	planned = withPriorElements(planned, prior, names)
	planned = withoutKeys(planned, config, removedKeys(planned, config, names, recorded))
	if resp.PlannedState, err = packState(r, planned); err != nil {
		return nil, err
	}
	if len(recorded) != 0 {
		resp.PlannedPrivate, err = recordKeys(resp.PlannedPrivate, recorded) // the SDK has dropped it
	}

	return resp, err
}

// ApplyResourceChange records what the configuration has set. The plan cannot do it: Terraform plans with the values that
// ignore_changes keeps, and it does not save the private data of an empty plan.
func (s *sdkServer) ApplyResourceChange(ctx context.Context, req *tfprotov5.ApplyResourceChangeRequest) (*tfprotov5.ApplyResourceChangeResponse, error) {
	resp, err := s.ProviderServer.ApplyResourceChange(ctx, req)
	r, names := s.unsetOnRemovalOf(req.TypeName)
	if err != nil || names == nil {
		return resp, err
	}
	if err := recordApply(r, names, req, resp); err != nil {
		// The router has changed, so the new state must not get lost.
		resp.Diagnostics = append(resp.Diagnostics, &tfprotov5.Diagnostic{
			Severity: tfprotov5.DiagnosticSeverityError, Summary: "Failed to record the configured attributes", Detail: err.Error(),
		})
	}

	return resp, nil
}

func recordApply(r *schema.Resource, names []string, req *tfprotov5.ApplyResourceChangeRequest, resp *tfprotov5.ApplyResourceChangeResponse) error {
	states, err := unpackStates(r, req.PriorState, req.PlannedState, req.Config, resp.NewState)
	if err != nil {
		return err
	}
	prior, planned, config, state := states[0], states[1], states[2], states[3]
	if planned.IsNull() || state.IsNull() {
		return nil
	}

	var recorded []string
	switch {
	case prior.IsNull():
		// After a replacement the planned private data still has the record of the old object.
		recorded = appliedKeys(r, planned, config, names)
	case slices.ContainsFunc(resp.Diagnostics, func(d *tfprotov5.Diagnostic) bool { return d.Severity == tfprotov5.DiagnosticSeverityError }):
		recorded = recordedKeys(req.PlannedPrivate) // the next plan tries again
		// Only a key that this plan changes: any other value was on the router before, and nothing shows who set it.
		before, sent := setKeys(prior, names), setKeys(planned, names)
		for _, key := range appliedKeys(r, planned, config, names) {
			if !before.has(key) || !before[key].RawEquals(sent[key]) {
				recorded = append(recorded, sentMark+key)
			}
		}
	default:
		dropped := droppedKeys(prior, planned, config, names)
		recorded = slices.DeleteFunc(recordedKeys(req.PlannedPrivate), func(key string) bool {
			return slices.Contains(dropped, key) || strings.HasPrefix(key, sentMark)
		})
		recorded = append(recorded, appliedKeys(r, planned, config, names)...)
		// The suppression also works during an apply, and there it restores the old value. The next update would send it.
		if resp.NewState, err = packState(r, withoutKeys(state, planned, dropped)); err != nil {
			return err
		}
	}
	resp.Private, err = recordKeys(resp.Private, recorded)

	return err
}

// unsetRemoved makes an update unset the keys that the plan has dropped. Without it the serializer sends an empty value,
// or the old one.
func unsetRemoved(r *schema.Resource) *schema.Resource {
	update := r.UpdateContext
	r.UpdateContext = func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		if wires := droppedWires(r.Schema, d); len(wires) != 0 {
			m = unsetClient{Client: m.(Client), wires: wires}
		}
		return update(ctx, d, m)
	}

	return r
}

// droppedWires returns the RouterOS names of the dropped keys, translated as TerraformResourceDataToMikrotik does it.
func droppedWires(s map[string]*schema.Schema, d *schema.ResourceData) []string {
	prior, planned := d.GetRawState(), d.GetRawPlan()
	if prior.IsNull() || planned.IsNull() {
		return nil
	}
	transforms := map[string]string{}
	if ts := s[MetaTransformSet]; ts != nil {
		transforms = loadTransformSet(ts.Default.(string), false)
	}

	var wires []string
	for _, key := range droppedKeys(prior, planned, d.GetRawConfig(), unsetOnRemoval[s[MetaResourcePath].Default.(string)]) {
		if strings.Contains(key, ".") {
			key = SnakeToKebab(key)
		}
		if name, ok := transforms[key]; ok {
			key = name
		}
		wires = append(wires, SnakeToKebab(key))
	}

	return wires
}

type unsetClient struct {
	Client
	wires []string
}

// Embedding Client alone hides the optional version methods used by guards.
func (c unsetClient) GetRouterOSVersion() string {
	if v, ok := c.Client.(versionedClient); ok {
		return v.GetRouterOSVersion()
	}
	return ""
}

func (c unsetClient) GetRouterOSBuild() string {
	if v, ok := c.Client.(interface{ GetRouterOSBuild() string }); ok {
		return v.GetRouterOSBuild()
	}
	return ""
}

func (c unsetClient) SendRequest(method crudMethod, url *URL, item MikrotikItem, result interface{}) error {
	if method == crudUpdate {
		item = maps.Clone(item)
		for _, wire := range c.wires {
			delete(item, wire)
			item["!"+wire] = ""
		}
	}

	return c.Client.SendRequest(method, url, item, result)
}
