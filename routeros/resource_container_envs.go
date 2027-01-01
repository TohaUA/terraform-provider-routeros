package routeros

import (
	"context"
	"maps"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

// https://help.mikrotik.com/docs/display/ROS/Container#Container-Addenvironmentvariablesandmounts(optional)
func ResourceContainerEnvs() *schema.Resource {
	version := PropWriteOnlyVersion("value_wo")
	version.RequiredWith = []string{"value_wo"}
	version.ValidateFunc = validation.IntAtLeast(1)
	version.Description += " The first version is 1 or higher. After a failed update of the value, the state has -1, and the " +
		"next apply sends it again."

	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/container/envs"),
		MetaId:           PropId(Id),
		// RouterOS has only `value`. secretEnvClient puts the write-only value there.
		MetaSkipFields: PropSkipFields("value_wo", "value_wo_version"),

		KeyDisabled: PropDisabledRw,
		"name": {
			Type:        schema.TypeString,
			Required:    true,
			Description: "Name of the environment variables list.",
		},
		"key": {
			Type:        schema.TypeString,
			Required:    true,
			Description: "Key of the environment variable.",
		},
		"value": {
			Type:         schema.TypeString,
			Optional:     true,
			ExactlyOneOf: []string{"value", "value_wo"},
			Description: "Value of the environment variable. It is not marked sensitive, so a secret placed here " +
				"appears in plan output and state. Use `value_wo` for a secret. An import always reads the value of the router " +
				"into this attribute.",
		},
		// Not Sensitive: that would break outputs with the whole resource, and Terraform never stores or shows the value anyway.
		"value_wo": {
			Type:         schema.TypeString,
			Optional:     true,
			WriteOnly:    true,
			ExactlyOneOf: []string{"value", "value_wo"},
			RequiredWith: []string{"value_wo_version"},
			Description: "Value of the environment variable that is a secret. This is a write-only attribute (not stored in " +
				"plan or state); increment `value_wo_version` to update it. Requires Terraform 1.11 or later.",
		},
		"value_wo_version": version,
	}

	return &schema.Resource{
		CreateContext: writeEnv(DefaultCreate(resSchema)),
		ReadContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			return append(ResourceRead(ctx, resSchema, d, m), forgetSecretEnv(d)...)
		},
		UpdateContext: schema.UpdateContextFunc(writeEnv(schema.CreateContextFunc(DefaultUpdate(resSchema)))),
		DeleteContext: DefaultDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: importByList(resSchema),
		},

		Schema: resSchema,
	}
}

// writeEnv sends value_wo as the value if it is new, and keeps it out of the state.
func writeEnv(write schema.CreateContextFunc) schema.CreateContextFunc {
	return func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		const version = "value_wo_version"
		config := d.GetRawConfig()
		secret := rawConfigAttr(config, "value_wo")
		if secret.IsNull() && rawConfigAttr(config, "value").IsNull() {
			// Both can be null only if the plan did not know them.
			d.Partial(true)
			return diag.Errorf("one of `value,value_wo` must be specified")
		}
		if !secret.IsNull() && d.Get(version) == 0 {
			// Without a version in the state, a read would save the secret.
			d.Partial(true)
			return diag.Errorf("`value_wo` needs `value_wo_version`, and the plan does not have it: remove it from ignore_changes")
		}
		if secret.IsNull() || !d.HasChange(version) {
			return append(write(ctx, d, m), forgetSecretEnv(d)...)
		}

		diags := write(ctx, d, secretEnvClient{unsetClient{Client: m.(Client)}, secret.AsString()})
		if diags.HasError() && !d.IsNewResource() {
			// It is not known if the router has the secret. This version stops a read from saving it.
			_ = d.Set(version, envVersionUnknown)
		}
		return append(diags, forgetSecretEnv(d)...)
	}
}

// forgetSecretEnv removes the value that the router printed from the state if it came from value_wo.
func forgetSecretEnv(d *schema.ResourceData) diag.Diagnostics {
	if d.Id() == "" || d.Get("value_wo_version") == 0 {
		return nil
	}
	return diag.FromErr(d.Set("value", nil))
}

// secretEnvClient sends secret as the value of the variable.
type secretEnvClient struct {
	unsetClient
	secret string
}

func (c secretEnvClient) SendRequest(method crudMethod, url *URL, item MikrotikItem, result interface{}) error {
	if method == crudCreate || method == crudUpdate {
		item = maps.Clone(item)
		item["value"] = c.secret
	}
	return c.Client.SendRequest(method, url, item, result)
}

// TODO: cleaner would be if we model it like envlist directly
/*
resource "routeros_container_envs" "test" {
  name = "test"

  env {
    key   = "foo"
    value = "bar"
  }

  env {
    key   = "hello"
    value = "world"
  }
}

resource "routeros_container_envs" "test_foo" {
	name  = "test"
	key   = "foo"
	value = "bar"
  }

  resource "routeros_container_envs" "test_hello" {
	name  = "test"
	key   = "hello"
	value = "wold"
  }
*/
