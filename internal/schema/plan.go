package schema

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/go-cty/cty"
)

// DiffBackend holds the values of a plan for Resource.CustomizeDiff.
type DiffBackend interface {
	Id() string
	Get(key string) any
	GetOk(key string) (any, bool)
	GetChange(key string) (any, any)
	HasChange(key string) bool
	HasChanges(keys ...string) bool
	GetChangedKeysPrefix(prefix string) []string
	GetRawConfig() cty.Value
	GetRawState() cty.Value
	GetRawPlan() cty.Value
	NewValueKnown(key string) bool
	// SetNew and SetNewComputed change the planned value of a Computed attribute that the configuration does not set.
	SetNew(key string, value any) error
	SetNewComputed(key string) error
	// ForceNew makes the planned change of an attribute replace the resource.
	ForceNew(key string) error
}

// ResourceDiff is a plan that CustomizeDiff can read and change.
type ResourceDiff struct{ DiffBackend }

// Plan is what an apply will do.
type Plan struct {
	Planned         cty.Value
	RequiresReplace []cty.Path

	// Unchanged says that the plan differs from the prior state only by values that mean the same, such as an empty text
	// where the state has none. Terraform shows a change for it all the same, unless it gets the prior state as the plan.
	Unchanged bool
}

// Plan returns the planned state for a configuration. It keeps a prior value that means the same as the configured one, which
// Terraform does not always accept: see IsStrict.
//
// config has the prior value of an attribute in ignore_changes.
func (r *Resource) Plan(ctx context.Context, prior, config cty.Value, meta any) (Plan, error) {
	p := planner{d: r.NewData(Values{State: prior, Config: config}), create: !isObject(prior)}

	planned := map[string]cty.Value{}
	for name, s := range r.Schema {
		planned[name] = p.plan(s, name, attribute(prior, name), config.GetAttr(name), p.create)
	}
	planned["id"] = config.GetAttr("id")
	switch {
	case r.Schema["id"] != nil:
		planned["id"] = p.plan(r.Schema["id"], "id", attribute(prior, "id"), config.GetAttr("id"), p.create)
	case p.create && planned["id"].IsNull():
		planned["id"] = cty.UnknownVal(cty.String)
	case !p.create:
		planned["id"] = prior.GetAttr("id")
	}
	if config.Type().HasAttribute(timeoutsBlock) {
		planned[timeoutsBlock] = config.GetAttr(timeoutsBlock)
	}

	view := r.effective(prior, cty.ObjectVal(planned), config, nil)
	diff := &planDiff{values: r.newValues(Values{State: prior, Config: config, Plan: view}), replace: map[string]bool{}}
	if r.CustomizeDiff != nil {
		if err := r.CustomizeDiff(ctx, &ResourceDiff{DiffBackend: diff}, meta); err != nil {
			return Plan{}, err
		}
	}

	for name, value := range diff.plan.AsValueMap() {
		if !value.RawEquals(view.GetAttr(name)) {
			planned[name] = value
		}
	}
	if p.create {
		return Plan{Planned: cty.ObjectVal(planned)}, nil
	}
	result := Plan{Planned: r.PlanUnknown(cty.ObjectVal(planned), config, diff.changes)}
	if !config.IsWhollyKnown() {
		// DiffSuppressFunc can keep a removed value because another argument replaces it. An unknown one may turn out to be null.
		open := map[string]bool{}
		without := planner{d: r.NewData(Values{State: prior, Config: cty.UnknownAsNull(config)})}
		for name, s := range r.Schema {
			before, configured := attribute(prior, name), config.GetAttr(name)
			if configured.IsWhollyKnown() && s.DiffSuppressFunc != nil && !s.WriteOnly &&
				!p.plan(s, name, before, configured, false).RawEquals(without.plan(s, name, before, configured, false)) {
				result.Planned = withAttr(result.Planned, name, cty.UnknownVal(s.AttributeType()))
				open[name] = true
			}
		}
		if len(open) != 0 {
			result.Planned = r.PlanUnknown(result.Planned, config, func(name string) bool { return open[name] || diff.changes(name) })
		}
	}
	for _, name := range slices.Sorted(maps.Keys(r.Schema)) {
		s := r.Schema[name]
		if diff.changes(name) && (s.ForceNew || diff.replace[name] || blockForcesNew(s, attribute(prior, name), attribute(diff.plan, name))) {
			result.RequiresReplace = append(result.RequiresReplace, cty.GetAttrPath(name))
		}
	}

	result.Unchanged = len(result.RequiresReplace) == 0 && sameObject(prior, diff.plan)
	// The state has nothing where DiffSuppressFunc accepts the configured value, for example because another attribute
	// holds it. The update can save it, so that its later removal is a change. The same goes for an empty value if
	// DiffSuppressFunc says that it differs from none. It does not count as a change itself, so it must not be known here:
	// the final plan can turn out to be empty.
	for name, s := range r.Schema {
		before, configured := attribute(prior, name), config.GetAttr(name)
		if s.DiffSuppressFunc == nil || s.WriteOnly || !IsZero(before) || configured.IsNull() || !configured.IsWhollyKnown() || !IsZero(result.Planned.GetAttr(name)) {
			continue
		}
		differs := before.IsNull() && configured.Type().IsPrimitiveType() && !p.suppressed(s, name, before, configured)
		if !IsZero(configured) || differs {
			result.Planned = withAttr(result.Planned, name, cty.UnknownVal(s.AttributeType()))
		}
	}

	return result, nil
}

