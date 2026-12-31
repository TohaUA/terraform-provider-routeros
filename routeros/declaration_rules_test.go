package routeros

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

var (
	declaredName = regexp.MustCompile(`^[a-z0-9_]+$`)

	// The names that Terraform uses itself in the blocks of a configuration.
	reservedInProvider = []string{"alias", "version"}
	reservedInResource = []string{"connection", "count", "depends_on", "for_each", "lifecycle", "provider", "provisioner"}
)

// declarationRules collects what is wrong with a declaration, before Terraform or a user finds it.
type declarationRules struct {
	root map[string]*schema.Schema
	errs []error
}

func (c *declarationRules) refuse(broken bool, name, problem string) {
	if broken {
		c.errs = append(c.errs, fmt.Errorf("%s: %s", name, problem))
	}
}

func checkProviderDeclaration(p *schema.Provider) error {
	provider := declarationRules{root: p.Schema}
	provider.attributes("", p.Schema)
	provider.reserved(reservedInProvider)
	provider.refuse(hasWriteOnly(&schema.Resource{Schema: p.Schema}), "the provider", "has a write-only attribute")
	errs := provider.errs
	for name, r := range p.ResourcesMap {
		if err := checkResourceDeclaration(r); err != nil {
			errs = append(errs, fmt.Errorf("resource %s: %w", name, err))
		}
	}
	for name, r := range p.DataSourcesMap {
		c := declarationRules{root: r.Schema}
		c.attributes("", r.Schema)
		c.reserved(reservedInResource)
		c.refuse(r.CreateContext != nil || r.UpdateContext != nil || r.DeleteContext != nil || r.CustomizeDiff != nil, name, "a data source only reads")
		c.refuse(hasWriteOnly(r) || len(r.ValidateRawResourceConfigFuncs) != 0, name, "a data source has no write-only attribute and no validation of a resource")
		if len(c.errs) != 0 {
			errs = append(errs, fmt.Errorf("data source %s: %w", name, errors.Join(c.errs...)))
		}
	}
	return errors.Join(errs...)
}

func checkResourceDeclaration(r *schema.Resource) error {
	c := declarationRules{root: r.Schema}
	c.attributes("", r.Schema)
	c.reserved(reservedInResource)
	c.refuse(r.ReadContext == nil || r.DeleteContext == nil, "the resource", "needs a read and a delete")
	c.refuse(r.Identity != nil && (r.Identity.SchemaFunc == nil || len(r.Identity.SchemaFunc()) == 0), "the identity", "has no attribute")
	c.refuse(r.Importer != nil && r.Importer.StateContext == nil, "the importer", "has no function")

	changeable := 0
	for name, s := range r.Schema {
		c.refuse(r.UpdateContext == nil && !s.ForceNew && !s.Computed && !s.WriteOnly, name, "has to replace the resource, which has no update")
		if !s.ForceNew && !s.ReadOnly() {
			changeable++
		}
	}
	c.refuse(r.UpdateContext != nil && changeable == 0, "the update", "has nothing to change")
	if id := r.Schema["id"]; id != nil {
		c.refuse(id.Type != schema.TypeString || id.Required || !id.Computed, "id", "has to be a Computed string")
	}
	return errors.Join(c.errs...)
}

func (c *declarationRules) reserved(names []string) {
	for _, name := range names {
		c.refuse(c.root[name] != nil, name, "is a name of Terraform")
	}
}

