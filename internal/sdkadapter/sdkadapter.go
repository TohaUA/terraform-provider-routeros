// Package sdkadapter serves resources declared with internal/schema through terraform-plugin-sdk. It is for the names that
// the framework does not serve yet, and goes away with the SDK.
package sdkadapter

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/go-cty/cty"
	sdkdiag "github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	sdk "github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// Provider converts a provider with everything in its maps. The functions of a resource get the client from
// meta.
func Provider(p *schema.Provider, meta func() any) *sdk.Provider {
	client := func(any) any { return meta() }
	result := &sdk.Provider{
		Schema:         schemaMap(p.Schema, map[string]*schema.Schema{}),
		ResourcesMap:   map[string]*sdk.Resource{},
		DataSourcesMap: map[string]*sdk.Resource{},
	}
	for name, r := range p.ResourcesMap {
		result.ResourcesMap[name] = convertResource(r, client)
	}
	for name, r := range p.DataSourcesMap {
		result.DataSourcesMap[name] = convertResource(r, client)
	}
	if p.ConfigureContextFunc != nil {
		result.ConfigureContextFunc = func(ctx context.Context, d *sdk.ResourceData) (any, sdkdiag.Diagnostics) {
			meta, diags := p.ConfigureContextFunc(ctx, Data(d, p.Schema))
			return meta, diagnostics(diags)
		}
	}
	return result
}

// Resource converts a resource or a data source.
func Resource(r *schema.Resource) *sdk.Resource {
	return convertResource(r, func(meta any) any { return meta })
}

func convertResource(r *schema.Resource, client func(meta any) any) *sdk.Resource {
	result := &sdk.Resource{
		Schema:             schemaMap(r.Schema, r.Schema),
		SchemaVersion:      r.SchemaVersion,
		Description:        r.Description,
		DeprecationMessage: r.DeprecationMessage,
		CreateContext:      operation(r.Schema, r.CreateContext, client),
		ReadContext:        operation(r.Schema, r.ReadContext, client),
		UpdateContext:      operation(r.Schema, r.UpdateContext, client),
		DeleteContext:      operation(r.Schema, r.DeleteContext, client),
	}
	if t := r.Timeouts; t != nil {
		result.Timeouts = &sdk.ResourceTimeout{Create: t.Create, Read: t.Read, Update: t.Update, Delete: t.Delete, Default: t.Default}
	}
	if r.Identity != nil {
		result.Identity = &sdk.ResourceIdentity{Version: r.Identity.Version, SchemaFunc: func() map[string]*sdk.Schema {
			attributes := map[string]*sdk.Schema{}
			for name, s := range r.Identity.SchemaFunc() {
				attributes[name] = &sdk.Schema{Type: sdk.TypeString, RequiredForImport: true, Description: s.Description}
			}
			return attributes
		}}
	}
	if r.CustomizeDiff != nil {
		result.CustomizeDiff = func(ctx context.Context, d *sdk.ResourceDiff, meta any) error {
			return r.CustomizeDiff(ctx, &schema.ResourceDiff{DiffBackend: diffBackend{d, r.Schema}}, client(meta))
		}
	}
	if r.Importer != nil {
		result.Importer = &sdk.ResourceImporter{StateContext: func(ctx context.Context, d *sdk.ResourceData, meta any) ([]*sdk.ResourceData, error) {
			found, err := r.Importer.StateContext(ctx, Data(d, r.Schema), client(meta))
			var results []*sdk.ResourceData
			for _, one := range found {
				results = append(results, one.Backend.(backend).ResourceData)
			}
			return results, err
		}}
	}
	for _, f := range r.ValidateRawResourceConfigFuncs {
		result.ValidateRawResourceConfigFuncs = append(result.ValidateRawResourceConfigFuncs,
			func(ctx context.Context, req sdk.ValidateResourceConfigFuncRequest, resp *sdk.ValidateResourceConfigFuncResponse) {
				var own schema.ValidateResourceConfigFuncResponse
				f(ctx, schema.ValidateResourceConfigFuncRequest{RawConfig: req.RawConfig}, &own)
				resp.Diagnostics = append(resp.Diagnostics, diagnostics(own.Diagnostics)...)
			})
	}

	return result
}

