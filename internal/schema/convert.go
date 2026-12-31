package schema

import (
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strconv"

	"github.com/hashicorp/go-cty/cty"
)

// toGo converts a value to what ResourceData.Get returns: string, bool, int, float64, []any, map[string]any or *Set. A null
// or unknown value is the zero value.
func (s *Schema) toGo(value cty.Value) any {
	missing := value == cty.NilVal || value.IsNull() || !value.IsKnown()
	switch s.Type {
	case TypeString:
		if missing {
			return ""
		}
		return value.AsString()
	case TypeBool:
		return !missing && value.True()
	case TypeInt:
		if missing {
			return 0
		}
		number, _ := value.AsBigFloat().Int64()
		return int(number)
	case TypeFloat:
		if missing {
			return 0.0
		}
		number, _ := value.AsBigFloat().Float64()
		return number
	case TypeMap:
		result := map[string]any{}
		if !missing {
			for key, element := range value.AsValueMap() {
				if !element.IsNull() {
					result[key] = s.elementToGo(element)
				}
			}
		}
		return result
	}

	elements := []any{}
	if !missing {
		for _, element := range value.AsValueSlice() {
			elements = append(elements, s.elementToGo(element))
		}
	}
	if s.Type == TypeSet {
		return NewSet(s.setFunc(), elements)
	}
	return elements
}

func (s *Schema) setFunc() SchemaSetFunc {
	if s.Set != nil {
		return s.Set
	}
	if elem, ok := s.Elem.(*Resource); ok {
		return HashResource(elem)
	}
	return HashSchema(s.elem())
}

// elem returns the schema of the elements. A map without one has strings.
func (s *Schema) elem() *Schema {
	switch elem := s.Elem.(type) {
	case *Schema:
		return elem
	case ValueType:
		return &Schema{Type: elem}
	}
	return &Schema{Type: TypeString}
}

func (s *Schema) elementToGo(value cty.Value) any {
	elem, ok := s.Elem.(*Resource)
	if !ok || s.Type == TypeMap {
		return s.elem().toGo(value)
	}
	if !isObject(value) {
		return nil
	}
	result := map[string]any{}
	for name, attribute := range elem.Schema {
		result[name] = attribute.toGo(value.GetAttr(name))
	}
	return result
}

// fromGo converts what ResourceData.Set takes.
func (s *Schema) fromGo(value any) (cty.Value, error) {
	mismatch := func() (cty.Value, error) {
		return cty.NilVal, fmt.Errorf("a %s cannot hold a %T", s.Type, value)
	}
	if value == nil {
		return cty.NullVal(s.AttributeType()), nil
	}
	switch s.Type {
	case TypeString:
		switch value := value.(type) {
		case string:
			return cty.StringVal(value), nil
		case *string:
			if value == nil {
				return cty.NullVal(cty.String), nil
			}
			return cty.StringVal(*value), nil
		}
		return mismatch()
	case TypeBool:
		switch value := value.(type) {
		case bool:
			return cty.BoolVal(value), nil
		case string:
			parsed, err := strconv.ParseBool(value)
			return cty.BoolVal(parsed), err
		}
		return mismatch()
	case TypeInt, TypeFloat:
		switch value := value.(type) {
		case int:
			return cty.NumberIntVal(int64(value)), nil
		case int64:
			return cty.NumberIntVal(value), nil
		case float64:
			if s.Type == TypeInt && value != float64(int64(value)) {
				return mismatch()
			}
			return number(value), nil
		case string:
			parsed, err := cty.ParseNumberVal(value)
			if err != nil {
				return mismatch()
			}
			return parsed, nil
		}
		return mismatch()
	case TypeMap:
		entries := map[string]any{}
		switch value := value.(type) {
		case map[string]any:
			entries = value
		case map[string]string:
			for key, element := range value {
				entries[key] = element
			}
		default:
			return mismatch()
		}
		elements := map[string]cty.Value{}
		for key, entry := range entries {
			element, err := s.elem().fromGo(entry)
			if err != nil {
				return cty.NilVal, fmt.Errorf("%s: %w", key, err)
			}
			elements[key] = element
		}
		if len(elements) == 0 {
			return cty.MapValEmpty(s.AttributeType().ElementType()), nil
		}
		return cty.MapVal(elements), nil
	}

	var items []any
	switch value := value.(type) {
	case []any:
		items = value
	case *Set:
		items = value.List()
	case []string:
		for _, item := range value {
			items = append(items, item)
		}
	case []int:
		for _, item := range value {
			items = append(items, item)
		}
	case []map[string]any:
		for _, item := range value {
			items = append(items, item)
		}
	default:
		return mismatch()
	}
	elements := make([]cty.Value, 0, len(items))
	for i, item := range items {
		element, err := s.elementFromGo(item)
		if err != nil {
			return cty.NilVal, fmt.Errorf("%d: %w", i, err)
		}
		elements = append(elements, element)
	}

	return s.collection(elements), nil
}

