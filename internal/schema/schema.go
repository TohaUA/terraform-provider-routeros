// Package schema describes resources and data sources without a Terraform SDK. The types have the names, the fields and the
// meaning of those in terraform-plugin-sdk/v2/helper/schema that this provider uses, so a declaration reads the same.
//
// Two adapters serve a declaration: internal/sdkadapter through terraform-plugin-sdk, and internal/fwadapter through
// terraform-plugin-framework. The second one plans with this package, see Resource.Plan.
package schema

import (
	"context"
	"fmt"
	"log"
	"os"
	"slices"
	"time"

	"github.com/hashicorp/go-cty/cty"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
)

type ValueType int

const (
	TypeInvalid ValueType = iota
	TypeBool
	TypeInt
	TypeFloat
	TypeString
	TypeList
	TypeMap
	TypeSet
)

func (t ValueType) String() string {
	names := []string{"TypeInvalid", "TypeBool", "TypeInt", "TypeFloat", "TypeString", "TypeList", "TypeMap", "TypeSet"}
	if int(t) >= len(names) || t < 0 {
		return fmt.Sprintf("ValueType(%d)", int(t))
	}
	return names[t]
}

type (
	SchemaDefaultFunc      func() (any, error)
	SchemaStateFunc        func(any) string
	SchemaValidateFunc     func(any, string) ([]string, []error)
	SchemaValidateDiagFunc func(any, cty.Path) diag.Diagnostics
	// SchemaDiffSuppressFunc says that an old and a new value mean the same. The key has the form "name",
	// "block.0.name", "map.element", "list.#" or "map.%".
	SchemaDiffSuppressFunc func(k, oldValue, newValue string, d *ResourceData) bool
)

// Schema describes an attribute or a block.
type Schema struct {
	Type     ValueType
	Optional bool
	Required bool
	Computed bool
	ForceNew bool

	Default     any
	DefaultFunc SchemaDefaultFunc
	Description string
	Deprecated  string
	Sensitive   bool
	WriteOnly   bool

	DiffSuppressFunc SchemaDiffSuppressFunc
	// DiffSuppressOnRefresh keeps the value in the state if a read finds another one that means the same.
	DiffSuppressOnRefresh bool
	StateFunc             SchemaStateFunc

	// Elem is a *Schema, a *Resource, or for a map also a ValueType.
	Elem     any
	MaxItems int
	MinItems int
	Set      SchemaSetFunc

	// ComputedWhen names attributes. A change of one of them makes this read-only attribute unknown in the plan of an
	// update. Only the framework adapter knows it.
	ComputedWhen []string

	ConflictsWith []string
	ExactlyOneOf  []string
	AtLeastOneOf  []string
	RequiredWith  []string

	ValidateFunc     SchemaValidateFunc
	ValidateDiagFunc SchemaValidateDiagFunc
}

type (
	CreateContextFunc = func(context.Context, *ResourceData, any) diag.Diagnostics
	ReadContextFunc   = func(context.Context, *ResourceData, any) diag.Diagnostics
	UpdateContextFunc = func(context.Context, *ResourceData, any) diag.Diagnostics
	DeleteContextFunc = func(context.Context, *ResourceData, any) diag.Diagnostics
	StateContextFunc  func(context.Context, *ResourceData, any) ([]*ResourceData, error)
	CustomizeDiffFunc func(context.Context, *ResourceDiff, any) error

	ValidateRawResourceConfigFunc func(context.Context, ValidateResourceConfigFuncRequest, *ValidateResourceConfigFuncResponse)
)

// NoopContext does nothing.
func NoopContext(context.Context, *ResourceData, any) diag.Diagnostics { return nil }

type ValidateResourceConfigFuncRequest struct{ RawConfig cty.Value }

type ValidateResourceConfigFuncResponse struct{ Diagnostics diag.Diagnostics }

type ResourceImporter struct{ StateContext StateContextFunc }

// ImportStatePassthroughContext takes the import ID as it is.
func ImportStatePassthroughContext(_ context.Context, d *ResourceData, _ any) ([]*ResourceData, error) {
	return []*ResourceData{d}, nil
}

// ResourceIdentity is the schema of the identity. Its attributes are strings.
type ResourceIdentity struct {
	Version    int64
	SchemaFunc func() map[string]*Schema
}

const (
	TimeoutCreate = "create"
	TimeoutRead   = "read"
	TimeoutUpdate = "update"
	TimeoutDelete = "delete"

	timeoutsBlock  = "timeouts"
	defaultTimeout = 20 * time.Minute
)

// ResourceTimeout has the operations with a timeout that a configuration can set in a `timeouts` block.
type ResourceTimeout struct{ Create, Read, Update, Delete, Default *time.Duration }

func DefaultTimeout(d time.Duration) *time.Duration { return &d }

// Configurable returns the defaults of the operations that the `timeouts` block has.
func (t *ResourceTimeout) Configurable() map[string]time.Duration {
	result := map[string]time.Duration{}
	if t == nil {
		return result
	}
	for name, value := range map[string]*time.Duration{
		TimeoutCreate: t.Create, TimeoutRead: t.Read, TimeoutUpdate: t.Update, TimeoutDelete: t.Delete, "default": t.Default,
	} {
		if value != nil {
			result[name] = *value
		}
	}
	return result
}

