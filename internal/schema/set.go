// Copyright IBM Corp. 2019, 2026
// SPDX-License-Identifier: MPL-2.0

package schema

import (
	"bytes"
	"fmt"
	"hash/crc32"
	"maps"
	"reflect"
	"slices"
	"strconv"
)

// Set holds the elements of a TypeSet. It is a reduced copy of the type in terraform-plugin-sdk: List returns the
// elements in the same order, because the order goes to the router.
type Set struct {
	F SchemaSetFunc
	m map[string]any
}

type SchemaSetFunc func(any) int

func NewSet(f SchemaSetFunc, items []any) *Set {
	s := &Set{F: f}
	for _, item := range items {
		s.Add(item)
	}
	return s
}

func (s *Set) Add(item any) {
	if s.m == nil {
		s.m = map[string]any{}
	}
	if code := s.hash(item); s.m[code] == nil {
		s.m[code] = item
	}
}

func (s *Set) Contains(item any) bool {
	_, ok := s.m[s.hash(item)]
	return ok
}

func (s *Set) Len() int { return len(s.m) }

// List returns the elements in the order of their hash codes.
func (s *Set) List() []any {
	result := make([]any, 0, len(s.m))
	for _, code := range slices.Sorted(maps.Keys(s.m)) {
		result = append(result, s.m[code])
	}
	return result
}

func (s *Set) Equal(raw any) bool {
	other, ok := raw.(*Set)
	return ok && len(s.m) == len(other.m) && reflect.DeepEqual(plain(s), plain(other))
}

func (s *Set) GoString() string { return fmt.Sprintf("*Set(%#v)", s.m) }

func (s *Set) hash(item any) string { return strconv.Itoa(max(s.F(item), -s.F(item))) }

func hashcode(s string) int { return int(crc32.ChecksumIEEE([]byte(s))) }

func HashString(v any) int { return hashcode(v.(string)) }

func HashSchema(s *Schema) SchemaSetFunc {
	return func(v any) int {
		var buf bytes.Buffer
		serializeForHash(&buf, v, s)
		return hashcode(buf.String())
	}
}

func HashResource(r *Resource) SchemaSetFunc {
	return func(v any) int {
		var buf bytes.Buffer
		serializeResourceForHash(&buf, v, r)
		return hashcode(buf.String())
	}
}

func serializeForHash(buf *bytes.Buffer, value any, s *Schema) {
	switch value := value.(type) {
	case nil:
	case bool:
		if value {
			buf.WriteByte('1')
		} else {
			buf.WriteByte('0')
		}
	case int:
		buf.WriteString(strconv.Itoa(value))
	case float64:
		buf.WriteString(strconv.FormatFloat(value, 'g', -1, 64))
	case string:
		buf.WriteString(value)
	case []any:
		buf.WriteByte('(')
		serializeElementsForHash(buf, value, s.Elem)
		buf.WriteByte(')')
	case *Set:
		buf.WriteByte('{')
		serializeElementsForHash(buf, value.List(), s.Elem)
		buf.WriteByte('}')
	case map[string]any:
		buf.WriteByte('[')
		for _, key := range slices.Sorted(maps.Keys(value)) {
			if value[key] != nil {
				fmt.Fprintf(buf, "%s:%v;", key, value[key])
			}
		}
		buf.WriteByte(']')
	default:
		panic(fmt.Sprintf("cannot hash a %T", value))
	}
	buf.WriteByte(';')
}

func serializeElementsForHash(buf *bytes.Buffer, elements []any, elem any) {
	for _, element := range elements {
		switch elem := elem.(type) {
		case *Schema:
			serializeForHash(buf, element, elem)
		case *Resource:
			buf.WriteByte('<')
			serializeResourceForHash(buf, element, elem)
			buf.WriteString(">;")
		}
	}
}

func serializeResourceForHash(buf *bytes.Buffer, value any, r *Resource) {
	attributes, ok := value.(map[string]any)
	if !ok {
		return
	}
	readOnly := func(s *Schema) bool { return !s.Required && !s.Optional }
	allReadOnly := !slices.ContainsFunc(slices.Collect(maps.Values(r.Schema)), func(s *Schema) bool { return !readOnly(s) })
	for _, name := range slices.Sorted(maps.Keys(r.Schema)) {
		if allReadOnly || !readOnly(r.Schema[name]) {
			buf.WriteString(name + ":")
			serializeForHash(buf, attributes[name], r.Schema[name])
		}
	}
}

// plain replaces every Set in a value by its elements, so that two values can be compared.
func plain(value any) any {
	switch value := value.(type) {
	case *Set:
		elements := map[string]any{}
		for code, element := range value.m {
			elements[code] = plain(element)
		}
		return elements
	case []any:
		elements := make([]any, len(value))
		for i, element := range value {
			elements[i] = plain(element)
		}
		return elements
	case map[string]any:
		elements := map[string]any{}
		for key, element := range value {
			elements[key] = plain(element)
		}
		return elements
	}
	return value
}
