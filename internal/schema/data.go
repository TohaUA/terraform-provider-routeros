package schema

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/go-cty/cty"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
)

// Backend holds the values of a resource during one operation. internal/sdkadapter has the one around the SDK.
type Backend interface {
	Id() string
	SetId(id string)
	IsNewResource() bool
	// Get returns the value of "name", "block.0.name", "map.element" or "list.#", never nil for a known name.
	Get(key string) any
	// GetOk also says whether the value is not the zero value.
	GetOk(key string) (any, bool)
	Set(key string, value any) error
	GetChange(key string) (any, any)
	HasChange(key string) bool
	HasChanges(keys ...string) bool
	HasChangesExcept(keys ...string) bool
	GetRawConfig() cty.Value
	GetRawConfigAt(path cty.Path) (cty.Value, diag.Diagnostics)
	GetRawState() cty.Value
	GetRawPlan() cty.Value
	// Partial makes a failed update keep the prior state.
	Partial(on bool)
	Timeout(operation string) time.Duration
	Identity() (*IdentityData, error)
	// InState says that the state will have a value for the attribute, also a zero one.
	InState(name string) bool
}

// ResourceData is what the functions of a resource read and write.
type ResourceData struct{ Backend }

// IdentityData is the identity of a resource. All its values are strings.
type IdentityData struct {
	Values map[string]string
	// Store takes a changed value, if somebody else keeps the identity.
	Store func(name, value string) error
}

func (i *IdentityData) Get(name string) any { return i.Values[name] }

func (i *IdentityData) Set(name string, value any) error {
	text, ok := value.(string)
	if !ok {
		return fmt.Errorf("the identity attribute %q cannot hold a %T", name, value)
	}
	if i.Store != nil {
		return i.Store(name, text)
	}
	i.Values[name] = text
	return nil
}

// Values are the objects of an operation. Any of them can be left out.
type Values struct {
	State, Plan, Config cty.Value
	Identity            map[string]string

	// Removed are the map elements, as "name.element", that an update takes away although DiffSuppressFunc hides that.
	Removed []string
}

// values is the Backend without the SDK.
type values struct {
	r        *Resource
	id       string
	isNew    bool
	partial  bool
	state    cty.Value
	plan     cty.Value
	config   cty.Value
	set      map[string]cty.Value
	timeouts map[string]time.Duration
	identity *IdentityData
}

// NewData returns the data for one operation of r.
func (r *Resource) NewData(v Values) *ResourceData { return &ResourceData{Backend: r.newValues(v)} }

func (d *values) identityValues() map[string]string {
	if d.identity == nil {
		return nil
	}
	return d.identity.Values
}

func (r *Resource) newValues(v Values) *values {
	null := cty.NullVal(r.ImpliedType())
	for _, object := range []*cty.Value{&v.State, &v.Plan, &v.Config} {
		if *object == cty.NilVal {
			*object = null
		}
	}
	d := &values{r: r, state: v.State, plan: v.Plan, config: v.Config, set: map[string]cty.Value{}, timeouts: r.timeouts(v.Config)}
	if r.Identity != nil {
		d.identity = &IdentityData{Values: map[string]string{}}
		for name := range r.Identity.SchemaFunc() {
			d.identity.Values[name] = v.Identity[name]
		}
	}
	if isObject(d.state) {
		d.id = asString(d.state.GetAttr("id"))
	}
	if !isObject(v.Config) && isObject(d.state) {
		d.timeouts = r.timeouts(d.state)
	}
	return d
}

func (d *values) Id() string                             { return d.id }
func (d *values) SetId(id string)                        { d.id = id }
func (d *values) IsNewResource() bool                    { return d.isNew }
func (d *values) Partial(on bool)                        { d.partial = on }
func (d *values) GetRawConfig() cty.Value                { return d.config }
func (d *values) GetRawState() cty.Value                 { return d.state }
func (d *values) GetRawPlan() cty.Value                  { return d.plan }
func (d *values) Timeout(operation string) time.Duration { return d.timeouts[operation] }

func (d *values) Identity() (*IdentityData, error) {
	if d.identity == nil {
		return nil, errors.New("the resource has no identity")
	}
	return d.identity, nil
}

func (d *values) GetRawConfigAt(path cty.Path) (cty.Value, diag.Diagnostics) {
	if !isObject(d.config) {
		return cty.DynamicVal, diag.Errorf("the configuration is empty")
	}
	value, err := path.Apply(d.config)
	if err != nil {
		return cty.DynamicVal, diag.Errorf("the configuration has no such value: %v", err)
	}
	return value, nil
}

// planned returns the object that an operation works towards.
func (d *values) planned() cty.Value {
	if isObject(d.plan) {
		return d.plan
	}
	return d.state
}

func attribute(object cty.Value, name string) cty.Value {
	if !isObject(object) || !object.Type().HasAttribute(name) {
		return cty.NilVal
	}
	return object.GetAttr(name)
}

// lookup finds the schema and the value of a key inside object. A count has no schema of its own.
func (d *values) lookup(object cty.Value, key string) (*Schema, cty.Value) {
	parts := strings.Split(key, ".")
	s := d.r.Schema[parts[0]]
	if parts[0] == "id" && s == nil {
		s = &Schema{Type: TypeString}
	}
	if s == nil {
		return nil, cty.NilVal
	}
	return find(s, attribute(object, parts[0]), parts[1:])
}

