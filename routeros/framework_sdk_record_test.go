package routeros

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/go-cty/cty"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// The comparisons with SDKv2 take its side from this record: each input, and what SDKv2 did with it. How to make it is in
// tools/framework-parity/README.md. The differences that are intended are in lists beside the tests, never in the record.
const sdkRecordFile = "testdata/sdkv2_record.json.gz"

// SDK=live runs SDKv2 instead of reading the record. SDK=record does it too, and writes the record. SDK_ONLY limits both to
// the resources that match.
var (
	sdkMode     = os.Getenv("SDK")
	sdkOnly     = regexp.MustCompile(os.Getenv("SDK_ONLY"))
	sdkIsPart   = os.Getenv("SDK_ONLY") != ""
	sdkRecorded = map[string]*recordedResource{} // what this run has recorded
	sdkRecordMu sync.Mutex
)

type recordedResource struct {
	Commit     string                     `json:"commit"`
	Attributes []string                   `json:"attributes"` // those in a block as "block.attribute"
	Cases      map[string]json.RawMessage `json:"cases"`      // by the name of the comparison
}

var sdkRecord = sync.OnceValues(func() (map[string]*recordedResource, error) {
	packed, err := os.ReadFile(sdkRecordFile)
	if err != nil {
		return nil, err
	}
	reader, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, err
	}
	record := map[string]*recordedResource{}
	return record, json.NewDecoder(reader).Decode(&record)
})

type sdkCase[I, O any] struct {
	In  I `json:"in"`
	Out O `json:"out"`
}

// sdkCases returns the cases of one comparison for a resource. generate calls run for each input, and it can depend on what
// SDKv2 did. It runs with the record too, which must have the same inputs: otherwise the tests have changed since.
func sdkCases[I, O any](t *testing.T, comparison, name string, sdk func(I) O, generate func(run func(I) O)) []sdkCase[I, O] {
	t.Helper()
	if sdkMode == "" {
		record, err := sdkRecord()
		if err != nil {
			t.Fatal(err)
		}
		if record[name] == nil || record[name].Cases[comparison] == nil {
			t.Errorf("%s: the record of SDKv2 has nothing for %s", name, comparison)
			return nil
		}
		var cases []sdkCase[I, O]
		if err := json.Unmarshal(record[name].Cases[comparison], &cases); err != nil {
			t.Fatal(err)
		}
		count, same := 0, true
		generate(func(in I) (out O) {
			if count++; count > len(cases) {
				return out
			}
			same = same && reflect.DeepEqual(asRecorded(t, in), cases[count-1].In)
			return cases[count-1].Out
		})
		if !same || count != len(cases) {
			t.Errorf("%s: the tests have other inputs for %s than the record of SDKv2, so it has to be made anew", name, comparison)
		}
		return cases
	}

	cases := []sdkCase[I, O]{}
	generate(func(in I) O {
		// A live result goes the way of a recorded one, so that both modes compare the same.
		c := asRecorded(t, sdkCase[I, O]{In: in})
		c.Out = sdk(c.In)
		c = asRecorded(t, c)
		cases = append(cases, c)
		return c.Out
	})
	packed, err := json.Marshal(cases)
	if err != nil {
		t.Fatal(err)
	}
	sdkRecordMu.Lock()
	defer sdkRecordMu.Unlock()
	if sdkRecorded[name] == nil {
		sdkRecorded[name] = &recordedResource{
			Commit: os.Getenv("SDK_COMMIT"), Attributes: attributePaths(NewProvider().ResourcesMap[name].Schema, ""), Cases: map[string]json.RawMessage{},
		}
	}
	sdkRecorded[name].Cases[comparison] = packed
	return cases
}

func attributePaths(attributes map[string]*schema.Schema, prefix string) (paths []string) {
	for _, name := range slices.Sorted(maps.Keys(attributes)) {
		paths = append(paths, prefix+name)
		if block, ok := attributes[name].Elem.(*schema.Resource); ok {
			paths = append(paths, attributePaths(block.Schema, prefix+name+".")...)
		}
	}
	return paths
}

func asRecorded[T any](t *testing.T, value T) (recorded T) {
	t.Helper()
	packed, err := json.Marshal(value)
	if err == nil {
		err = json.Unmarshal(packed, &recorded)
	}
	if err != nil {
		t.Fatal(err)
	}
	return recorded
}