func operation(root map[string]*schema.Schema, f func(context.Context, *schema.ResourceData, any) diag.Diagnostics, client func(any) any) func(context.Context, *sdk.ResourceData, any) sdkdiag.Diagnostics {
	if f == nil {
		return nil
	}
	return func(ctx context.Context, d *sdk.ResourceData, meta any) sdkdiag.Diagnostics {
		return diagnostics(f(ctx, Data(d, root), client(meta)))
	}
}

func diagnostics(diags diag.Diagnostics) sdkdiag.Diagnostics {
	var result sdkdiag.Diagnostics
	for _, d := range diags {
		severity := sdkdiag.Error
		if d.Severity == diag.Warning {
			severity = sdkdiag.Warning
		}
		result = append(result, sdkdiag.Diagnostic{Severity: severity, Summary: d.Summary, Detail: d.Detail, AttributePath: d.AttributePath})
	}
	return result
}

// schemaMap converts attributes. root has the ones of the whole resource, which a suppression can read.
func schemaMap(attributes, root map[string]*schema.Schema) map[string]*sdk.Schema {
	result := make(map[string]*sdk.Schema, len(attributes))
	for name, s := range attributes {
		result[name] = attribute(s, root)
	}
	return result
}

func attribute(s *schema.Schema, root map[string]*schema.Schema) *sdk.Schema {
	result := &sdk.Schema{
		Type: valueTypes[s.Type], Optional: s.Optional, Required: s.Required, Computed: s.Computed, ForceNew: s.ForceNew,
		Default: s.Default, DefaultFunc: sdk.SchemaDefaultFunc(s.DefaultFunc), Description: s.Description,
		Deprecated: s.Deprecated, Sensitive: s.Sensitive, WriteOnly: s.WriteOnly,
		DiffSuppressOnRefresh: s.DiffSuppressOnRefresh, StateFunc: sdk.SchemaStateFunc(s.StateFunc),
		MaxItems: s.MaxItems, MinItems: s.MinItems, Set: sdk.SchemaSetFunc(s.Set),
		ConflictsWith: s.ConflictsWith, ExactlyOneOf: s.ExactlyOneOf, AtLeastOneOf: s.AtLeastOneOf, RequiredWith: s.RequiredWith,
		ValidateFunc: sdk.SchemaValidateFunc(s.ValidateFunc), //nolint:staticcheck // the declarations use this form
	}
	switch elem := s.Elem.(type) {
	case *schema.Schema:
		result.Elem = attribute(elem, root)
	case *schema.Resource:
		result.Elem = &sdk.Resource{Schema: schemaMap(elem.Schema, root)}
	case schema.ValueType:
		result.Elem = valueTypes[elem]
	}
	if s.DiffSuppressFunc != nil {
		result.DiffSuppressFunc = func(k, old, new string, d *sdk.ResourceData) bool {
			return s.DiffSuppressFunc(k, old, new, Data(d, root))
		}
	}
	if s.ValidateDiagFunc != nil {
		result.ValidateDiagFunc = func(value any, path cty.Path) sdkdiag.Diagnostics {
			return diagnostics(s.ValidateDiagFunc(value, path))
		}
	}

	return result
}

var valueTypes = map[schema.ValueType]sdk.ValueType{
	schema.TypeBool: sdk.TypeBool, schema.TypeInt: sdk.TypeInt, schema.TypeFloat: sdk.TypeFloat, schema.TypeString: sdk.TypeString,
	schema.TypeList: sdk.TypeList, schema.TypeMap: sdk.TypeMap, schema.TypeSet: sdk.TypeSet,
}

// Data wraps the data of the SDK. root has the attributes of the resource.
func Data(d *sdk.ResourceData, root map[string]*schema.Schema) *schema.ResourceData {
	if d == nil {
		return nil
	}
	return &schema.ResourceData{Backend: backend{d, root}}
}

// backend converts the sets, which are the only values with a type of their own.
type backend struct {
	*sdk.ResourceData
	root map[string]*schema.Schema
}

func (b backend) Get(key string) any { return ownValue(b.ResourceData.Get(key), b.root, key) }

func (b backend) GetOk(key string) (any, bool) {
	value, ok := b.ResourceData.GetOk(key)
	return ownValue(value, b.root, key), ok
}

func (b backend) GetChange(key string) (any, any) {
	before, after := b.ResourceData.GetChange(key)
	return ownValue(before, b.root, key), ownValue(after, b.root, key)
}