// PlanUnknown returns the plan of an update with an unknown value for each attribute that the changes can lead to. An unknown
// value is no change in itself, so it never replaces the resource. Whoever changes a plan afterwards has to call it again.
func (r *Resource) PlanUnknown(planned, config cty.Value, changes func(name string) bool) cty.Value {
	attributes := planned.AsValueMap()
	// Another object has other values, although the resource stays the same.
	otherObject := slices.ContainsFunc(r.OtherObjectWhen, changes)
	for name, s := range r.Schema {
		byRouter := s.Computed || s.DiffSuppressFunc != nil && s.Default == nil
		if config.GetAttr(name).IsNull() && (otherObject && byRouter && !s.WriteOnly || s.Computed && slices.ContainsFunc(s.ComputedWhen, changes)) {
			attributes[name] = cty.UnknownVal(s.AttributeType())
		}
	}
	if otherObject {
		attributes["id"] = cty.UnknownVal(cty.String)
	}
	return cty.ObjectVal(attributes)
}

// IsStrict says that Terraform accepts the plan of an update without UnsafeToUseLegacyTypeSystem. A planned value has to be
// the configured one, the prior one if both are not null, or any value if the configuration has none.
func (r *Resource) IsStrict(prior, config, planned cty.Value) bool {
	for name, s := range r.Schema {
		before, configured, value := attribute(prior, name), config.GetAttr(name), planned.GetAttr(name)
		block, isBlock := s.Block()
		switch {
		case value.RawEquals(configured), s.WriteOnly && value.IsNull(), configured.IsNull() && !s.WriteOnly,
			!isBlock && before != cty.NilVal && !before.IsNull() && value.RawEquals(before):
			continue
		case !isBlock || !value.IsKnown() || !configured.IsKnown() || value.IsNull() || value.LengthInt() != configured.LengthInt():
			return false
		}
		var olds []cty.Value
		if s.Type == TypeList && before != cty.NilVal && !before.IsNull() {
			olds = before.AsValueSlice()
		}
		elements := configured.AsValueSlice()
		for i, element := range value.AsValueSlice() {
			old := cty.NilVal
			if i < len(olds) {
				old = olds[i]
			}
			// Terraform cannot tell which element of a set is which, so it does not compare them.
			if !element.IsKnown() || s.Type == TypeList && !block.IsStrict(old, elements[i], element) {
				return false
			}
		}
	}
	return !config.Type().HasAttribute(timeoutsBlock) ||
		isStrictTimeouts(attribute(prior, timeoutsBlock), config.GetAttr(timeoutsBlock), planned.GetAttr(timeoutsBlock))
}

