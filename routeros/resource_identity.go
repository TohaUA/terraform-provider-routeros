package routeros

import (
	"context"
	"fmt"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// listedResource is a resource with an identity (Terraform 1.12) and a list resource for `terraform query` (1.14).
type listedResource struct {
	typeName string
	// A singleton is a menu with settings instead of a list of objects.
	singleton bool
	// display has the RouterOS properties that make up the name of an object in the output of `terraform query`.
	display []string
}

// listedResources is the registry. A resource can be added if it has an importer and the generic read, DefaultRead or
// DefaultSystemRead: a list converts the rows of the menu in the same way and does not call the read of the resource.
// A collection also needs PropId(Id): a name can change, and the SDK rejects an identity that changes. It must not have
// a MetaTransformSet, which the filter does not apply.
var listedResources = []listedResource{
	{typeName: "routeros_interface_bridge", display: []string{"name"}},
	{typeName: "routeros_interface_bridge_port", display: []string{"bridge", "interface"}},
	{typeName: "routeros_interface_list", display: []string{"name"}},
	{typeName: "routeros_interface_list_member", display: []string{"list", "interface"}},
	{typeName: "routeros_interface_vlan", display: []string{"name"}},
	{typeName: "routeros_ip_address", display: []string{"address", "interface"}},
	{typeName: "routeros_ip_firewall_addr_list", display: []string{"list", "address"}},
	{typeName: "routeros_ip_pool", display: []string{"name"}},
	{typeName: "routeros_snmp", singleton: true},
	{typeName: "routeros_system_identity", singleton: true, display: []string{"name"}},
	{typeName: "routeros_system_ntp_client", singleton: true},
}

// withResourceIdentity adds the identity to the resources of the registry. Call it once per provider: it wraps their
// functions.
func withResourceIdentity(p *schema.Provider) *schema.Provider {
	for _, listed := range listedResources {
		listed.addIdentity(p.ResourcesMap[listed.typeName])
	}

	return p
}

func resourceMenu(r *schema.Resource) string {
	return r.Schema[MetaResourcePath].Default.(string)
}

// identityAttribute is the only attribute of the identity.
func (l listedResource) identityAttribute() string {
	if l.singleton {
		return "path"
	}

	return "id"
}

// identityValue is the ID of an object, or the menu of a singleton.
func (l listedResource) identityValue(d *schema.ResourceData, menu string) string {
	if l.singleton {
		return menu
	}

	return d.Id()
}

// setIdentity has no effect without an ID, when the object is gone or was never created: the SDK then returns no state.
func (l listedResource) setIdentity(d *schema.ResourceData, menu string) error {
	identity, err := d.Identity()
	if err != nil {
		return err
	}

	return identity.Set(l.identityAttribute(), l.identityValue(d, menu))
}

func (l listedResource) addIdentity(r *schema.Resource) {
	menu := resourceMenu(r)

	description := "The RouterOS `.id` of the object, for example `*1`. It is also the ID of the resource."
	if l.singleton {
		description = "The path of the menu, always `" + menu + "`."
	}
	// The version has to stay 0. Terraform takes it for the version of a state without an identity, and upgrades the
	// identity only if the versions differ. There is none to upgrade.
	r.Identity = &schema.ResourceIdentity{SchemaFunc: func() map[string]*schema.Schema {
		return map[string]*schema.Schema{
			l.identityAttribute(): {Type: schema.TypeString, Description: description},
		}
	}}

	r.CreateContext = storesIdentity(l, menu, r.CreateContext)
	r.ReadContext = storesIdentity(l, menu, r.ReadContext)
	r.UpdateContext = storesIdentity(l, menu, r.UpdateContext)
	r.Importer = &schema.ResourceImporter{StateContext: l.importsIdentity(menu, r.Importer.StateContext)}
}

// storesIdentity sets the identity after an error too. A create can fail after the object exists: Terraform then keeps
// the object in the state.
func storesIdentity[F ~func(context.Context, *schema.ResourceData, any) diag.Diagnostics](l listedResource, menu string, f F) F {
	return func(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
		diags := f(ctx, d, m)
		if err := l.setIdentity(d, menu); err != nil {
			diags = append(diags, diag.FromErr(err)...)
		}

		return diags
	}
}

// importsIdentity turns an import by identity into an import by ID.
func (l listedResource) importsIdentity(menu string, importState schema.StateContextFunc) schema.StateContextFunc {
	return func(ctx context.Context, d *schema.ResourceData, m any) ([]*schema.ResourceData, error) {
		if d.Id() == "" {
			identity, err := d.Identity()
			if err != nil {
				return nil, err
			}
			name := l.identityAttribute()
			value, _ := identity.Get(name).(string)
			switch {
			case value == "":
				return nil, fmt.Errorf("the import needs an ID, or an identity with a value for %q", name)
			case l.singleton && value != menu:
				return nil, fmt.Errorf("the %s of %s is %q, got %q", name, l.typeName, menu, value)
			}
			d.SetId(value)
		}

		results, err := importState(ctx, d, m)
		if err != nil {
			return nil, err
		}
		for _, result := range results {
			if err := l.setIdentity(result, menu); err != nil {
				return nil, err
			}
		}

		return results, nil
	}
}
