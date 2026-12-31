package routeros

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// This file puts attributes back to a default: that of the schema, or the `unset` or default MikroTik documents. It serves two provider settings, both
// off by default. reset_removed_attributes resets what was removed from the configuration, and reset_settings_on_destroy
// what a destroyed settings resource had set. Which attributes the configuration has set is recorded in
// resource_unset_removed.go, also while both are off.

//go:embed reset_reference.json
var resetReferenceJSON []byte

type resetMenu struct {
	Unset    []string          `json:"unset"`
	Defaults map[string]string `json:"defaults"`
}

// resetReference holds the marks and the defaults of the CLI reference, see tools/schema_changes/fetch_reset_reference.py.
var resetReference = sync.OnceValue(func() map[string]resetMenu {
	var reference struct {
		Menus map[string]resetMenu `json:"menus"`
	}
	if err := json.Unmarshal(resetReferenceJSON, &reference); err != nil {
		panic(err)
	}
	for menu, names := range pairedDefaults {
		for _, name := range names {
			if value, ok := reference.Menus[menu].Defaults[name]; ok && !strings.Contains(value, "/") {
				reference.Menus[menu].Defaults[name] = value + "/" + value
			}
		}
	}
	return reference.Menus
})

// pairedDefaults are the properties that RouterOS prints as upload/download, while the reference has one value for both.
var pairedDefaults = map[string][]string{
	"/queue/simple": {"bucket-size", "burst-limit", "burst-threshold", "burst-time", "limit-at", "max-limit"},
}

// providerOnly are attributes that RouterOS never gets, so the router keeps nothing of them.
var providerOnly = []string{
	"cleanup_on_destroy", "enforce_order", "place_before", "renewal_trigger", "repull_triggers", "wait_for_running",
}

// recordedSkips are settings of the router that a resource sends itself, and therefore has in MetaSkipFields.
var recordedSkips = map[string][]string{"/container": {"envlists", "hosts", "labels", "mountlists"}}

// sameProperty are two attributes for one RouterOS property. The value stays managed if the configuration goes from one
// to the other.
var sameProperty = map[string]map[string]string{
	"/container": {
		"cmd": "cmd_args", "cmd_args": "cmd", "entrypoint": "entrypoint_args", "entrypoint_args": "entrypoint",
		"envlist": "envlists", "envlists": "envlist", "mounts": "mountlists", "mountlists": "mounts",
	},
	"/container/mounts": {"list": KeyName},
}

// formerNames are attributes that a read only fills if the state has them.
var formerNames = map[string][]string{"/container": {"envlist", "mounts"}}

// configuresProperty also finds a key that the configuration sets under its other name.
func configuresProperty(r *schema.Resource, config cty.Value, configured keyValues, key string) bool {
	other, ok := sameProperty[resourceMenu(r)][key]
	return configured.configures(key) || ok && r.Schema[other] != nil && !config.GetAttr(other).IsNull()
}

// removesProperty says that the plan already shows the removal of the property under its other name.
func removesProperty(r *schema.Resource, prior, planned cty.Value, key string) bool {
	other, ok := sameProperty[resourceMenu(r)][key]
	return ok && r.Schema[other] != nil && !prior.GetAttr(other).RawEquals(planned.GetAttr(other))
}

// rowAttributes name the entry that a resource manages. They are no settings of it.
var rowAttributes = []string{KeyName, "numbers", KeyInterface, "factory_name"}

// rowSelectors are the attributes that lead an update to another entry of the menu.
var rowSelectors = map[string]string{
	"/interface/ethernet/switch/port":           KeyName,
	"/interface/ethernet/switch/port-isolation": KeyName,
	"/interface/lte":                            KeyName,
	"/interface/w60g":                           KeyName,
	"/ip/hotspot/service-port":                  KeyName,
	"/ip/service":                               "numbers",
}

func selectsOtherRow(r *schema.Resource, prior, planned cty.Value) bool {
	name, ok := rowSelectors[resourceMenu(r)]
	return ok && !prior.GetAttr(name).RawEquals(planned.GetAttr(name))
}