func find(s *Schema, value cty.Value, parts []string) (*Schema, cty.Value) {
	if len(parts) == 0 {
		return s, value
	}
	known := value != cty.NilVal && !value.IsNull() && value.IsKnown()
	if parts[0] == "#" || parts[0] == "%" {
		count := 0
		if known {
			count = value.LengthInt()
		}
		return &Schema{Type: TypeInt}, cty.NumberIntVal(int64(count))
	}

	element := cty.NilVal
	switch s.Type {
	case TypeMap:
		// The name of an element can have a dot.
		if known {
			element = value.AsValueMap()[strings.Join(parts, ".")]
		}
		return s.elem(), element
	case TypeList, TypeSet:
		if index, err := strconv.Atoi(parts[0]); err == nil && known && index >= 0 && index < value.LengthInt() {
			element = value.AsValueSlice()[index]
		}
	default:
		return nil, cty.NilVal
	}
	block, ok := s.Elem.(*Resource)
	if !ok {
		return find(s.elem(), element, parts[1:])
	}
	if len(parts) == 1 {
		return &Schema{Type: TypeMap, Elem: block}, element
	}
	if block.Schema[parts[1]] == nil {
		return nil, cty.NilVal
	}
	return find(block.Schema[parts[1]], attribute(element, parts[1]), parts[2:])
}

func (d *values) goValue(object cty.Value, key string) any {
	s, value := d.lookup(object, key)
	if s == nil {
		return nil
	}
	if block, ok := s.Elem.(*Resource); ok && s.Type == TypeMap {
		return (&Schema{Type: TypeList, Elem: block}).elementToGo(value)
	}
	result := s.toGo(value)
	if text, ok := result.(string); ok && s.StateFunc != nil && text != "" {
		return s.StateFunc(text)
	}
	return result
}

func (d *values) Get(key string) any {
	if key == "id" && d.r.Schema["id"] == nil {
		return d.id
	}
	name, _, _ := strings.Cut(key, ".")
	if value, ok := d.set[name]; ok {
		return d.goValue(cty.ObjectVal(map[string]cty.Value{name: value}), key)
	}
	return d.goValue(d.planned(), key)
}

func (d *values) GetOk(key string) (any, bool) {
	value := d.Get(key)
	return value, !isZeroGo(value)
}

func isZeroGo(value any) bool {
	switch value := value.(type) {
	case nil:
		return true
	case *Set:
		return value.Len() == 0
	case []any:
		return len(value) == 0
	case map[string]any:
		return len(value) == 0
	}
	return reflect.ValueOf(value).IsZero()
}

func (d *values) Set(key string, value any) error {
	s := d.r.Schema[key]
	if s == nil {
		return fmt.Errorf("%s: the resource has no such attribute", key)
	}
	converted, err := s.fromGo(value)
	if err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	if s.ReadOnly() {
		converted = s.filled(converted)
	}
	d.set[key] = converted
	return nil
}

func (d *values) GetChange(key string) (any, any) {
	return d.goValue(d.state, key), d.goValue(d.planned(), key)
}

func (d *values) HasChange(key string) bool {
	before, after := d.GetChange(key)
	return !reflect.DeepEqual(plain(before), plain(after))
}

func (d *values) HasChanges(keys ...string) bool { return slices.ContainsFunc(keys, d.HasChange) }

func (d *values) HasChangesExcept(keys ...string) bool {
	for name := range d.r.Schema {
		if !contains(keys, name) && d.HasChange(name) {
			return true
		}
	}
	return false
}

func (d *values) InState(name string) bool {
	value, ok := d.set[name]
	if !ok {
		value = attribute(d.planned(), name)
	}
	return value != cty.NilVal && !value.IsNull() && value.IsKnown()
}

// object returns the new state: what was set, else what base has. Nothing in it is unknown, and no write-only value is in it.
func (d *values) object(base cty.Value) cty.Value {
	result := map[string]cty.Value{}
	for name, attributeType := range d.r.ImpliedType().AttributeTypes() {
		value, ok := d.set[name]
		if !ok {
			value = attribute(base, name)
		}
		if value == cty.NilVal {
			value = cty.NullVal(attributeType)
		}
		if s := d.r.Schema[name]; s != nil {
			value = s.stored(value)
		}
		result[name] = value
	}
	if d.id != "" {
		result["id"] = cty.StringVal(d.id)
	}
	return cty.ObjectVal(result)
}

// stored returns the form of a value in a state.
func (s *Schema) stored(value cty.Value) cty.Value {
	switch block, ok := s.Elem.(*Resource); {
	case s.WriteOnly || !value.IsKnown():
		return cty.NullVal(value.Type())
	case !ok || value.IsNull() || value.IsWhollyKnown() && !block.hasWriteOnly():
		if !value.IsWhollyKnown() {
			return cty.UnknownAsNull(value)
		}
		return value
	default:
		var elements []cty.Value
		for _, element := range value.AsValueSlice() {
			attributes := element.AsValueMap()
			for name, nested := range block.Schema {
				attributes[name] = nested.stored(attributes[name])
			}
			elements = append(elements, cty.ObjectVal(attributes))
		}
		return s.collection(elements)
	}
}

func (r *Resource) hasWriteOnly() bool {
	for _, s := range r.Schema {
		if block, ok := s.Elem.(*Resource); s.WriteOnly || ok && block.hasWriteOnly() {
			return true
		}
	}
	return false
}
