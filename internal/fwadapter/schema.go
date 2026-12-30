// Package fwadapter serves resources and data sources declared with internal/schema through terraform-plugin-framework.
package fwadapter

import (
	"context"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	rschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// attributeType is cty.Type in the types of the framework.
func attributeType(t cty.Type) attr.Type {
	switch {
	case t == cty.String:
		return types.StringType
	case t == cty.Bool:
		return types.BoolType
	case t == cty.Number:
		return types.NumberType
	case t.IsListType():
		return types.ListType{ElemType: attributeType(t.ElementType())}
	case t.IsSetType():
		return types.SetType{ElemType: attributeType(t.ElementType())}
	case t.IsMapType():
		return types.MapType{ElemType: attributeType(t.ElementType())}
	case t.IsObjectType():
		attributes := map[string]attr.Type{}
		for name, attributeCty := range t.AttributeTypes() {
			attributes[name] = attributeType(attributeCty)
		}
		return types.ObjectType{AttrTypes: attributes}
	}
	panic("fwadapter: no type for " + t.FriendlyName())
}

func resourceSchema(r *schema.Resource) rschema.Schema {
	attributes, blocks := resourceContent(r)
	if r.Schema["id"] == nil {
		attributes["id"] = rschema.StringAttribute{Optional: true, Computed: true}
	}
	if timeouts := r.Timeouts.Configurable(); len(timeouts) != 0 {
		names := map[string]rschema.Attribute{}
		for name := range timeouts {
			names[name] = rschema.StringAttribute{Optional: true}
		}
		blocks["timeouts"] = rschema.SingleNestedBlock{Attributes: names}
	}
	return rschema.Schema{
		Attributes: attributes, Blocks: blocks, Version: int64(r.SchemaVersion),
		Description: r.Description, DeprecationMessage: r.DeprecationMessage,
	}
}

func resourceContent(r *schema.Resource) (map[string]rschema.Attribute, map[string]rschema.Block) {
	attributes, blocks := map[string]rschema.Attribute{}, map[string]rschema.Block{}
	for name, s := range r.Schema {
		if nested, ok := s.Block(); ok {
			inner, innerBlocks := resourceContent(nested)
			object := rschema.NestedBlockObject{Attributes: inner, Blocks: innerBlocks}
			if s.Type == schema.TypeSet {
				blocks[name] = rschema.SetNestedBlock{NestedObject: object, Description: s.Description, DeprecationMessage: s.Deprecated}
			} else {
				blocks[name] = rschema.ListNestedBlock{NestedObject: object, Description: s.Description, DeprecationMessage: s.Deprecated}
			}
			continue
		}
		attributes[name] = resourceAttribute(s)
	}
	return attributes, blocks
}

// resourceAttribute makes an Optional attribute Computed too: only then can the plan keep a value that the configuration
// does not have. A write-only attribute cannot be Computed, and is always null in a plan.
func resourceAttribute(s *schema.Schema) rschema.Attribute {
	computed := s.Computed || s.Optional && !s.WriteOnly
	switch s.Type {
	case schema.TypeString:
		return rschema.StringAttribute{Required: s.Required, Optional: s.Optional, Computed: computed, Sensitive: s.Sensitive,
			WriteOnly: s.WriteOnly, Description: s.Description, DeprecationMessage: s.Deprecated}
	case schema.TypeBool:
		return rschema.BoolAttribute{Required: s.Required, Optional: s.Optional, Computed: computed, Sensitive: s.Sensitive,
			WriteOnly: s.WriteOnly, Description: s.Description, DeprecationMessage: s.Deprecated}
	case schema.TypeInt:
		return rschema.Int64Attribute{Required: s.Required, Optional: s.Optional, Computed: computed, Sensitive: s.Sensitive,
			WriteOnly: s.WriteOnly, Description: s.Description, DeprecationMessage: s.Deprecated}
	case schema.TypeFloat:
		return rschema.NumberAttribute{Required: s.Required, Optional: s.Optional, Computed: computed, Sensitive: s.Sensitive,
			WriteOnly: s.WriteOnly, Description: s.Description, DeprecationMessage: s.Deprecated}
	}
	element := attributeType(s.AttributeType().ElementType())
	switch s.Type {
	case schema.TypeList:
		return rschema.ListAttribute{ElementType: element, Required: s.Required, Optional: s.Optional, Computed: computed,
			Sensitive: s.Sensitive, WriteOnly: s.WriteOnly, Description: s.Description, DeprecationMessage: s.Deprecated}
	case schema.TypeSet:
		return rschema.SetAttribute{ElementType: element, Required: s.Required, Optional: s.Optional, Computed: computed,
			Sensitive: s.Sensitive, Description: s.Description, DeprecationMessage: s.Deprecated}
	}
	return rschema.MapAttribute{ElementType: element, Required: s.Required, Optional: s.Optional, Computed: computed,
		Sensitive: s.Sensitive, WriteOnly: s.WriteOnly, Description: s.Description, DeprecationMessage: s.Deprecated}
}

func dataSourceSchema(r *schema.Resource) dsschema.Schema {
	attributes, blocks := dataSourceContent(r)
	if r.Schema["id"] == nil {
		attributes["id"] = dsschema.StringAttribute{Optional: true, Computed: true}
	}
	return dsschema.Schema{Attributes: attributes, Blocks: blocks, Description: r.Description, DeprecationMessage: r.DeprecationMessage}
}

func dataSourceContent(r *schema.Resource) (map[string]dsschema.Attribute, map[string]dsschema.Block) {
	attributes, blocks := map[string]dsschema.Attribute{}, map[string]dsschema.Block{}
	for name, s := range r.Schema {
		// Terraform compares no result of a data source with its configuration, so a Computed block can stay a block.
		if nested, ok := s.Elem.(*schema.Resource); ok && !s.ReadOnly() {
			inner, innerBlocks := dataSourceContent(nested)
			object := dsschema.NestedBlockObject{Attributes: inner, Blocks: innerBlocks}
			if s.Type == schema.TypeSet {
				blocks[name] = dsschema.SetNestedBlock{NestedObject: object, Description: s.Description, DeprecationMessage: s.Deprecated}
			} else {
				blocks[name] = dsschema.ListNestedBlock{NestedObject: object, Description: s.Description, DeprecationMessage: s.Deprecated}
			}
			continue
		}
		attributes[name] = dataSourceAttribute(s)
	}
	return attributes, blocks
}

func dataSourceAttribute(s *schema.Schema) dsschema.Attribute {
	computed := s.Computed || s.Optional
	switch s.Type {
	case schema.TypeString:
		return dsschema.StringAttribute{Required: s.Required, Optional: s.Optional, Computed: computed, Sensitive: s.Sensitive,
			Description: s.Description, DeprecationMessage: s.Deprecated}
	case schema.TypeBool:
		return dsschema.BoolAttribute{Required: s.Required, Optional: s.Optional, Computed: computed, Sensitive: s.Sensitive,
			Description: s.Description, DeprecationMessage: s.Deprecated}
	case schema.TypeInt:
		return dsschema.Int64Attribute{Required: s.Required, Optional: s.Optional, Computed: computed, Sensitive: s.Sensitive,
			Description: s.Description, DeprecationMessage: s.Deprecated}
	case schema.TypeFloat:
		return dsschema.NumberAttribute{Required: s.Required, Optional: s.Optional, Computed: computed, Sensitive: s.Sensitive,
			Description: s.Description, DeprecationMessage: s.Deprecated}
	}
	element := attributeType(s.AttributeType().ElementType())
	switch s.Type {
	case schema.TypeList:
		return dsschema.ListAttribute{ElementType: element, Required: s.Required, Optional: s.Optional, Computed: computed,
			Sensitive: s.Sensitive, Description: s.Description, DeprecationMessage: s.Deprecated}
	case schema.TypeSet:
		return dsschema.SetAttribute{ElementType: element, Required: s.Required, Optional: s.Optional, Computed: computed,
			Sensitive: s.Sensitive, Description: s.Description, DeprecationMessage: s.Deprecated}
	}
	return dsschema.MapAttribute{ElementType: element, Required: s.Required, Optional: s.Optional, Computed: computed,
		Sensitive: s.Sensitive, Description: s.Description, DeprecationMessage: s.Deprecated}
}

// ResourceSchemas returns what Terraform sees of a resource. The identity is nil if it has none.
func ResourceSchemas(ctx context.Context, r *schema.Resource) (rschema.Schema, *IdentitySchema) {
	return resourceSchema(r), identitySchema(r)
}