// settingsMenus are the menus whose resource a destroy only takes out of the state. DefaultSystemDelete adds them.
var settingsMenus sync.Map

// settingsEntries are the menus where that depends on the entry.
var settingsEntries = map[string]func(state cty.Value) bool{
	"/interface/wireless": func(state cty.Value) bool {
		value := state.GetAttr("interface_type")
		return value.IsNull() || !strings.EqualFold(value.AsString(), "virtual")
	},
	"/system/logging/action": func(state cty.Value) bool {
		return slices.Contains([]string{"disk", "echo", "memory", "remote"}, state.GetAttr(KeyName).AsString())
	},
	"/tool/romon/port": func(state cty.Value) bool { return state.GetAttr(KeyInterface).AsString() == romonPortAll },
	"/tool/sniffer":    func(cty.Value) bool { return true },
}

func isSettings(menu string, state cty.Value) bool {
	if entry := settingsEntries[menu]; entry != nil {
		return entry(state)
	}
	_, ok := settingsMenus.Load(menu)
	return ok
}

// isCommand says that a resource holds no settings of a menu. A command must not run again because an argument is gone.
func isCommand(r *schema.Resource) bool {
	menu := resourceMenu(r)
	return r.Schema["result_json"] != nil || menu == localResourcePath || menu == "/interface/wifi/sniffer" ||
		menu == "/path" // routeros_move_items
}

// keyReset is how a `set` resets one key: {"!name": ""} or {"name": default}. The planned value is null for an unset.
type keyReset struct {
	word, argument string
	planned        cty.Value
}

// wireName translates a key as TerraformResourceDataToMikrotik does it.
func wireName(s map[string]*schema.Schema, key string) string {
	transforms := map[string]string{}
	if ts := s[MetaTransformSet]; ts != nil {
		transforms = loadTransformSet(ts.Default.(string), false)
	}
	maps.Copy(transforms, driftAttributeSlice.GetDriftMap(s[MetaResourcePath].Default.(string), false))

	if strings.Contains(key, ".") {
		key = SnakeToKebab(key)
	}
	if name, ok := transforms[key]; ok {
		key = name
	}
	return SnakeToKebab(key)
}

// resetOf finds the reset of a key that now has the value current. The default in the schema goes before the reference of
// MikroTik: the SDK plans it for a missing attribute, and with another value the plan would never be empty.
func resetOf(r *schema.Resource, key string, current cty.Value) (keyReset, bool) {
	name, _, isElement := strings.Cut(key, ".")
	attribute, wire, menu := r.Schema[name], wireName(r.Schema, key), resetReference()[resourceMenu(r)]
	if _, isBlock := attribute.Elem.(*schema.Resource); isBlock {
		return keyReset{}, false
	}
	if isElement || attribute.Default == nil {
		if slices.Contains(menu.Unset, wire) {
			return keyReset{word: "!" + wire, planned: cty.NullVal(current.Type())}, true
		}
		argument, ok := menu.Defaults[wire]
		if !ok {
			return keyReset{}, false
		}
		planned, ok := defaultValue(argument, current)
		return keyReset{word: wire, argument: argument, planned: planned}, ok
	}

	var argument string
	switch value := attribute.Default.(type) {
	case string:
		argument = value
	case bool:
		argument = BoolToMikrotikJSON(value)
	case int:
		argument = strconv.Itoa(value)
	case float64:
		argument = strconv.FormatFloat(value, 'f', -1, 64)
	default:
		return keyReset{}, false
	}
	planned, ok := defaultValue(argument, current)

	return keyReset{word: wire, argument: argument, planned: planned}, ok
}