// isStrictTimeouts is IsStrict for the timeouts, which no schema declares. A plan without a change has the prior ones.
func isStrictTimeouts(prior, config, planned cty.Value) bool {
	switch {
	case planned.RawEquals(config):
		return true
	case !isObject(planned) || !isObject(config):
		return false
	}
	for name, value := range planned.AsValueMap() {
		configured := config.GetAttr(name)
		if !value.RawEquals(configured) && (value.IsNull() || configured.IsNull() || !isObject(prior) || !value.RawEquals(prior.GetAttr(name))) {
			return false
		}
	}
	return true
}

func sameObject(a, b cty.Value) bool {
	for name, value := range b.AsValueMap() {
		if name == timeoutsBlock { // the router does not know it
			continue
		}
		if !sameElements(attribute(a, name), value) {
			return false
		}
	}
	return true
}

// sameElements is sameValue, also for the blocks in a list.
func sameElements(a, b cty.Value) bool {
	if a == cty.NilVal || !b.IsWhollyKnown() {
		return false
	}
	if sameValue(a, b) {
		return true
	}
	if !b.Type().IsListType() || !b.Type().ElementType().IsObjectType() || a.IsNull() || b.IsNull() || a.LengthInt() != b.LengthInt() {
		return false
	}
	after := b.AsValueSlice()
	for i, before := range a.AsValueSlice() {
		if !isObject(before) || !isObject(after[i]) || !sameObject(before, after[i]) {
			return false
		}
	}
	return true
}

func blockForcesNew(s *Schema, prior, planned cty.Value) bool {
	block, ok := s.Elem.(*Resource)
	if !ok || s.Type != TypeList || !prior.IsKnown() || !planned.IsKnown() || prior.IsNull() || planned.IsNull() ||
		prior.LengthInt() != planned.LengthInt() {
		return false
	}
	after := planned.AsValueSlice()
	for i, before := range prior.AsValueSlice() {
		for name, nested := range block.Schema {
			if nested.ForceNew && !sameValue(before.GetAttr(name), after[i].GetAttr(name)) {
				return true
			}
		}
	}
	return false
}

// sameValue takes an absent and a zero value for the same.
func sameValue(a, b cty.Value) bool {
	switch {
	case a == cty.NilVal:
		return b == cty.NilVal || IsZero(b)
	case b == cty.NilVal:
		return IsZero(a)
	}
	return IsZero(a) && IsZero(b) || a.RawEquals(b)
}

type planner struct {
	d      *ResourceData
	create bool
}

// plan returns the planned value of one attribute or block. key names it for DiffSuppressFunc. isNew says that there is no
// prior object, or no prior block.
func (p *planner) plan(s *Schema, key string, prior, config cty.Value, isNew bool) cty.Value {
	if prior == cty.NilVal {
		prior = cty.NullVal(config.Type())
	}
	if s.WriteOnly {
		return cty.NullVal(config.Type())
	}
	if block, ok := s.Block(); ok {
		return p.planBlocks(s, block, key, prior, config)
	}

	if config.IsNull() {
		return p.planAbsent(s, key, prior, isNew)
	}
	if !config.IsKnown() || isNew {
		return config
	}
	if s.Type == TypeMap && !config.IsWhollyKnown() {
		return cty.UnknownVal(config.Type()) // as in terraform-plugin-sdk: an element can turn out to be null, which is none
	}
	// Terraform plans again when everything is known, and a value that was known before must stay the same. So it must not
	// depend on another one, not even on the next in the same list.
	if prior.IsNull() {
		if IsZero(config) || p.suppressed(s, key, prior, config) {
			return prior
		}
		return config
	}
	if block, ok := s.Elem.(*Resource); ok && s.Type == TypeList && !IsZero(config) {
		return p.merge(s, block, key, prior, config)
	}
	if s.Type == TypeMap {
		if maps.EqualFunc(elementsOf(prior, nil), elementsOf(config, nil), cty.Value.RawEquals) {
			return prior
		}
		return p.mergeMaps(s, key, prior, config, nil)
	}
	if !config.IsWhollyKnown() {
		return config
	}
	if prior.RawEquals(config) || p.equivalent(s, key, prior, config) {
		return prior
	}
	// As in terraform-plugin-sdk: an empty text and an empty list of blocks leave the value to the router.
	if _, isBlock := s.Elem.(*Resource); s.Computed && (s.Type == TypeString || isBlock) && IsZero(config) {
		return prior
	}
	return config
}