// saveSDKRecord replaces the resources that this run has recorded.
func saveSDKRecord() error {
	if len(sdkRecorded) == 0 || os.Getenv("SDK_COMMIT") == "" {
		return errors.New("nothing is recorded, or SDK_COMMIT is empty")
	}
	record, err := sdkRecord()
	if errors.Is(err, os.ErrNotExist) {
		record, err = map[string]*recordedResource{}, nil
	}
	if err != nil {
		return err
	}
	resources := NewProvider().ResourcesMap
	maps.DeleteFunc(record, func(name string, _ *recordedResource) bool { return resources[name] == nil })
	maps.Copy(record, sdkRecorded)
	var packed bytes.Buffer
	writer, err := gzip.NewWriterLevel(&packed, gzip.BestCompression)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(writer).Encode(record); err != nil {
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}
	return os.WriteFile(sdkRecordFile, packed.Bytes(), 0o600)
}

// comparedResources are the resources of a comparison.
func comparedResources(p *schema.Provider) []string {
	return slices.DeleteFunc(everything(p).resources, func(name string) bool { return !sdkOnly.MatchString(name) })
}

// newSinceRecord has a reason for each attribute that SDKv2 never served: "resource attribute" or "resource block.attribute".
var newSinceRecord = map[string]string{}

func newAttributes(t *testing.T, name string, r *schema.Resource) (names []string) {
	t.Helper()
	if sdkMode != "" {
		return nil
	}
	record, err := sdkRecord()
	if err != nil {
		t.Fatal(err)
	}
	if record[name] == nil {
		return nil // sdkCases reports it
	}
	for _, attribute := range attributePaths(r.Schema, "") {
		if !slices.Contains(record[name].Attributes, attribute) {
			names = append(names, attribute)
		}
	}
	return names
}

func TestSDKRecordIsComplete(t *testing.T) {
	if sdkMode != "" {
		t.Skip("this run does not read the record")
	}
	record, err := sdkRecord()
	if err != nil {
		t.Fatal(err)
	}
	for name, r := range NewProvider().ResourcesMap {
		if record[name] == nil {
			t.Errorf("%s is not in the record of SDKv2", name)
			continue
		}
		for _, attribute := range newAttributes(t, name, r) {
			if newSinceRecord[name+" "+attribute] == "" {
				t.Errorf("%s %s is not in the record of SDKv2, and newSinceRecord has no reason", name, attribute)
			}
		}
		for _, attribute := range record[name].Attributes {
			if !slices.Contains(attributePaths(r.Schema, ""), attribute) {
				t.Errorf("%s has lost the attribute %s", name, attribute)
			}
		}
	}
}

// entries are what an update has sent, or the menu of the router, without what SDKv2 never knew.
func (l *life) withoutNew(rows map[string]MikrotikItem, sets []MikrotikItem) (map[string]MikrotikItem, []MikrotikItem) {
	fresh := newAttributes(l.t, l.name, l.r)
	if len(fresh) == 0 {
		return rows, sets
	}
	clean := func(item MikrotikItem) MikrotikItem {
		item = maps.Clone(item)
		maps.DeleteFunc(item, func(property, _ string) bool {
			property = strings.TrimPrefix(property, "!")
			return slices.ContainsFunc(fresh, func(attribute string) bool {
				wire := wireName(l.r.Schema, attribute)
				return property == wire || strings.HasPrefix(property, wire+".")
			})
		})
		return item
	}
	cleaned := map[string]MikrotikItem{}
	for id, row := range rows {
		cleaned[id] = clean(row)
	}
	var sent []MikrotikItem
	for _, set := range sets {
		sent = append(sent, clean(set))
	}
	return cleaned, sent
}

// recordedObject is a configuration or a state by attribute. A null value is left out, unless it is a list of blocks: that is
// something else than no block.
type recordedObject map[string]any

const unknownInRecord = "(unknown)"

func toRecord(object cty.Value) recordedObject {
	if object.IsNull() {
		return nil
	}
	all := recordedObject{}
	for name, value := range object.AsValueMap() {
		t := value.Type()
		isBlocks := (t.IsListType() || t.IsSetType()) && t.ElementType().IsObjectType()
		if !value.IsKnown() || !value.IsNull() || isBlocks {
			all[name] = valueToRecord(value)
		}
	}
	return all
}