// defaultValue converts a RouterOS word to the type of the value it replaces.
func defaultValue(word string, current cty.Value) (cty.Value, bool) {
	switch t := current.Type(); {
	case t == cty.String:
		// The state of a string attribute can hold a flag as RouterOS prints it.
		if current.IsKnown() && !current.IsNull() && slices.Contains([]string{"true", "false"}, current.AsString()) {
			word = BoolFromMikrotikJSONStr(word)
		}
		return cty.StringVal(word), true
	case t == cty.Bool:
		return cty.BoolVal(word == "yes"), word == "yes" || word == "no"
	case t == cty.Number:
		if number, err := strconv.ParseInt(word, 0, 64); err == nil {
			return cty.NumberIntVal(number), true
		}
		number, err := strconv.ParseFloat(word, 64)
		return cty.NumberFloatVal(number), err == nil
	case t.IsListType() || t.IsSetType():
		var elements []cty.Value
		if word != "" {
			for _, part := range strings.Split(word, ",") {
				element, ok := defaultValue(part, cty.NullVal(t.ElementType()))
				if !ok {
					return cty.NilVal, false
				}
				elements = append(elements, element)
			}
		}
		switch {
		case len(elements) == 0 && t.IsListType():
			return cty.ListValEmpty(t.ElementType()), true
		case len(elements) == 0:
			return cty.SetValEmpty(t.ElementType()), true
		case t.IsListType():
			return cty.ListVal(elements), true
		}
		return cty.SetVal(elements), true
	}
	return cty.NilVal, false
}

// atReset says that a reset would change nothing. An unset key has no value, so it never holds for one that has.
func atReset(r *schema.Resource, state cty.Value, key string, current cty.Value) bool {
	reset, ok := resetOf(r, key, current)
	if !ok || reset.planned.IsNull() || !current.IsKnown() {
		return false
	}
	return !current.IsNull() && sameValue(r, resourceDataOf(r, state), key, current, reset.planned)
}

// planResets plans the reset of the recorded keys that the configuration does not set any more. It returns the new plan,
// the keys it resets, and those that it can only name. A removal that the SDK plans itself is visible and stays as it is,
// but where RouterOS documents an unset, the update sends that instead of an empty value.
func planResets(r *schema.Resource, names, recorded []string, prior, planned, config cty.Value) (_ cty.Value, resets, kept []string) {
	before, configured := heldKeys(prior, names), setKeys(config, names)

	for _, key := range recorded {
		name, _, _ := strings.Cut(key, ".")
		value, ok := before[key]
		if !ok || configuresProperty(r, config, configured, key) || slices.Contains(unsetOnRemoval[resourceMenu(r)], name) {
			continue
		}
		after, hidden := heldKeys(planned, names)[key]
		if hidden && after.IsKnown() && !after.RawEquals(value) { // ComputedWhen makes it unknown, and that is no removal
			continue
		}

		reset, ok := resetOf(r, key, value)
		never := neverResets(resourceMenu(r), wireName(r.Schema, key))
		switch {
		case !hidden:
			if ok && !never && reset.planned.IsNull() {
				resets = append(resets, key)
			}
		case atReset(r, prior, key, value):
		case !ok || never:
			if !removesProperty(r, prior, planned, key) {
				kept = append(kept, key)
			}
		default:
			planned = withKey(planned, config, key, reset.planned)
			resets = append(resets, key)
		}
	}

	return planned, resets, kept
}

// destroyReset is what a destroy does with the attributes that the configuration had set.
type destroyReset struct {
	words       MikrotikItem
	reset, kept []string
	rewritten   bool // another resource has these settings now
}