// number has the shortest decimal form of value: a direct conversion would keep the binary fraction.
func number(value float64) cty.Value {
	parsed, _, err := big.ParseFloat(strconv.FormatFloat(value, 'f', -1, 64), 10, 512, big.ToNearestEven)
	if err != nil {
		return cty.NumberFloatVal(value)
	}
	return cty.NumberVal(parsed)
}

// collection makes the list or set of elements.
func (s *Schema) collection(elements []cty.Value) cty.Value {
	element := s.AttributeType().ElementType()
	switch {
	case s.Type == TypeSet && len(elements) == 0:
		return cty.SetValEmpty(element)
	case s.Type == TypeSet:
		return cty.SetVal(elements)
	case len(elements) == 0:
		return cty.ListValEmpty(element)
	}
	return cty.ListVal(elements)
}

func (s *Schema) elementFromGo(item any) (cty.Value, error) {
	elem, ok := s.Elem.(*Resource)
	if !ok {
		return s.elem().fromGo(item)
	}
	entries, ok := item.(map[string]any)
	if !ok && item != nil {
		return cty.NilVal, fmt.Errorf("a block cannot hold a %T", item)
	}
	for name := range entries {
		if elem.Schema[name] == nil {
			return cty.NilVal, fmt.Errorf("the block has no attribute %q", name)
		}
	}
	values := map[string]cty.Value{}
	for name, attribute := range elem.Schema {
		value, err := attribute.fromGo(entries[name])
		if err != nil {
			return cty.NilVal, fmt.Errorf("%s: %w", name, err)
		}
		values[name] = value
	}
	return cty.ObjectVal(values), nil
}

// filled replaces each null inside a block by the zero value. terraform-plugin-sdk stores blocks this way, and an output of
// the user can depend on it.
func (s *Schema) filled(value cty.Value) cty.Value {
	block, ok := s.Elem.(*Resource)
	if !ok || s.Type == TypeMap || value.IsNull() || !value.IsKnown() {
		return value
	}
	var elements []cty.Value
	for _, element := range value.AsValueSlice() {
		attributes := element.AsValueMap()
		for name, nested := range block.Schema {
			attributes[name] = nested.filled(attributes[name])
			if zero, err := nested.fromGo(nested.toGo(attributes[name])); attributes[name].IsNull() && !nested.WriteOnly && err == nil {
				attributes[name] = zero
			}
		}
		elements = append(elements, cty.ObjectVal(attributes))
	}
	return s.collection(elements)
}

// asEmptyAs gives what is empty inside a block the form that it has in prior: null or the zero value.
func (s *Schema) asEmptyAs(value, prior cty.Value) cty.Value {
	block, ok := s.Elem.(*Resource)
	if !ok || s.Type == TypeMap || value.IsNull() || prior == cty.NilVal || prior.IsNull() {
		return value
	}
	before := prior.AsValueSlice()
	var elements []cty.Value
	for i, element := range value.AsValueSlice() {
		if s.Type == TypeSet {
			same := s.filled(s.collection([]cty.Value{element}))
			i = slices.IndexFunc(before, func(other cty.Value) bool {
				return s.filled(s.collection([]cty.Value{other})).RawEquals(same)
			})
		}
		if i >= 0 && i < len(before) {
			attributes := element.AsValueMap()
			for name, nested := range block.Schema {
				was := before[i].GetAttr(name)
				if IsZero(attributes[name]) && IsZero(was) {
					attributes[name] = was
				} else {
					attributes[name] = nested.asEmptyAs(attributes[name], was)
				}
			}
			element = cty.ObjectVal(attributes)
		}
		elements = append(elements, element)
	}
	return s.collection(elements)
}

// asString is the form in which DiffSuppressFunc gets a value. Null is "".
func asString(value cty.Value) string {
	if value == cty.NilVal || value.IsNull() || !value.IsKnown() {
		return ""
	}
	switch value.Type() {
	case cty.String:
		return value.AsString()
	case cty.Bool:
		return strconv.FormatBool(value.True())
	case cty.Number:
		return value.AsBigFloat().Text('f', -1)
	}
	return ""
}

// IsZero says that a value means no more than an absent one: null, "", 0, false or an empty collection.
func IsZero(value cty.Value) bool {
	if value == cty.NilVal || value.IsNull() {
		return true
	}
	if !value.IsKnown() {
		return false
	}
	if value.Type().IsMapType() {
		return len(elementsOf(value, nil)) == 0
	}
	if value.Type().IsCollectionType() {
		return value.LengthInt() == 0
	}
	return slices.Contains([]string{"", "false", "0"}, asString(value)) && value.Type().IsPrimitiveType() &&
		(value.Type() != cty.String || value.AsString() == "")
}

// withAttr returns object with another value for an attribute.
func withAttr(object cty.Value, name string, value cty.Value) cty.Value {
	attributes := maps.Clone(object.AsValueMap())
	attributes[name] = value
	return cty.ObjectVal(attributes)
}