func (p *planner) planAbsent(s *Schema, key string, prior cty.Value, isNew bool) cty.Value {
	null := cty.NullVal(prior.Type())
	if value, err := s.DefaultValue(); err == nil && value != nil && !s.ReadOnly() {
		if byDefault, err := s.fromGo(value); err == nil {
			// A null value in the state of an older version, or after an import, means the same as an empty default.
			suppressed := p.suppressed(s, key, prior, byDefault)
			switch {
			case !isNew && (suppressed || sameValue(prior, byDefault)):
				return prior
			case !suppressed:
				return byDefault
			case strings.HasPrefix(key, "___"): // the metadata, which no router knows
				return null
			}
			return cty.UnknownVal(prior.Type())
		}
	}

	switch {
	case isNew && (s.Computed || s.DiffSuppressFunc != nil):
		return cty.UnknownVal(prior.Type()) // the router fills it in
	case isNew:
		return null
	case s.Computed || IsZero(prior) || p.suppressed(s, key, prior, null):
		return prior
	}
	return null
}

// suppressed says that DiffSuppressFunc takes both values for the same. It gets every difference on its own, with the keys
// of terraform-plugin-sdk: the size of a collection as "name.#", and its elements as "name.0" or "name.<hash>".
func (p *planner) suppressed(s *Schema, key string, prior, next cty.Value) bool {
	if s.DiffSuppressFunc == nil || !prior.IsWhollyKnown() || !next.IsWhollyKnown() {
		return false
	}
	same := func(key string, old, new cty.Value) bool {
		return s.DiffSuppressFunc(key, asString(old), asString(new), p.d)
	}
	var before, after map[string]cty.Value
	switch s.Type {
	case TypeMap:
		before, after = elementsOf(prior, nil), elementsOf(next, nil)
	case TypeList, TypeSet:
		if _, ok := s.Elem.(*Resource); ok {
			return false
		}
		before, after = elementsOf(prior, s), elementsOf(next, s)
		if len(before) != len(after) && !s.DiffSuppressFunc(key+".#", fmt.Sprint(len(before)), fmt.Sprint(len(after)), p.d) {
			return false
		}
	default:
		return same(key, prior, next)
	}
	none := cty.NullVal(cty.String)
	for name, old := range before {
		value, ok := after[name]
		if !ok {
			value = none
		}
		if (!ok || !value.RawEquals(old)) && !same(key+"."+name, old, value) {
			return false
		}
	}
	for name, value := range after {
		if _, ok := before[name]; !ok && !same(key+"."+name, none, value) {
			return false
		}
	}
	return true
}

// elementsOf returns the elements of a map, or those of the list or set s by index or hash.
func elementsOf(value cty.Value, s *Schema) map[string]cty.Value {
	if value.IsNull() {
		return nil
	}
	if s == nil {
		elements := maps.Clone(value.AsValueMap())
		maps.DeleteFunc(elements, func(_ string, element cty.Value) bool { return element.IsNull() }) // null is absent
		return elements
	}
	elements := map[string]cty.Value{}
	for i, element := range value.AsValueSlice() {
		name := fmt.Sprint(i)
		if s.Type == TypeSet {
			name = (&Set{F: s.setFunc()}).hash(s.elementToGo(element))
		}
		elements[name] = element
	}
	return elements
}