// Resource describes a resource, a data source, or the content of a block.
type Resource struct {
	Schema             map[string]*Schema
	SchemaVersion      int
	Description        string
	DeprecationMessage string

	CreateContext CreateContextFunc
	ReadContext   ReadContextFunc
	UpdateContext UpdateContextFunc
	DeleteContext DeleteContextFunc
	CustomizeDiff CustomizeDiffFunc
	Importer      *ResourceImporter
	Timeouts      *ResourceTimeout
	Identity      *ResourceIdentity

	// OtherObjectWhen names attributes that select the object on the router. An update that changes one of them leads to an
	// object with another ID and other values, which the plan cannot know. Only the framework adapter knows it.
	OtherObjectWhen []string

	ValidateRawResourceConfigFuncs []ValidateRawResourceConfigFunc
}

// Provider is the registry of everything declared with this package.
type Provider struct {
	Schema         map[string]*Schema
	ResourcesMap   map[string]*Resource
	DataSourcesMap map[string]*Resource

	ConfigureContextFunc func(context.Context, *ResourceData) (any, diag.Diagnostics)

	meta any
}

// Meta returns the client.
func (p *Provider) Meta() any { return p.meta }

func (p *Provider) SetMeta(meta any) { p.meta = meta }

func MultiEnvDefaultFunc(names []string, value any) SchemaDefaultFunc {
	return func() (any, error) {
		for _, name := range names {
			if v := os.Getenv(name); v != "" {
				return v, nil
			}
		}
		return value, nil
	}
}

func EnvDefaultFunc(name string, value any) SchemaDefaultFunc {
	return MultiEnvDefaultFunc([]string{name}, value)
}

// DefaultValue returns the default, or nil.
func (s *Schema) DefaultValue() (any, error) {
	if s.Default != nil || s.DefaultFunc == nil {
		return s.Default, nil
	}
	return s.DefaultFunc()
}

// ReadOnly says that only the router sets the attribute.
func (s *Schema) ReadOnly() bool { return !s.Required && !s.Optional }

// Block returns the content of a nested block. A read-only list of objects is an attribute, and so is a Computed one that
// can also be configured: Terraform does not let a provider plan a block that the configuration does not have. The
// configuration can use the syntax of a block for such an attribute.
func (s *Schema) Block() (*Resource, bool) {
	r, ok := s.Elem.(*Resource)
	return r, ok && !s.Computed && s.Type != TypeMap
}

// AttributeType returns the type of the values.
func (s *Schema) AttributeType() cty.Type {
	switch s.Type {
	case TypeString:
		return cty.String
	case TypeBool:
		return cty.Bool
	case TypeInt, TypeFloat:
		return cty.Number
	}

	element := cty.String
	switch elem := s.Elem.(type) {
	case *Schema:
		element = elem.AttributeType()
	case *Resource:
		if s.Type != TypeMap {
			element = objectType(elem.Schema)
		}
	case ValueType:
		element = (&Schema{Type: elem}).AttributeType()
	}
	switch s.Type {
	case TypeList:
		return cty.List(element)
	case TypeSet:
		return cty.Set(element)
	case TypeMap:
		return cty.Map(element)
	}
	panic("schema: no type for " + s.Type.String())
}

func objectType(attributes map[string]*Schema) cty.Type {
	types := map[string]cty.Type{}
	for name, s := range attributes {
		types[name] = s.AttributeType()
	}
	return cty.Object(types)
}

// ImpliedType returns the type of the whole object, with the ID and the timeouts.
func (r *Resource) ImpliedType() cty.Type {
	types := objectType(r.Schema).AttributeTypes()
	types["id"] = cty.String
	if timeouts := r.Timeouts.Configurable(); len(timeouts) != 0 {
		attributes := map[string]cty.Type{}
		for name := range timeouts {
			attributes[name] = cty.String
		}
		types[timeoutsBlock] = cty.Object(attributes)
	}
	return cty.Object(types)
}

func (r *Resource) timeouts(config cty.Value) map[string]time.Duration {
	result := map[string]time.Duration{}
	configurable := r.Timeouts.Configurable()
	for _, name := range []string{TimeoutCreate, TimeoutRead, TimeoutUpdate, TimeoutDelete} {
		result[name] = defaultTimeout
		if value, ok := configurable["default"]; ok {
			result[name] = value
		}
		if value, ok := configurable[name]; ok {
			result[name] = value
		}
	}
	if !isObject(config) || !config.Type().HasAttribute(timeoutsBlock) {
		return result
	}
	block := config.GetAttr(timeoutsBlock)
	if block.IsNull() || !block.IsKnown() {
		return result
	}
	for name, value := range block.AsValueMap() {
		if value.IsNull() || !value.IsKnown() {
			continue
		}
		if duration, err := time.ParseDuration(value.AsString()); err == nil {
			result[name] = duration
		} else {
			log.Printf("[WARN] cannot parse the timeout %q", name)
		}
	}
	return result
}

// isObject says that value is an object with attributes to read.
func isObject(value cty.Value) bool {
	return value != cty.NilVal && !value.IsNull() && value.IsKnown() && value.Type().IsObjectType()
}

func contains(list []string, item string) bool { return slices.Contains(list, item) }