func (c *declarationRules) attributes(prefix string, attributes map[string]*schema.Schema) {
	for attribute, s := range attributes {
		name := prefix + attribute
		refuse := func(broken bool, problem string) { c.refuse(broken, name, problem) }
		collection := s.Type == schema.TypeList || s.Type == schema.TypeSet
		validated := s.ValidateFunc != nil || s.ValidateDiagFunc != nil
		block, isBlock := s.Elem.(*schema.Resource)

		refuse(s.Type == schema.TypeInvalid, "has no type")
		refuse(s.Deprecated == "" && !declaredName.MatchString(attribute), "has a character that is no lower case letter, digit or underscore")
		refuse(s.Required && (s.Optional || s.Computed), "is Required and something else")
		refuse(!s.Required && !s.Optional && !s.Computed, "is neither Required, Optional nor Computed")
		refuse(s.Default != nil && (s.Required || s.Computed || s.WriteOnly || collection), "cannot have a default")
		refuse(len(s.ComputedWhen) != 0 && !s.Computed, "has ComputedWhen and is not Computed")
		refuse(s.DiffSuppressOnRefresh && s.DiffSuppressFunc == nil, "has DiffSuppressOnRefresh without a DiffSuppressFunc")
		refuse(validated && collection, "has a validation, which a list or a set cannot have")
		refuse(s.ValidateFunc != nil && s.ValidateDiagFunc != nil, "has two validations")
		refuse(s.WriteOnly && (s.Computed || s.ForceNew || s.DefaultFunc != nil), "is write-only and Computed, ForceNew or has a default")
		refuse(s.WriteOnly && (collection || s.Type == schema.TypeMap && s.Elem != nil), "is a write-only collection")
		refuse(s.ReadOnly() && (validated || s.DefaultFunc != nil || s.DiffSuppressFunc != nil || s.StateFunc != nil || s.MaxItems > 0 || s.MinItems > 0 ||
			len(s.ConflictsWith)+len(s.ExactlyOneOf)+len(s.AtLeastOneOf) != 0), "has a rule for a configuration, and is read-only")

		refuse(!collection && (s.MaxItems > 0 || s.MinItems > 0), "is no list or set, and has a number of items")
		refuse(collection && s.Elem == nil, "has no Elem")
		refuse(s.Type == schema.TypeList && s.Set != nil, "is a list with a function for a set")
		refuse(s.Type == schema.TypeMap && isBlock, "is a map of blocks")
		if elem, ok := s.Elem.(*schema.Schema); ok && collection {
			refuse(elem.Required || elem.Optional || elem.Computed, "has an Elem that is Required, Optional or Computed")
		}
		if isBlock && collection {
			refuse((s.Type == schema.TypeSet || s.Computed) && hasWriteOnly(block), "has a write-only attribute, which only a configured list can have")
			c.attributes(name+".", block.Schema)
		}

		refuse(s.Required && len(s.ConflictsWith)+len(s.ExactlyOneOf)+len(s.AtLeastOneOf) != 0, "is Required and depends on another attribute")
		for _, key := range slices.Concat(s.ConflictsWith, s.RequiredWith, s.ExactlyOneOf, s.AtLeastOneOf) {
			if err := c.reference(key); err != nil {
				refuse(true, err.Error())
			}
		}
		for _, key := range s.ConflictsWith {
			target, _ := c.find(key)
			refuse(target == s, "conflicts with itself")
		}
	}
}

func hasWriteOnly(block *schema.Resource) bool {
	return slices.ContainsFunc(slices.Collect(maps.Values(block.Schema)), func(s *schema.Schema) bool {
		nested, ok := s.Elem.(*schema.Resource)
		return s.WriteOnly || ok && hasWriteOnly(nested)
	})
}

// reference checks a key such as "name" or "block.0.name" in ConflictsWith and the like.
func (c *declarationRules) reference(key string) error {
	target, err := c.find(key)
	if err == nil && target.Required {
		return fmt.Errorf("refers to %s, which is Required", key)
	}
	return err
}