// equivalent says that the prior and the configured value mean the same.
func (p *planner) equivalent(s *Schema, key string, prior, config cty.Value) bool {
	if block, ok := s.Elem.(*Resource); ok {
		return !prior.IsNull() && s.Type == TypeList && prior.LengthInt() == config.LengthInt() &&
			p.merge(s, block, key, prior, config).RawEquals(prior)
	}
	if s.StateFunc != nil && s.StateFunc(asString(prior)) == s.StateFunc(asString(config)) {
		return true
	}
	return p.suppressed(s, key, prior, config)
}

// mergeMaps returns the configured elements, with the prior ones where the suppression takes both for the same.
func (p *planner) mergeMaps(s *Schema, key string, prior, config cty.Value, removed []string) cty.Value {
	before, elements := prior.AsValueMap(), maps.Clone(config.AsValueMap())
	if elements == nil {
		elements = map[string]cty.Value{}
	}
	for name, old := range before {
		value, ok := elements[name]
		if !ok {
			value = cty.NullVal(old.Type())
		}
		if s.DiffSuppressFunc != nil && !slices.Contains(removed, key+"."+name) && s.DiffSuppressFunc(key+"."+name, asString(old), asString(value), p.d) {
			elements[name] = old
		}
	}
	maps.DeleteFunc(elements, func(_ string, element cty.Value) bool { return element.IsNull() }) // null is absent
	if len(elements) == 0 {
		return cty.MapValEmpty(config.Type().ElementType())
	}
	return cty.MapVal(elements)
}

// merge does the same for a list of objects that is an attribute.
func (p *planner) merge(s *Schema, block *Resource, key string, prior, config cty.Value) cty.Value {
	olds, elements := prior.AsValueSlice(), config.AsValueSlice()
	for i, element := range elements {
		if i >= len(olds) || !isObject(olds[i]) || !isObject(element) {
			continue
		}
		attributes := element.AsValueMap()
		for name, nested := range block.Schema {
			attributes[name] = p.plan(nested, fmt.Sprintf("%s.%d.%s", key, i, name), olds[i].GetAttr(name), attributes[name], false)
		}
		elements[i] = cty.ObjectVal(attributes)
	}
	return s.collection(elements)
}

// effective returns the plan that the functions of the resource see. An unknown value that the configuration does not have
// is the prior one here. removed are the map elements, as "name.element", that the update takes away although they are
// suppressed.
func (r *Resource) effective(prior, planned, config cty.Value, removed []string) cty.Value {
	if !isObject(prior) || !isObject(planned) || !isObject(config) {
		return planned
	}
	p := planner{d: r.NewData(Values{State: prior, Config: config})}
	attributes := planned.AsValueMap()
	otherObject := slices.ContainsFunc(r.OtherObjectWhen, func(name string) bool {
		return !sameValue(attribute(prior, name), attribute(planned, name))
	})
	for name, s := range r.Schema {
		// The plan has the configured value, except for an element in ignore_changes. In an apply config lacks that.
		before, after := attribute(prior, name), attributes[name]
		if configured := config.GetAttr(name); s.DiffSuppressFunc != nil && !s.WriteOnly && before != cty.NilVal && before.IsNull() && !after.IsKnown() &&
			configured.Type().IsPrimitiveType() && configured.IsKnown() && !configured.IsNull() && IsZero(configured) {
			// Plan has it as unknown, so that the update can save it. The read can depend on it: null and empty differ here.
			attributes[name] = configured
			continue
		}
		if (otherObject && !s.ReadOnly() || len(s.ComputedWhen) != 0) && before != cty.NilVal && !after.IsKnown() && config.GetAttr(name).IsNull() {
			// Only Terraform has to know that it can change. The update would send a zero value for it.
			attributes[name] = before
			continue
		}
		if _, isBlock := s.Block(); before == cty.NilVal || isBlock || s.WriteOnly || config.GetAttr(name).IsNull() || before.IsNull() || after.IsNull() ||
			!after.IsWhollyKnown() || after.RawEquals(before) {
			continue
		}
		if s.Type == TypeMap {
			attributes[name] = p.mergeMaps(s, name, before, after, removed)
		} else if block, ok := s.Elem.(*Resource); ok && s.Computed {
			attributes[name] = p.merge(s, block, name, before, after)
		}
	}
	return cty.ObjectVal(attributes)
}

