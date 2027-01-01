package routeros

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/go-cty/cty/msgpack"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/fwadapter"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// This file records what a configuration sets, for every resource, and unsets what it no longer sets, for the menus of
// unsetOnRemoval. For all other menus and attributes see resource_reset.go.
//
// The state holds everything the router prints, so it cannot tell a value that was removed from the configuration from
// one that was never in it, and AlwaysPresentNotUserProvided has to hide both. The difference is therefore recorded: an
// apply writes the names of the keys it set from the configuration into the private data of the resource, which Terraform
// keeps next to the state. A plan drops a recorded key that the configuration has no more, and the update unsets what the
// plan dropped. There is no record after an import or in the state of an older provider version: such a plan drops only
// the attributes without a suppression, as it always did.
//
// The record is always written, also while no provider setting uses it: it has only names, and a setting that is turned on
// later then knows what the configuration had set before.
//
// A key is an attribute ("country") or an element of an inline map ("channel.frequency"). A nested block is one key.

// configuredKeysField is the field of the private data that holds the record. It has names only, never a value: one of
// them can be "security.passphrase".
const configuredKeysField = "routeros_configured"

// resetKeysField is the field of the planned private data that tells the apply which keys to reset.
const resetKeysField = "routeros_reset"

// emptyKeysField is the same for the keys that the configuration sets to an empty value where the plan has null. The apply
// cannot find them out: there the configuration also has what ignore_changes hides from the plan.
const emptyKeysField = "routeros_empty"

// sentMark stands before a recorded key that a failed update has sent. The router can have it all the same, if only the
// reply got lost. The next read compares the values and decides; until then the key does not count as configured.
const sentMark = "?"

type keyValues map[string]cty.Value

func (k keyValues) has(key string) bool {
	_, ok := k[key]
	return ok
}

// configures says that a configuration sets key, or can set it: a map that is not known yet can have any element.
func (k keyValues) configures(key string) bool {
	name, _, _ := strings.Cut(key, ".")
	return k.has(key) || k.has(name)
}