func (b backend) Set(key string, value any) error { return b.ResourceData.Set(key, sdkValue(value)) }

func (b backend) GetRawConfigAt(path cty.Path) (cty.Value, diag.Diagnostics) {
	value, sdkDiags := b.ResourceData.GetRawConfigAt(path)
	var diags diag.Diagnostics
	for _, d := range sdkDiags {
		severity := diag.Error
		if d.Severity == sdkdiag.Warning {
			severity = diag.Warning
		}
		diags = append(diags, diag.Diagnostic{Severity: severity, Summary: d.Summary, Detail: d.Detail, AttributePath: d.AttributePath})
	}
	return value, diags
}

func (b backend) InState(name string) bool {
	state := b.State()
	if state == nil {
		return false
	}
	_, ok := state.Attributes[name]
	return ok
}

func (b backend) Identity() (*schema.IdentityData, error) {
	identity, err := b.ResourceData.Identity()
	if err != nil {
		return nil, err
	}
	values := map[string]string{}
	for _, name := range []string{"id", "path"} { // see listedResource.identityAttribute
		if value, ok := identity.GetOk(name); ok {
			values[name], _ = value.(string)
		}
	}
	return &schema.IdentityData{Values: values, Store: func(name, value string) error {
		values[name] = value
		return identity.Set(name, value)
	}}, nil
}

type diffBackend struct {
	*sdk.ResourceDiff
	root map[string]*schema.Schema
}

func (b diffBackend) Get(key string) any { return ownValue(b.ResourceDiff.Get(key), b.root, key) }

func (b diffBackend) GetOk(key string) (any, bool) {
	value, ok := b.ResourceDiff.GetOk(key)
	return ownValue(value, b.root, key), ok
}

func (b diffBackend) GetChange(key string) (any, any) {
	before, after := b.ResourceDiff.GetChange(key)
	return ownValue(before, b.root, key), ownValue(after, b.root, key)
}

func (b diffBackend) SetNew(key string, value any) error {
	return b.ResourceDiff.SetNew(key, sdkValue(value))
}

// ownValue replaces the sets of the SDK, also inside blocks.
func ownValue(value any, attributes map[string]*schema.Schema, key string) any {
	name, rest, nested := strings.Cut(key, ".")
	s := attributes[name]
	if s == nil {
		return value
	}
	if block, ok := s.Elem.(*schema.Resource); ok && nested {
		if _, inner, ok := strings.Cut(rest, "."); ok {
			return ownValue(value, block.Schema, inner)
		}
	}
	return convert(value, s)
}

func convert(value any, s *schema.Schema) any {
	element := func(item any) any {
		switch elem := s.Elem.(type) {
		case *schema.Schema:
			return convert(item, elem)
		case *schema.Resource:
			if attributes, ok := item.(map[string]any); ok {
				result := map[string]any{}
				for name, attributeValue := range attributes {
					result[name] = convert(attributeValue, elem.Schema[name])
				}
				return result
			}
		}
		return item
	}
	elements := func(items []any) []any {
		result := make([]any, len(items))
		for i, item := range items {
			result[i] = element(item)
		}
		return result
	}
	switch value := value.(type) {
	case *sdk.Set:
		return schema.NewSet(setFunc(s), elements(value.List()))
	case []any:
		if s.Type == schema.TypeList {
			return elements(value)
		}
	}
	return value
}

func setFunc(s *schema.Schema) schema.SchemaSetFunc {
	if s.Set != nil {
		return s.Set
	}
	switch elem := s.Elem.(type) {
	case *schema.Schema:
		return schema.HashSchema(elem)
	case *schema.Resource:
		return schema.HashResource(elem)
	}
	panic(fmt.Sprintf("sdkadapter: a set of %T", s.Elem))
}

// sdkValue replaces our sets by lists. The SDK takes a list for a set.
func sdkValue(value any) any {
	switch value := value.(type) {
	case *schema.Set:
		return sdkValue(value.List())
	case []any:
		result := make([]any, len(value))
		for i, item := range value {
			result[i] = sdkValue(item)
		}
		return result
	case []map[string]any:
		result := make([]any, len(value))
		for i, item := range value {
			result[i] = sdkValue(item)
		}
		return result
	case map[string]any:
		result := make(map[string]any, len(value))
		for name, item := range value {
			result[name] = sdkValue(item)
		}
		return result
	}
	return value
}