func valueToRecord(value cty.Value) any {
	switch t := value.Type(); {
	case !value.IsKnown():
		return map[string]any{unknownInRecord: true}
	case value.IsNull():
		return nil
	case t == cty.String:
		return value.AsString()
	case t == cty.Bool:
		return value.True()
	case t == cty.Number:
		return json.Number(value.AsBigFloat().Text('f', -1))
	case t.IsObjectType():
		return toRecord(value)
	case t.IsMapType():
		all := map[string]any{}
		for key, element := range value.AsValueMap() {
			all[key] = valueToRecord(element)
		}
		return all
	}
	all := []any{}
	for _, element := range value.AsValueSlice() {
		all = append(all, valueToRecord(element))
	}
	return all
}

// argumentsOf returns the recorded object for the schema of today: a configuration or a prior state.
func argumentsOf(t *testing.T, r *schema.Resource, recorded recordedObject) cty.Value {
	t.Helper()
	if recorded == nil {
		return cty.NullVal(r.ImpliedType())
	}
	value := fromRecord(t, map[string]any(recorded), r.ImpliedType())
	for name, s := range r.Schema {
		if _, ok := recorded[name]; !ok && isConfigurableBlock(s) {
			_, _, empty := samples(s, s.AttributeType())
			value = withAttribute(value, name, empty)
		}
	}
	return value
}

func fromRecord(t *testing.T, recorded any, want cty.Type) cty.Value {
	t.Helper()
	if marker, ok := recorded.(map[string]any); ok && marker[unknownInRecord] == true {
		return cty.UnknownVal(want)
	}
	switch recorded := recorded.(type) {
	case nil:
		return cty.NullVal(want)
	case string:
		if want == cty.String {
			return cty.StringVal(recorded)
		}
	case bool:
		if want == cty.Bool {
			return cty.BoolVal(recorded)
		}
	case float64:
		if whole := int64(recorded); want == cty.Number && float64(whole) == recorded {
			return cty.NumberIntVal(whole) // a set tells it from the same number as a float
		}
		if want == cty.Number {
			return cty.NumberFloatVal(recorded)
		}
	case map[string]any:
		all := map[string]cty.Value{}
		switch {
		case want.IsObjectType():
			for name := range recorded {
				if !want.HasAttribute(name) {
					t.Fatalf("the record of SDKv2 has %s, and the schema has not", name)
				}
			}
			for name, nested := range want.AttributeTypes() {
				all[name] = fromRecord(t, recorded[name], nested)
			}
			return cty.ObjectVal(all)
		case want.IsMapType() && len(recorded) == 0:
			return cty.MapValEmpty(want.ElementType())
		case want.IsMapType():
			for key, element := range recorded {
				all[key] = fromRecord(t, element, want.ElementType())
			}
			return cty.MapVal(all)
		}
	case []any:
		var all []cty.Value
		for _, element := range recorded {
			all = append(all, fromRecord(t, element, want.ElementType()))
		}
		switch {
		case want.IsSetType() && len(all) == 0:
			return cty.SetValEmpty(want.ElementType())
		case want.IsSetType():
			return cty.SetVal(all)
		case want.IsListType() && len(all) == 0:
			return cty.ListValEmpty(want.ElementType())
		case want.IsListType():
			return cty.ListVal(all)
		}
	}
	t.Fatalf("the record of SDKv2 has %T for %s", recorded, want.FriendlyName())
	return cty.NilVal
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return testPort.ReplaceAllString(err.Error(), "router")
}

func TestRecordKeepsEachValue(t *testing.T) {
	for name, r := range NewProvider().ResourcesMap {
		for _, pick := range []func(a, b, zero, null cty.Value) cty.Value{pickA, pickB, pickZero, pickNull, pickNullElement, pickExtraNull} {
			object := map[string]cty.Value{}
			for attribute, attributeType := range r.ImpliedType().AttributeTypes() {
				a, b, zero := samples(r.Schema[attribute], attributeType)
				object[attribute] = pick(a, b, zero, cty.NullVal(attributeType))
			}
			object["id"] = cty.UnknownVal(cty.String)
			recorded := asRecorded(t, toRecord(cty.ObjectVal(object)))
			if got := fromRecord(t, map[string]any(recorded), r.ImpliedType()); !got.RawEquals(cty.ObjectVal(object)) {
				t.Fatalf("%s: %#v, want %#v", name, got, cty.ObjectVal(object))
			}
		}
	}
}