// setKeys returns the keys of object that are not null. A map that is not known yet is one key, the name of the map.
func setKeys(object cty.Value, names []string) keyValues {
	keys := keyValues{}
	for _, name := range names {
		value := object.GetAttr(name)
		switch {
		case value.IsNull():
		case isBlockValue(value) && value.IsKnown() && value.LengthInt() == 0: // the configuration has no such block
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

func isBlockValue(value cty.Value) bool {
	return value.Type().IsCollectionType() && value.Type().ElementType().IsObjectType()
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
		if held.has(key) && !configured.configures(key) {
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
		if !kept.has(key) && !configured.configures(key) {
			dropped = append(dropped, key)
		}
	}

	return dropped
}

// appliedKeys returns the keys that an apply has set from the configuration. The plan has another value than the
// configuration where ignore_changes keeps the one of the router, or where the suppression takes both for the same, as
// for 1h and 60m. empty are the keys of emptyKeysField.
func appliedKeys(r *schema.Resource, empty []string, planned, config cty.Value, names []string) []string {
	d := resourceDataOf(r, config)
	plannedKeys := setKeys(planned, names)

	var applied []string
	for key, value := range setKeys(config, names) {
		plannedValue, ok := plannedKeys[key]
		if !ok && slices.Contains(empty, key) || ok && (!plannedValue.IsKnown() || isBlockValue(value) || sameValue(r, d, key, plannedValue, value)) {
			applied = append(applied, key)
		}
	}

	return applied
}

// ignoredEmptyKeys returns the keys with an empty value in the configuration of an update that its plan has not seen, because of
// ignore_changes. The plan has no value for them either, so there is nothing to send. empty are the keys of emptyKeysField.
func ignoredEmptyKeys(prior, planned, config cty.Value, names, empty []string) []string {
	if prior.IsNull() {
		return nil
	}
	plannedKeys := setKeys(planned, names)

	var ignored []string
	for key, value := range setKeys(config, names) {
		name, _, _ := strings.Cut(key, ".")
		if schema.IsZero(value) && !plannedKeys.configures(key) && planned.GetAttr(name).IsKnown() && !slices.Contains(empty, key) {
			ignored = append(ignored, key)
		}
	}

	return ignored
}

// resourceDataOf returns what a suppression needs to compare values: object takes the place of the configuration.
func resourceDataOf(r *schema.Resource, object cty.Value) *schema.ResourceData {
	return r.NewData(schema.Values{Config: object})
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
// that was sent, which the state before the read holds. Without a proof from the router it keeps the mark. A key at its
// documented default is forgotten: there is nothing left to reset, and a later value is not the one of the configuration.
func confirmedKeys(r *schema.Resource, before, state cty.Value, names, recorded []string, proven func(key string) bool) []string {
	d := resourceDataOf(r, before)
	sent, held := heldKeys(before, names), heldKeys(state, names)

	var confirmed []string
	for _, key := range recorded {
		key, marked := strings.CutPrefix(key, sentMark)
		value, ok := held[key]
		switch {
		case !ok || atReset(r, state, key, value):
		case !marked:
			confirmed = append(confirmed, key)
		case !sent.has(key) || !sameValue(r, d, key, value, sent[key]):
		case proven(key):
			confirmed = append(confirmed, key)
		default:
			confirmed = append(confirmed, sentMark+key)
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

// withKey gives a key of object another value. A null value removes it, see withoutKeys.
func withKey(object, like cty.Value, key string, value cty.Value) cty.Value {
	name, element, isElement := strings.Cut(key, ".")
	attrs := object.AsValueMap()
	switch {
	case !isElement:
		attrs[name] = value
	case value.IsNull():
		return withoutKeys(object, like, []string{key})
	default:
		elements := attrs[name].AsValueMap()
		if elements == nil {
			elements = map[string]cty.Value{}
		}
		elements[element] = value
		attrs[name] = cty.MapVal(elements)
	}

	return cty.ObjectVal(attrs)
}

func privateKeys(private []byte, field string) []string {
	var data map[string]json.RawMessage
	var keys []string
	if json.Unmarshal(private, &data) != nil || json.Unmarshal(data[field], &keys) != nil {
		return nil
	}

	return keys
}

func recordedKeys(private []byte) []string { return privateKeys(private, configuredKeysField) }

// recordKeys replaces the record and keeps the other private data, which an SDKv2 release left there. The resets of a plan end with
// its apply.
func recordKeys(private []byte, keys []string) ([]byte, error) {
	for _, field := range []string{resetKeysField, emptyKeysField} {
		var err error
		if private, err = setPrivateKeys(private, field, nil); err != nil {
			return nil, err
		}
	}

	return setPrivateKeys(private, configuredKeysField, keys)
}

func setPrivateKeys(private []byte, field string, keys []string) ([]byte, error) {
	data := map[string]json.RawMessage{}
	if len(private) != 0 {
		if err := json.Unmarshal(private, &data); err != nil {
			return nil, err
		}
	}
	if data == nil { // the SDK writes "null" after an apply
		data = map[string]json.RawMessage{}
	}

	delete(data, field)
	if len(keys) != 0 {
		slices.Sort(keys)
		record, err := json.Marshal(slices.Compact(keys))
		if err != nil {
			return nil, err
		}
		data[field] = record
	}

	return json.Marshal(data)
}

// recordedNames returns the attributes that the record is about. A write-only value never reaches the state, so nothing
// can be found out about it. A resource without a menu, or one that runs a command, has no names.
func (s *routerServer) recordedNames(typeName string) (*schema.Resource, []string) {
	r := s.provider.ResourcesMap[typeName]
	if r == nil || r.Schema[MetaResourcePath] == nil || isCommand(r) {
		return nil, nil
	}

	skipped := map[string]struct{}{}
	if skip := r.Schema[MetaSkipFields]; skip != nil {
		skipped = loadSkipFields(skip.Default.(string))
	}
	var names []string
	for name, attribute := range r.Schema {
		_, skip := skipped[name]
		skip = skip && !slices.Contains(recordedSkips[resourceMenu(r)], name) || slices.Contains(providerOnly, name)
		if !skip && attribute.Optional && !attribute.ForceNew && !attribute.WriteOnly && !reMetadataFields.MatchString(name) &&
			!isWriteOnlyVersionAttr(r.Schema, name) {
			names = append(names, name)
		}
	}

	return r, names
}

func (s *routerServer) extraParams() *ExtraParams {
	if client, ok := s.provider.Meta().(Client); ok {
		if extra := client.GetExtraParams(); extra != nil {
			return extra
		}
	}
	return &ExtraParams{}
}

func unpackStates(r *schema.Resource, packed ...*tfprotov6.DynamicValue) ([]cty.Value, error) {
	blockType := r.ImpliedType()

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

func packState(r *schema.Resource, state cty.Value) (*tfprotov6.DynamicValue, error) {
	packed, err := msgpack.Marshal(state, r.ImpliedType())
	if err != nil {
		return nil, err
	}

	return &tfprotov6.DynamicValue{MsgPack: packed}, nil
}

// ReadResource finds out which keys of a failed update the router has. It also forgets a recorded key that the new state
// has no more. That is not every key the router lost: a read keeps the old value of most attributes that the router does not
// print, and then the key stays recorded.
func (s *routerServer) ReadResource(ctx context.Context, req *tfprotov6.ReadResourceRequest) (*tfprotov6.ReadResourceResponse, error) {
	r, names := s.recordedNames(req.TypeName)
	recorded := recordedKeys(req.Private)
	if r == nil || len(recorded) == 0 {
		return s.fullProviderServer.ReadResource(ctx, req)
	}

	states, err := unpackStates(r, req.CurrentState)
	if err != nil {
		return nil, err
	}
	before := states[0]
	if before.IsNull() {
		return s.fullProviderServer.ReadResource(ctx, req)
	}

	// A read keeps the old value of an attribute that the router does not print. After a failed update that is the value
	// that was sent, so it must not be there: only the router can confirm it. Without a setting that needs the answer, the
	// state stays as it is.
	extra := s.extraParams()
	proven := func(key string) bool {
		name, _, _ := strings.Cut(key, ".")
		return extra.ResetRemovedAttributes || extra.ResetSettingsOnDestroy || slices.Contains(unsetOnRemoval[resourceMenu(r)], name)
	}
	var sent []string
	for _, key := range recorded {
		if key, marked := strings.CutPrefix(key, sentMark); marked && proven(key) {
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

	resp, err := s.fullProviderServer.ReadResource(ctx, req)
	if err != nil || resp.NewState == nil {
		return resp, err
	}
	if states, err = unpackStates(r, resp.NewState); err != nil {
		return nil, err
	}
	if states[0].IsNull() {
		return resp, nil
	}
	resp.Private, err = recordKeys(resp.Private, confirmedKeys(r, before, states[0], names, recorded, proven))

	return resp, err
}

func (s *routerServer) PlanResourceChange(ctx context.Context, req *tfprotov6.PlanResourceChangeRequest) (*tfprotov6.PlanResourceChangeResponse, error) {
	var unchanged bool
	resp, changed, err := s.planRemovals(fwadapter.WithUnchanged(ctx, &unchanged), req)
	if err != nil || resp.PlannedState == nil {
		return resp, err
	}
	if unchanged && !changed {
		resp.PlannedState = req.PriorState
	}
	r := s.provider.ResourcesMap[req.TypeName]
	states, err := unpackStates(r, req.PriorState, req.Config, resp.PlannedState)
	if err != nil {
		return nil, err
	}
	if prior, config, planned := states[0], states[1], states[2]; !prior.IsNull() && !planned.IsNull() && !r.IsStrict(prior, config, planned) {
		resp.UnsafeToUseLegacyTypeSystem = true //nolint:staticcheck // see "Values that mean the same" in tools/framework-parity/README.md
	}

	return resp, nil
}

// planRemovals plans the removal of the recorded keys that the configuration does not set any more, and says if there are
// any. CustomizeDiff cannot do it: it neither sees the private data nor changes an attribute that is not Computed.
func (s *routerServer) planRemovals(ctx context.Context, req *tfprotov6.PlanResourceChangeRequest) (_ *tfprotov6.PlanResourceChangeResponse, changed bool, _ error) {
	resp, err := s.planWithHostURL(ctx, req)
	r, names := s.recordedNames(req.TypeName)
	if err != nil || r == nil || resp.PlannedState == nil {
		return resp, false, err
	}
	if isDestroy, err := resp.PlannedState.IsNull(); err != nil || isDestroy {
		if recorded := recordedKeys(req.PriorPrivate); err == nil && len(recorded) != 0 {
			resp.PlannedPrivate, err = recordKeys(resp.PlannedPrivate, recorded) // the Framework has dropped it
		}
		if err == nil {
			err = s.warnOfDestroy(r, names, req, resp)
		}
		return resp, false, err
	}

	states, err := unpackStates(r, req.PriorState, req.Config, resp.PlannedState)
	if err != nil {
		return nil, false, err
	}
	prior, config, planned := states[0], states[1], states[2]
	if prior.IsNull() {
		// Terraform plans a replacement a second time, without the prior state. Its destroy gets the private data of that plan.
		if recorded := recordedKeys(req.PriorPrivate); len(recorded) != 0 {
			resp.PlannedPrivate, err = recordKeys(resp.PlannedPrivate, recorded)
		}
		return resp, false, err
	}

	recorded, extra, menu := recordedKeys(req.PriorPrivate), s.extraParams(), resourceMenu(r)

	var resets []string
	if unsets := unsetOnRemoval[menu]; unsets != nil {
		planned = withPriorElements(planned, prior, unsets)
		planned = withoutKeys(planned, config, removedKeys(planned, config, unsets, recorded))
	}
	if extra.ResetRemovedAttributes && len(resp.RequiresReplace) == 0 && !selectsOtherRow(r, prior, planned) {
		var kept []string
		planned = withPriorElements(planned, prior, slices.DeleteFunc(slices.Clone(names), func(name string) bool {
			// The recordedSkips show the removal of an element themselves.
			return r.Schema[name].DiffSuppressFunc == nil || slices.Contains(recordedSkips[menu], name)
		}))
		if planned, resets, kept = planResets(r, names, recorded, prior, planned, config); len(kept) != 0 {
			resp.Diagnostics = append(resp.Diagnostics, protoWarning(
				"Attributes removed from the configuration keep their values on the router",
				fmt.Sprintf("%s, ID %s: %s. %s. To change a value, set the attribute in the configuration.",
					req.TypeName, prior.GetAttr("id").AsString(), strings.Join(kept, ", "), noReset)))
		}
	}
	if kept := keptElements(r, names, recorded, prior, config); !extra.ResetRemovedAttributes && len(resp.RequiresReplace) == 0 && len(kept) != 0 {
		resp.Diagnostics = append(resp.Diagnostics, protoWarning(
			"Keys removed from an inline map keep their values on the router",
			fmt.Sprintf("%s, ID %s: %s. To change a value, set the key in the configuration. The provider setting "+
				"reset_removed_attributes resets a removed key if MikroTik documents its default.",
				req.TypeName, prior.GetAttr("id").AsString(), strings.Join(kept, ", "))))
	}
	final := planned
	planned = r.PlanUnknown(planned, config, func(name string) bool {
		value := final.GetAttr(name)
		return !value.RawEquals(states[2].GetAttr(name)) && !value.RawEquals(prior.GetAttr(name))
	})
	if changed = !planned.RawEquals(states[2]); changed {
		if resp.PlannedState, err = packState(r, planned); err != nil {
			return nil, false, err
		}
	}
	if len(recorded) != 0 { // the Framework has dropped it
		if resp.PlannedPrivate, err = recordKeys(resp.PlannedPrivate, recorded); err != nil {
			return nil, false, err
		}
	}
	if len(resets) != 0 {
		if resp.PlannedPrivate, err = setPrivateKeys(resp.PlannedPrivate, resetKeysField, resets); err != nil {
			return nil, false, err
		}
	}
	var empty []string
	plannedKeys := setKeys(planned, names)
	for key, value := range setKeys(config, names) {
		if schema.IsZero(value) && !plannedKeys.has(key) {
			empty = append(empty, key)
		}
	}
	if len(empty) != 0 {
		resp.PlannedPrivate, err = setPrivateKeys(resp.PlannedPrivate, emptyKeysField, empty)
	}

	return resp, changed, err
}

// keptElements returns the recorded elements that a map in the configuration does not have any more, and that stay on the router
// because the suppression hides them. A map that is removed as a whole is a removed attribute, see docs/index.md.
func keptElements(r *schema.Resource, names, recorded []string, prior, config cty.Value) []string {
	menu, held, configured := resourceMenu(r), heldKeys(prior, names), setKeys(config, names)

	var kept []string
	for _, key := range recorded {
		name, _, isElement := strings.Cut(key, ".")
		if !isElement || !held.has(key) || r.Schema[name].DiffSuppressFunc == nil || config.GetAttr(name).IsNull() ||
			slices.Contains(recordedSkips[menu], name) || slices.Contains(unsetOnRemoval[menu], name) {
			continue
		}
		if !configuresProperty(r, config, configured, key) && !atReset(r, prior, key, held[key]) {
			kept = append(kept, key)
		}
	}

	return kept
}

// ApplyResourceChange records what the configuration has set. The plan cannot do it: Terraform plans with the values that
// ignore_changes keeps, and it does not save the private data of an empty plan.
func (s *routerServer) ApplyResourceChange(ctx context.Context, req *tfprotov6.ApplyResourceChangeRequest) (*tfprotov6.ApplyResourceChangeResponse, error) {
	r, names := s.recordedNames(req.TypeName)
	if r == nil {
		return s.fullProviderServer.ApplyResourceChange(ctx, req)
	}
	states, err := unpackStates(r, req.PriorState, req.PlannedState, req.Config)
	if err != nil {
		return nil, err
	}
	prior, planned, config := states[0], states[1], states[2]

	if planned.IsNull() {
		return s.applyDestroy(ctx, r, names, prior, req)
	}

	// Only now is everything known. What the configuration sets after all is no removal.
	configured := setKeys(config, names)
	resets := slices.DeleteFunc(privateKeys(req.PlannedPrivate, resetKeysField), configured.configures)
	if !prior.IsNull() {
		words, before := MikrotikItem{}, heldKeys(prior, names)
		for _, key := range resets {
			if value, ok := before[key]; ok {
				if reset, ok := resetOf(r, key, value); ok {
					words[reset.word] = reset.argument
				}
			}
		}
		ctx = context.WithValue(ctx, updateResetKey{}, words)
	}

	if !prior.IsNull() {
		removed := removedKeys(prior, config, unsetOnRemoval[resourceMenu(r)], recordedKeys(req.PlannedPrivate))
		ctx = fwadapter.WithRemoved(ctx, append(removed, resets...))
	}

	write := *req
	if ignored := ignoredEmptyKeys(prior, planned, config, names, privateKeys(req.PlannedPrivate, emptyKeysField)); len(ignored) != 0 {
		if write.Config, err = packState(r, withoutKeys(config, planned, ignored)); err != nil {
			return nil, err
		}
	}
	resp, err := s.applyWrite(ctx, r, &write)
	if err != nil {
		return resp, err
	}
	if err := recordApply(r, names, resets, prior, planned, config, req, resp); err != nil {
		// The router has changed, so the new state must not get lost.
		resp.Diagnostics = append(resp.Diagnostics, &tfprotov6.Diagnostic{
			Severity: tfprotov6.DiagnosticSeverityError, Summary: "Failed to record the configured attributes", Detail: err.Error(),
		})
	}

	return resp, nil
}

func recordApply(r *schema.Resource, names, resets []string, prior, planned, config cty.Value, req *tfprotov6.ApplyResourceChangeRequest, resp *tfprotov6.ApplyResourceChangeResponse) error {
	if resp.NewState == nil {
		return nil
	}
	states, err := unpackStates(r, resp.NewState)
	if err != nil {
		return err
	}
	state := states[0]
	if state.IsNull() {
		return nil
	}

	before, after := keyValues{}, setKeys(planned, names)
	if !prior.IsNull() {
		before = setKeys(prior, names)
	}
	same := func(key string) bool {
		return before.has(key) == after.has(key) && (!before.has(key) || before[key].RawEquals(after[key]))
	}

	recorded, applied := recordedKeys(req.PlannedPrivate), appliedKeys(r, privateKeys(req.PlannedPrivate, emptyKeysField), planned, config, names)
	failed := slices.ContainsFunc(resp.Diagnostics, func(d *tfprotov6.Diagnostic) bool { return d.Severity == tfprotov6.DiagnosticSeverityError })
	otherRow := !prior.IsNull() && selectsOtherRow(r, prior, planned)
	// A state with the name of one entry and the ID of another would hide the change from a plan without a refresh.
	if failed && (otherRow || !prior.IsNull() && setsRefused(r, prior, planned, config)) {
		resp.NewState = req.PriorState
		resp.Private, err = recordKeys(resp.Private, recorded)
		return err
	}
	if prior.IsNull() || otherRow {
		recorded = nil // the planned private data can still have the record of the old object
	}
	if failed {
		// The next plan tries the resets again. Only a key that this plan changes gets the mark: any other value was on the
		// router before, and nothing shows who set it.
		for _, key := range applied {
			if !same(key) {
				recorded = append(recorded, sentMark+key)
			}
		}
		if resp.Private, err = recordKeys(resp.Private, recorded); err != nil || prior.IsNull() {
			return err
		}
		// A failed removal of a former name must stay visible. The resource cannot put a set back into the state itself.
		kept, wanted := state, heldKeys(planned, formerNames[resourceMenu(r)])
		for key, value := range heldKeys(prior, formerNames[resourceMenu(r)]) {
			if !wanted.has(key) {
				kept = withKey(kept, planned, key, value)
			}
		}
		if !kept.RawEquals(state) {
			resp.NewState, err = packState(r, kept)
		}
		return err
	}

	configured := setKeys(config, names)
	// A change of its ComputedWhen makes a removed value unknown. The router can still have it.
	unknown := func(key string) bool {
		name, _, _ := strings.Cut(key, ".")
		return !planned.GetAttr(name).IsKnown()
	}
	recorded = slices.DeleteFunc(recorded, func(key string) bool {
		return strings.HasPrefix(key, sentMark) || !configured.has(key) &&
			(!same(key) && !unknown(key) || configuresProperty(r, config, configured, key)) && !slices.Contains(resets, key)
	})

	// The suppression also works during an apply, and there it restores the old value. The next update would send it.
	fixed := state
	if !prior.IsNull() {
		fixed = withoutKeys(state, planned, droppedKeys(prior, planned, config, unsetOnRemoval[resourceMenu(r)]))
	}
	for _, key := range resets {
		value, ok := heldKeys(fixed, names)[key]
		if ok && value.RawEquals(before[key]) {
			// The router did not print the property, or it did not take the reset. The key stays recorded, and the next read
			// tells which.
			target, ok := after[key]
			if !ok {
				target = cty.NullVal(value.Type())
			}
			fixed = withKey(fixed, planned, key, target)
			continue
		}
		recorded = slices.DeleteFunc(recorded, func(k string) bool { return k == key })
	}
	if !fixed.RawEquals(state) {
		if resp.NewState, err = packState(r, fixed); err != nil {
			return err
		}
	}
	resp.Private, err = recordKeys(resp.Private, append(recorded, applied...))

	return err
}

// unsetRemoved makes an update unset the keys that the plan has dropped. Without it the serializer sends an empty value,
// or the old one.
func unsetRemoved(r *schema.Resource) *schema.Resource {
	update := r.UpdateContext
	r.UpdateContext = func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		wires := droppedWires(r.Schema, d)
		if before726(m) {
			for _, name := range unsetNeeds726[r.Schema[MetaResourcePath].Default.(string)] {
				wires = slices.DeleteFunc(wires, func(wire string) bool { return wire == wireName(r.Schema, name) })
			}
		}
		if len(wires) != 0 {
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

	var wires []string
	for _, key := range droppedKeys(prior, planned, d.GetRawConfig(), unsetOnRemoval[s[MetaResourcePath].Default.(string)]) {
		wires = append(wires, wireName(s, key))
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
	if method == crudUpdate || method == crudPost { // the settings of a menu without rows are set with a POST
		item = maps.Clone(item)
		for _, wire := range c.wires {
			delete(item, wire)
			item["!"+wire] = ""
		}
	}

	return c.Client.SendRequest(method, url, item, result)
}