func planDestroyReset(r *schema.Resource, names, recorded []string, state cty.Value) destroyReset {
	plan := destroyReset{words: MikrotikItem{}}
	keys, held := map[string]cty.Value{}, heldKeys(state, names)
	for _, key := range recorded {
		if value, ok := held[key]; ok {
			keys[key] = value
		}
	}
	for name, attribute := range r.Schema {
		switch {
		case reMetadataFields.MatchString(name) || state.GetAttr(name).IsNull():
		case attribute.Required && !attribute.WriteOnly && (!slices.Contains(rowAttributes, name) || resourceMenu(r) == "/system/identity"):
			// Not recorded, because only the configuration can set it.
			keys[name] = state.GetAttr(name)
		case isWriteOnlyVersionAttr(r.Schema, name):
			// The state never has the secret. Its version says that the configuration set one.
			secret := strings.TrimSuffix(name, writeOnlyVersionSuffix)
			keys[secret] = state.GetAttr(secret)
		}
	}

	for _, key := range slices.Sorted(maps.Keys(keys)) {
		reset, ok := resetOf(r, key, keys[key])
		switch {
		case atReset(r, state, key, keys[key]):
		case !ok || neverResets(resourceMenu(r), wireName(r.Schema, key)):
			plan.kept = append(plan.kept, key)
		default:
			plan.words[reset.word] = reset.argument
			plan.reset = append(plan.reset, key)
		}
	}

	return plan
}

const noReset = "MikroTik documents no default for them, or the default could destroy data, take away a protection or stop a login"

func (p destroyReset) warning(menu string) (summary, detail string) {
	if p.rewritten {
		return "Destroy did not reset the settings of " + menu,
			"Another resource wrote the same settings in this run, or a write to this menu failed. A reset could overwrite its " +
				"values, so the router keeps what it has. If you only renamed a resource, use a moved block."
	}
	summary = "Destroy keeps the settings of " + menu + " on the router"
	detail = "The resource leaves the state."
	if len(p.reset) != 0 {
		summary = "Destroy resets settings of " + menu + " on the router"
		detail += " The router gets the documented defaults of the attributes that the configuration had set: " + strings.Join(p.reset, ", ") + "."
	} else {
		detail += " There is nothing to reset: the provider has no record of an attribute that is set by the configuration and " +
			"differs from its documented default."
	}
	if len(p.kept) != 0 {
		detail += " The router keeps the values of these attributes: " + strings.Join(p.kept, ", ") + ". " + noReset + "."
	}
	return summary, detail
}

func keepsSettingsWarning(menu string) (summary, detail string) {
	return "Destroy keeps the settings of " + menu + " on the router",
		"RouterOS cannot delete these settings. The resource leaves the state, and the router keeps the values it has now. " +
			"To restore the documented defaults, set `reset_settings_on_destroy = true` in the provider block."
}

func protoWarning(summary, detail string) *tfprotov6.Diagnostic {
	return &tfprotov6.Diagnostic{Severity: tfprotov6.DiagnosticSeverityWarning, Summary: summary, Detail: detail}
}

// The SDK does not hand the private data to a resource, so the context carries what an apply has to reset.
type (
	updateResetKey   struct{}
	destroyResetKey  struct{}
	destroyWarnedKey struct{} // the plan has shown the warning
)

// withResets makes every update of the provider able to send the resets of its plan.
func withResets(p *schema.Provider) *schema.Provider {
	for _, r := range p.ResourcesMap {
		if name, ok := rowSelectors[resourceMenu(r)]; ok {
			r.OtherObjectWhen = []string{name}
		}
		update := r.UpdateContext
		if update == nil {
			continue
		}
		r.UpdateContext = func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			words, _ := ctx.Value(updateResetKey{}).(MikrotikItem)
			if len(words) == 0 {
				return update(ctx, d, m)
			}

			client := &resetClient{unsetClient: unsetClient{Client: m.(Client)}, menu: resourceMenu(r), words: words}
			diags := update(ctx, d, client)
			if !diags.HasError() && !client.sent {
				diags = append(diags, diag.Diagnostic{
					Severity: diag.Warning,
					Summary:  "Removed attributes were not reset",
					Detail:   "The update of " + client.menu + " sent no settings to the router. The next plan shows what is left.",
				})
			}
			return diags
		}
	}

	return p
}

// resetClient adds the resets to the `set` of the menu. The suppression also works during an apply, so without it the
// serializer sends the old value.
type resetClient struct {
	unsetClient
	menu  string
	words MikrotikItem
	sent  bool
}

