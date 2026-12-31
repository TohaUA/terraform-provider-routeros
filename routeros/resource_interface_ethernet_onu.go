package routeros

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/go-cty/cty"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

// The properties with which a port with a PON module identifies itself to the provider's OLT. They are new in RouterOS 7.26, for
// /interface/ethernet and for /interface/ethernet/pon. A router without such a module accepts and checks them, but does not
// print them.
const onuNote = " For a port with a PON module. Requires RouterOS 7.26 or later."

func onuSchema() map[string]*schema.Schema {
	text := func(description string, minLen, maxLen int) *schema.Schema {
		return &schema.Schema{
			Type: schema.TypeString, Optional: true,
			Description:      description + onuNote + removedWithRecord,
			ValidateFunc:     emptyOrSecretLenBetween(minLen, maxLen),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		}
	}
	secret := func(name, description string, minLen, maxLen int) *schema.Schema {
		return &schema.Schema{
			Type: schema.TypeString, Optional: true, Sensitive: true, WriteOnly: true,
			Description: description + onuNote + " This is a write-only attribute (not stored in plan or state); increment `" + name +
				writeOnlyVersionSuffix + "` to update it, or to unset it after you have removed it.",
			ValidateFunc: emptyOrSecretLenBetween(minLen, maxLen),
			RequiredWith: []string{name + writeOnlyVersionSuffix},
		}
	}
	s := map[string]*schema.Schema{
		"equipment_id":              text("Equipment ID, up to 20 characters.", 0, 20),
		"hw_version":                text("Hardware version, up to 14 characters.", 0, 14),
		"loid":                      text("Logical ID (LOID), up to 24 characters.", 0, 24),
		"loid_password":             secret("loid_password", "Password of the logical ID, up to 12 characters.", 0, 12),
		"loid_password_wo_version":  PropWriteOnlyVersion("loid_password"),
		"omcc_version":              text("Version of the management channel (OMCC): `v1.0` to `v1.6`, or `v1.0-ext` to `v1.5-ext`.", 0, 0),
		"ploam_password":            secret("ploam_password", "PLOAM password, exactly 10 characters.", 10, 10),
		"ploam_password_wo_version": PropWriteOnlyVersion("ploam_password"),
		"registration_id":           text("Registration ID, up to 36 characters. The network can use it as a password, so it is sensitive. It is stored in the state.", 0, 36),
		"serial_number":             text("Serial number, exactly 8 characters.", 8, 8),
		"sw_version":                text("Software version, up to 14 characters.", 0, 14),
		"vendor_id":                 text("Vendor ID, exactly 4 characters.", 4, 4),
	}
	s["registration_id"].Sensitive = true
	s["omcc_version"].ValidateFunc = validation.StringInSlice([]string{"", "v1.0", "v1.1", "v1.2", "v1.3", "v1.4", "v1.5", "v1.6",
		"v1.0-ext", "v1.1-ext", "v1.2-ext", "v1.3-ext", "v1.4-ext", "v1.5-ext"}, false)
	return s
}

// emptyOrSecretLenBetween also accepts "", which unsets the property. The error never has the value.
func emptyOrSecretLenBetween(minLen, maxLen int) schema.SchemaValidateFunc {
	validate := ValidationSecretLenBetween(minLen, maxLen)
	return func(value any, key string) ([]string, []error) {
		if value == "" {
			return nil, nil
		}
		return validate(value, key)
	}
}

// addOnuInputs adds the properties to a resource. others are more attributes that are new in RouterOS 7.26.
func addOnuInputs(r *schema.Resource, others ...string) *schema.Resource {
	added := onuSchema()
	maps.Copy(r.Schema, added)
	names := slices.Sorted(maps.Keys(added))
	names = append(names, others...)

	var unset []string
	wires := map[string]string{}
	for _, name := range names {
		if !strings.HasSuffix(name, writeOnlyVersionSuffix) {
			wires[SnakeToKebab(name)] = name
			if added[name] != nil {
				unset = append(unset, name)
			}
		}
	}
	r.Schema[MetaSetUnsetFields] = PropSetUnsetFields(unset...)

	if r.CustomizeDiff != nil {
		panic("addOnuInputs would replace a CustomizeDiff")
	}
	r.CustomizeDiff = require726CustomizeDiff(names...)

	r = unsetRemoved(r)
	create, update := r.CreateContext, r.UpdateContext
	r.CreateContext = func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		return create(ctx, d, newOnuClient(m, d.GetRawConfig(), wires))
	}
	r.UpdateContext = func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		return update(ctx, d, newOnuClient(m, d.GetRawConfig(), wires))
	}
	return r
}

// onuClient leaves a value out of the request that only the router has set. An older router does not get an unset either:
// it does not know the property, and the state can still have it after a downgrade.
type onuClient struct {
	unsetClient // for the version methods
	config      cty.Value
	names       map[string]string // by the name on the router
	old         bool
}

func newOnuClient(m interface{}, config cty.Value, names map[string]string) onuClient {
	c := onuClient{unsetClient: unsetClient{Client: m.(Client)}, config: config, names: names}
	if version, err := parseRouterOSVersion(c.GetRouterOSVersion()); err == nil {
		minimum, _ := parseRouterOSVersion(tlsVersions726Minimum)
		c.old = version < minimum
	}
	return c
}

func (c onuClient) SendRequest(method crudMethod, url *URL, item MikrotikItem, result interface{}) error {
	if method == crudUpdate || method == crudPost {
		item = maps.Clone(item)
		maps.DeleteFunc(item, func(wire, _ string) bool {
			property, unset := strings.CutPrefix(wire, "!")
			name, ok := c.names[property]
			return ok && rawConfigAttr(c.config, name).IsNull() && (c.old || !unset)
		})
	}
	return c.Client.SendRequest(method, url, item, result)
}