func (c *declarationRules) find(key string) (*schema.Schema, error) {
	attributes, parts := c.root, strings.Split(key, ".")
	var target *schema.Schema
	for i, part := range parts {
		if index, err := strconv.Atoi(part); err == nil {
			if index != 0 {
				return nil, fmt.Errorf("refers to %s, and only the first block can be meant", key)
			}
			continue
		}
		if target = attributes[part]; target == nil {
			return nil, fmt.Errorf("refers to %s, which does not exist", key)
		}
		if block, ok := target.Elem.(*schema.Resource); ok {
			if i+1 != len(parts) && (target.Type != schema.TypeList || target.MaxItems != 1) {
				return nil, fmt.Errorf("refers to %s, which can be in more than one block", key)
			}
			attributes = block.Schema
		}
	}
	if target == nil {
		return nil, fmt.Errorf("refers to %q, which is no attribute", key)
	}
	return target, nil
}

// brokenDeclarations change a correct resource, which has the attributes "text", "needed", "reported", "list" and "block".
var brokenDeclarations = map[string]func(r *schema.Resource, attributes map[string]*schema.Schema){
	"no type":               func(_ *schema.Resource, a map[string]*schema.Schema) { a["text"].Type = schema.TypeInvalid },
	"name":                  func(_ *schema.Resource, a map[string]*schema.Schema) { a["Text"] = a["text"] },
	"reserved name":         func(_ *schema.Resource, a map[string]*schema.Schema) { a["count"] = a["text"] },
	"required and optional": func(_ *schema.Resource, a map[string]*schema.Schema) { a["text"].Required = true },
	"nothing set":           func(_ *schema.Resource, a map[string]*schema.Schema) { a["text"].Optional = false },
	"default of a computed": func(_ *schema.Resource, a map[string]*schema.Schema) {
		a["text"].Default, a["text"].Computed = "x", true
	},
	"default of a required":  func(_ *schema.Resource, a map[string]*schema.Schema) { a["needed"].Default = "x" },
	"default of a list":      func(_ *schema.Resource, a map[string]*schema.Schema) { a["list"].Default = "x" },
	"suppression on refresh": func(_ *schema.Resource, a map[string]*schema.Schema) { a["text"].DiffSuppressOnRefresh = true },
	"validation of a list":   func(_ *schema.Resource, a map[string]*schema.Schema) { a["list"].ValidateFunc = ValidationTime },
	"write-only and replaced": func(_ *schema.Resource, a map[string]*schema.Schema) {
		a["text"].WriteOnly, a["text"].ForceNew = true, true
	},
	"write-only list":       func(_ *schema.Resource, a map[string]*schema.Schema) { a["list"].WriteOnly = true },
	"read-only with a rule": func(_ *schema.Resource, a map[string]*schema.Schema) { a["reported"].DiffSuppressFunc = TimeEqual },
	"items of a text":       func(_ *schema.Resource, a map[string]*schema.Schema) { a["text"].MaxItems = 1 },
	"list of nothing":       func(_ *schema.Resource, a map[string]*schema.Schema) { a["list"].Elem = nil },
	"optional element": func(_ *schema.Resource, a map[string]*schema.Schema) {
		a["list"].Elem = &schema.Schema{Type: schema.TypeString, Optional: true}
	},
	"map of blocks": func(_ *schema.Resource, a map[string]*schema.Schema) {
		a["block"].Type, a["block"].MaxItems = schema.TypeMap, 0
	},
	"write-only in a set": func(_ *schema.Resource, a map[string]*schema.Schema) {
		a["block"].Type, a["block"].Elem.(*schema.Resource).Schema["inner"].WriteOnly = schema.TypeSet, true
	},
	"inside a block": func(_ *schema.Resource, a map[string]*schema.Schema) {
		a["block"].Elem.(*schema.Resource).Schema["inner"].Required = true
	},
	"unknown reference":       func(_ *schema.Resource, a map[string]*schema.Schema) { a["text"].ConflictsWith = []string{"txet"} },
	"reference to a required": func(_ *schema.Resource, a map[string]*schema.Schema) { a["text"].RequiredWith = []string{"needed"} },
	"reference to itself":     func(_ *schema.Resource, a map[string]*schema.Schema) { a["text"].ConflictsWith = []string{"text"} },
	"reference to another block": func(_ *schema.Resource, a map[string]*schema.Schema) {
		a["text"].ConflictsWith = []string{"block.1.inner"}
	},
	"reference to several blocks": func(_ *schema.Resource, a map[string]*schema.Schema) {
		a["text"].ConflictsWith, a["block"].MaxItems = []string{"block.0.inner"}, 0
	},
	"required that conflicts": func(_ *schema.Resource, a map[string]*schema.Schema) { a["needed"].ConflictsWith = []string{"text"} },
	"id":                      func(_ *schema.Resource, a map[string]*schema.Schema) { a["id"] = a["text"] },
	"empty identity":          func(r *schema.Resource, _ map[string]*schema.Schema) { r.Identity = &schema.ResourceIdentity{} },
	"no read":                 func(r *schema.Resource, _ map[string]*schema.Schema) { r.ReadContext = nil },
	"no delete":               func(r *schema.Resource, _ map[string]*schema.Schema) { r.DeleteContext = nil },
	"no update":               func(r *schema.Resource, _ map[string]*schema.Schema) { r.UpdateContext = nil },
	"needless update": func(_ *schema.Resource, a map[string]*schema.Schema) {
		for _, s := range a {
			s.ForceNew = true
		}
	},
}