func (c *resetClient) SendRequest(method crudMethod, url *URL, item MikrotikItem, result interface{}) error {
	isSet := method == crudUpdate && (url.Path == c.menu || strings.HasPrefix(url.Path, c.menu+"/*")) ||
		method == crudPost && (url.Path == c.menu || url.Path == c.menu+"/set")
	if isSet && item != nil {
		item = maps.Clone(item)
		for word, argument := range c.words {
			delete(item, strings.TrimPrefix(word, "!"))
			item[word] = argument
		}
		c.sent = true
	}

	return c.Client.SendRequest(method, url, item, result)
}

// resetSettings sends the resets of a destroy.
func resetSettings(s map[string]*schema.Schema, d *schema.ResourceData, words MikrotikItem, c Client) error {
	metadata, item := GetMetadata(s), maps.Clone(words)

	// The ID of a menu without entries is made up from its path, see SystemResourceRead. Some of these have the ID type Name.
	isEntry := d.Id() != settingsID(metadata.Path)
	if isEntry && (metadata.IdType == Name || strings.HasPrefix(d.Id(), "*")) {
		id, err := dynamicIdLookup(metadata.IdType, metadata.Path, c, d)
		if err != nil {
			return err
		}
		_, err = UpdateItem(&ItemId{Id, id}, metadata.Path, item, c)
		return err
	}

	path := metadata.Path
	if c.GetTransport() == TransportREST {
		path += "/set"
	}
	return c.SendRequest(crudPost, &URL{Path: path}, item, nil)
}

func resetOnDestroy(ctx context.Context, s map[string]*schema.Schema, d *schema.ResourceData, plan destroyReset, c Client) diag.Diagnostics {
	menu := s[MetaResourcePath].Default.(string)
	if len(plan.words) != 0 {
		err := resetSettings(s, d, plan.words, c)
		if errors.Is(err, errorNoLongerExists) {
			return diag.Diagnostics{{Severity: diag.Warning, Summary: errorNoLongerExists.Error()}}
		}
		if err != nil {
			// Terraform keeps the resource in the state, so the next destroy tries again.
			return diag.FromErr(fmt.Errorf("failed to reset the settings of %s: %w", menu, err))
		}
	}

	d.SetId("")
	if !plan.rewritten && (len(plan.kept) == 0 || ctx.Value(destroyWarnedKey{}) != nil) || c.GetExtraParams().SuppressSysODelWarn {
		return nil
	}
	summary, detail := plan.warning(menu)
	return diag.Diagnostics{{Severity: diag.Warning, Summary: summary, Detail: detail}}
}

func hidesDestroyWarning(ctx context.Context, c Client) bool {
	return c.GetExtraParams().SuppressSysODelWarn || ctx.Value(destroyWarnedKey{}) != nil
}

// destroyWarnedField is the field of the planned private data that says that the plan has shown the warning. There is no
// such plan for the destroy in a replacement, and then the apply has to warn.
const destroyWarnedField = "routeros_destroy_warned"

func (s *routerServer) warnOfDestroy(r *schema.Resource, names []string, req *tfprotov6.PlanResourceChangeRequest, resp *tfprotov6.PlanResourceChangeResponse) error {
	states, err := unpackStates(r, req.PriorState)
	if err != nil {
		return err
	}
	prior, menu, extra := states[0], resourceMenu(r), s.extraParams()
	if prior.IsNull() || !isSettings(menu, prior) || extra.SuppressSysODelWarn {
		return nil
	}

	if client, ok := s.provider.Meta().(*unconfiguredClient); ok && slices.Contains(client.unknown, "reset_settings_on_destroy") {
		resp.Diagnostics = append(resp.Diagnostics, protoWarning("It is not known yet if the destroy resets the settings of "+menu,
			"The value of the provider setting `reset_settings_on_destroy` is not known yet."))
		return nil
	}

	summary, detail := keepsSettingsWarning(menu)
	if extra.ResetSettingsOnDestroy {
		summary, detail = planDestroyReset(r, names, recordedKeys(req.PriorPrivate), prior).warning(menu)
	}
	resp.Diagnostics = append(resp.Diagnostics, protoWarning(summary, detail))
	resp.PlannedPrivate, err = setPrivateKeys(resp.PlannedPrivate, destroyWarnedField, []string{menu})

	return err
}