// planBlocks plans as many blocks as the configuration has.
func (p *planner) planBlocks(s *Schema, block *Resource, key string, prior, config cty.Value) cty.Value {
	if config.IsNull() || !config.IsKnown() {
		return config
	}
	var olds []cty.Value
	if !prior.IsNull() && prior.IsKnown() {
		olds = prior.AsValueSlice()
	}

	var elements []cty.Value
	for i, element := range config.AsValueSlice() {
		if !isObject(element) {
			elements = append(elements, element)
			continue
		}
		old := cty.NilVal
		if s.Type == TypeSet {
			old = p.findBlock(block, olds, element)
		} else if i < len(olds) {
			old = olds[i]
		}
		attributes := map[string]cty.Value{}
		for name, nested := range block.Schema {
			attributes[name] = p.plan(nested, fmt.Sprintf("%s.%d.%s", key, i, name), attribute(old, name), element.GetAttr(name), old == cty.NilVal)
		}
		elements = append(elements, cty.ObjectVal(attributes))
	}

	return s.collection(elements)
}

// findBlock finds the prior element of a set that has all the configured values.
func (p *planner) findBlock(block *Resource, olds []cty.Value, config cty.Value) cty.Value {
	for _, old := range olds {
		matches := true
		for name, s := range block.Schema {
			value := config.GetAttr(name)
			if !s.WriteOnly && !value.IsNull() && !sameValue(old.GetAttr(name), value) {
				matches = false
			}
		}
		if matches {
			return old
		}
	}
	return cty.NilVal
}

// planDiff is the DiffBackend.
type planDiff struct {
	*values
	replace map[string]bool
}

// changes says that the plan has another value for an attribute, or an unknown one.
func (d *planDiff) changes(name string) bool {
	planned := attribute(d.plan, name)
	return planned != cty.NilVal && (!planned.IsWhollyKnown() || !sameValue(attribute(d.state, name), planned))
}

func (d *planDiff) GetChangedKeysPrefix(prefix string) []string {
	var names []string
	for name := range d.r.Schema {
		if strings.HasPrefix(name, prefix) && d.changes(name) {
			names = append(names, name)
		}
	}
	return names
}

func (d *planDiff) NewValueKnown(key string) bool {
	_, value := d.lookup(d.plan, key)
	return value == cty.NilVal || value.IsWhollyKnown()
}

func (d *planDiff) plannable(key string) (*Schema, error) {
	s := d.r.Schema[key]
	switch {
	case s == nil:
		return nil, fmt.Errorf("%s: the resource has no such attribute", key)
	case !s.Computed:
		return nil, fmt.Errorf("%s: only a Computed attribute can get another planned value", key)
	}
	return s, nil
}

func (d *planDiff) SetNew(key string, value any) error {
	s, err := d.plannable(key)
	if err != nil {
		return err
	}
	planned, err := s.fromGo(value)
	if err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	d.replan(key, planned)
	return nil
}

func (d *planDiff) SetNewComputed(key string) error {
	s, err := d.plannable(key)
	if err != nil {
		return err
	}
	d.replan(key, cty.UnknownVal(s.AttributeType()))
	return nil
}

// replan leaves a configured value as it is: Terraform accepts no other. With ignore_changes the prior value is configured.
func (d *planDiff) replan(key string, value cty.Value) {
	if attribute(d.config, key).IsNull() {
		d.plan = withAttr(d.plan, key, value)
	}
}

func (d *planDiff) ForceNew(key string) error {
	if !d.changes(key) {
		return fmt.Errorf("%s: a value that does not change cannot replace the resource", key)
	}
	d.replace[key] = true
	return nil
}
