package schema

import (
	"context"
	"fmt"
	"math/big"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/go-cty/cty/convert"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
)

func (p *Provider) block() *Resource { return &Resource{Schema: p.Schema} }

// Type returns the type of the provider block.
func (p *Provider) Type() cty.Type {
	attributes := map[string]cty.Type{}
	for name, s := range p.Schema {
		attributes[name] = s.AttributeType()
	}
	return cty.Object(attributes)
}

// withDefaults puts the default, which can come from the environment, where the configuration has no value.
func (p *Provider) withDefaults(config cty.Value) (cty.Value, error) {
	return cty.Transform(config, func(path cty.Path, value cty.Value) (cty.Value, error) {
		if len(path) != 1 || !value.IsNull() {
			return value, nil
		}
		name := path[0].(cty.GetAttrStep).Name
		fallback, err := p.Schema[name].DefaultValue()
		if err != nil {
			return value, fmt.Errorf("error getting default for %q: %w", name, err)
		}
		switch fallback := fallback.(type) {
		case string:
			value, err = convert.Convert(cty.StringVal(fallback), value.Type())
		case bool:
			value = cty.BoolVal(fallback)
		case int:
			value = cty.NumberIntVal(int64(fallback))
		}
		if err != nil {
			return value, fmt.Errorf("error setting default for %q: %w", name, err)
		}
		return value, nil
	})
}

// Validate checks a provider block and the environment variables for what it leaves out.
func (p *Provider) Validate(ctx context.Context, config cty.Value) diag.Diagnostics {
	config, err := p.withDefaults(config)
	if err != nil {
		return diag.FromErr(err)
	}
	return p.block().Validate(ctx, config)
}

// isInt says that Get can return the number: an int has 32 bits on some of the platforms.
func isInt(number *big.Float) bool {
	value, accuracy := number.Int64()
	return accuracy == big.Exact && int64(int(value)) == value
}

// Configure makes the client that Meta returns.
func (p *Provider) Configure(ctx context.Context, config cty.Value) diag.Diagnostics {
	filled, err := p.withDefaults(config)
	if err != nil {
		return diag.FromErr(err)
	}
	meta, diags := p.ConfigureContextFunc(ctx, p.block().NewData(Values{Config: config, Plan: filled}))
	p.SetMeta(meta)
	return diags
}