// menuWrites knows which entries of a menu this process has created or updated. The destroy of an old resource can come
// after the create of the new one for the same settings: with create_before_destroy, or in any order if the resource was
// renamed without a moved block. Its reset would then overwrite the new values.
type menuWrites struct {
	// A create or an update holds it for reading, a reset for writing. So a reset sees every write that has begun.
	lock sync.RWMutex
	rows sync.Map
}

// A write that failed can have reached any entry.
const anyRow = "any"

func (w *menuWrites) has(row string) bool {
	_, failed := w.rows.Load(anyRow)
	_, ok := w.rows.Load(row)
	return failed || ok
}

func (s *routerServer) writesOf(menu string) *menuWrites {
	writes, _ := s.writes.LoadOrStore(menu, &menuWrites{})
	return writes.(*menuWrites)
}

// settingsRow names the entry that a state is about. The ID of a menu without entries can be anything, see resetSettings.
func settingsRow(r *schema.Resource, state cty.Value) string {
	if state.IsNull() || !state.GetAttr("id").IsKnown() || state.GetAttr("id").IsNull() {
		return anyRow
	}
	if id := state.GetAttr("id").AsString(); GetMetadata(r.Schema).IdType == Name || strings.HasPrefix(id, "*") {
		return "ID " + id
	}
	return "settings"
}

// applyWrite runs a create or an update, and remembers the entry for a later destroy.
func (s *routerServer) applyWrite(ctx context.Context, r *schema.Resource, req *tfprotov6.ApplyResourceChangeRequest) (*tfprotov6.ApplyResourceChangeResponse, error) {
	menu := resourceMenu(r)
	if _, ok := settingsMenus.Load(menu); !ok && settingsEntries[menu] == nil || !s.extraParams().ResetSettingsOnDestroy {
		return s.fullProviderServer.ApplyResourceChange(ctx, req)
	}

	writes := s.writesOf(menu)
	writes.lock.RLock()
	defer writes.lock.RUnlock()

	resp, err := s.fullProviderServer.ApplyResourceChange(ctx, req)
	row := anyRow
	if err == nil && resp.NewState != nil {
		if states, err := unpackStates(r, resp.NewState); err == nil {
			row = settingsRow(r, states[0])
		}
	}
	writes.rows.Store(row, true)

	return resp, err
}

func (s *routerServer) applyDestroy(ctx context.Context, r *schema.Resource, names []string, prior cty.Value, req *tfprotov6.ApplyResourceChangeRequest) (*tfprotov6.ApplyResourceChangeResponse, error) {
	if len(privateKeys(req.PlannedPrivate, destroyWarnedField)) != 0 {
		ctx = context.WithValue(ctx, destroyWarnedKey{}, true)
	}
	if menu := resourceMenu(r); s.extraParams().ResetSettingsOnDestroy && !prior.IsNull() && isSettings(menu, prior) {
		writes := s.writesOf(menu)
		writes.lock.Lock()
		defer writes.lock.Unlock()

		plan := destroyReset{rewritten: true}
		if !writes.has(settingsRow(r, prior)) {
			plan = planDestroyReset(r, names, recordedKeys(req.PlannedPrivate), prior)
		}
		ctx = context.WithValue(ctx, destroyResetKey{}, plan)
	}

	resp, err := s.fullProviderServer.ApplyResourceChange(ctx, req)
	if err != nil || resp.NewState == nil {
		return resp, err
	}
	// After a refused destroy the object stays, and so does the record of what its configuration has set.
	states, err := unpackStates(r, resp.NewState)
	if err == nil && !states[0].IsNull() {
		resp.Private, err = recordKeys(resp.Private, recordedKeys(req.PlannedPrivate))
	}

	return resp, err
}