func correctDeclaration() *schema.Resource {
	return &schema.Resource{
		Schema: map[string]*schema.Schema{
			"text":     {Type: schema.TypeString, Optional: true, ConflictsWith: []string{"block.0.inner"}},
			"needed":   {Type: schema.TypeString, Required: true},
			"reported": {Type: schema.TypeString, Computed: true},
			"list":     {Type: schema.TypeList, Optional: true, Elem: &schema.Schema{Type: schema.TypeString}},
			"block": {Type: schema.TypeList, Optional: true, MaxItems: 1, Elem: &schema.Resource{Schema: map[string]*schema.Schema{
				"inner": {Type: schema.TypeString, Optional: true},
			}}},
		},
		CreateContext: schema.NoopContext, ReadContext: schema.NoopContext, UpdateContext: schema.NoopContext, DeleteContext: schema.NoopContext,
	}
}

func TestDeclarationRulesFindEachMistake(t *testing.T) {
	provider := func(r *schema.Resource) *schema.Provider {
		return &schema.Provider{ResourcesMap: map[string]*schema.Resource{"routeros_example": r}}
	}
	if err := checkProviderDeclaration(provider(correctDeclaration())); err != nil {
		t.Fatalf("the correct declaration: %v", err)
	}
	for name, change := range brokenDeclarations {
		r := correctDeclaration()
		change(r, r.Schema)
		if checkProviderDeclaration(provider(r)) == nil {
			t.Errorf("%s: no error", name)
		}
	}

	reads := func() *schema.Resource {
		return &schema.Resource{Schema: correctDeclaration().Schema, ReadContext: schema.NoopContext}
	}
	secret := map[string]*schema.Schema{"secret": {Type: schema.TypeString, Optional: true, WriteOnly: true}}
	if err := checkProviderDeclaration(&schema.Provider{Schema: reads().Schema, DataSourcesMap: map[string]*schema.Resource{"routeros_example": reads()}}); err != nil {
		t.Fatalf("the correct data source: %v", err)
	}
	for name, p := range map[string]*schema.Provider{
		"a data source with a create":     {DataSourcesMap: map[string]*schema.Resource{"routeros_example": correctDeclaration()}},
		"a data source with a write-only": {DataSourcesMap: map[string]*schema.Resource{"routeros_example": {Schema: secret, ReadContext: schema.NoopContext}}},
		"a provider with a write-only":    {Schema: secret},
		"a provider with a reserved name": {Schema: map[string]*schema.Schema{"alias": reads().Schema["text"]}},
	} {
		if checkProviderDeclaration(p) == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
