package routeros

import (
	"context"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// testInstance is what Terraform keeps in the state for one resource.
type testInstance struct {
	state    *tfprotov6.DynamicValue
	identity *tfprotov6.ResourceIdentityData
	private  []byte
}

// object is a value of the resource type with every attribute null except the given ones.
func (tf *testTerraform) object(typeName string, attributes map[string]tftypes.Value) *tfprotov6.DynamicValue {
	tf.t.Helper()

	stateType := tf.stateType(typeName)
	values := map[string]tftypes.Value{}
	for name, attributeType := range stateType.(tftypes.Object).AttributeTypes {
		values[name] = tftypes.NewValue(attributeType, nil)
	}
	maps.Copy(values, attributes)

	return tf.encode(tftypes.NewValue(stateType, values))
}

func (tf *testTerraform) null(typeName string) *tfprotov6.DynamicValue {
	return tf.encode(tftypes.NewValue(tf.stateType(typeName), nil))
}

func (tf *testTerraform) plan(typeName string, prior testInstance, proposed, config *tfprotov6.DynamicValue) *tfprotov6.PlanResourceChangeResponse {
	tf.t.Helper()

	resp, err := tf.PlanResourceChange(context.Background(), &tfprotov6.PlanResourceChangeRequest{
		TypeName: typeName, PriorState: prior.state, PriorIdentity: prior.identity, PriorPrivate: prior.private,
		ProposedNewState: proposed, Config: config,
	})
	if err != nil {
		tf.t.Fatal(err)
	}
	if len(resp.Diagnostics) != 0 {
		tf.t.Fatalf("%s: unexpected diagnostics after a plan: %s", typeName, testDiagnosticText(resp.Diagnostics))
	}

	return resp
}

// apply plans and applies a change. It returns the diagnostics of the apply.
func (tf *testTerraform) apply(typeName string, prior testInstance, proposed, config *tfprotov6.DynamicValue) (testInstance, string) {
	tf.t.Helper()

	planned := tf.plan(typeName, prior, proposed, config)
	resp, err := tf.ApplyResourceChange(context.Background(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName: typeName, PriorState: prior.state, PlannedState: planned.PlannedState, PlannedIdentity: planned.PlannedIdentity,
		PlannedPrivate: planned.PlannedPrivate, Config: config,
	})
	if err != nil {
		tf.t.Fatal(err)
	}

	return testInstance{state: resp.NewState, identity: resp.NewIdentity, private: resp.Private}, testDiagnosticText(resp.Diagnostics)
}

// change is an update that sets only the given attributes of an existing object.
func (tf *testTerraform) change(typeName string, prior testInstance, attributes map[string]tftypes.Value) testInstance {
	tf.t.Helper()

	proposed := tf.attributes(prior.state, tf.stateType(typeName))
	maps.Copy(proposed, attributes)
	changed, diags := tf.apply(typeName, prior, tf.object(typeName, proposed), tf.object(typeName, attributes))
	if diags != "" {
		tf.t.Fatalf("%s: unexpected diagnostics after an update: %s", typeName, diags)
	}

	return changed
}

func testStringValue(value string) tftypes.Value { return tftypes.NewValue(tftypes.String, value) }

func (tf *testTerraform) id(typeName string, instance testInstance) string {
	tf.t.Helper()
	return tf.text(tf.attributes(instance.state, tf.stateType(typeName))["id"])
}

func TestResourceIdentityLifecycle(t *testing.T) {
	testTransports(t, func(t *testing.T, transport string) {
		tf := newTestTerraform(t, transport, NewProvider(), testMenus)

		for typeName, attribute := range map[string]string{"routeros_interface_list": "comment", "routeros_system_identity": "name"} {
			wantIdentity := func(step string, instance testInstance) {
				t.Helper()
				want := "/system/identity"
				if typeName == "routeros_interface_list" {
					want = tf.id(typeName, instance)
				}
				if got := tf.identity(typeName, instance.identity); got != want {
					t.Errorf("%s: identity after the %s = %q, want %q", typeName, step, got, want)
				}
			}

			config := tf.object(typeName, map[string]tftypes.Value{"name": testStringValue("guest")})
			created, diags := tf.apply(typeName, testInstance{state: tf.null(typeName)}, config, config)
			if diags != "" {
				t.Fatalf("%s: unexpected diagnostics after a create: %s", typeName, diags)
			}
			wantIdentity("create", created)

			updated := tf.change(typeName, created, map[string]tftypes.Value{"name": testStringValue("guest"), attribute: testStringValue("guest")})
			wantIdentity("update", updated)

			read := tf.read(typeName, updated.state, updated.identity, updated.private)
			wantIdentity("read", testInstance{state: read.NewState, identity: read.NewIdentity})

			deleted, diags := tf.apply(typeName, updated, tf.null(typeName), tf.null(typeName))
			if diags != "" || len(tf.attributes(deleted.state, tf.stateType(typeName))) != 0 {
				t.Errorf("%s: after the delete, the state is %v, diagnostics: %s", typeName, deleted.state, diags)
			}
		}
	})
}

// State from before this version has no identity. A refresh adds it and changes nothing else, and a plan or an update
// without a refresh works too.
func TestResourceIdentityIsAddedToOldState(t *testing.T) {
	testTransports(t, func(t *testing.T, transport string) {
		tf := newTestTerraform(t, transport, NewProvider(), testMenus)

		for _, listed := range listedResources {
			t.Run(listed.typeName, func(t *testing.T) {
				tf.t = t
				typeName := listed.typeName
				results := tf.list(typeName, nil, false, 1)
				id := "*1"
				if !listed.singleton {
					id = tf.identity(typeName, results[0].Identity)
				}
				imported, diags := tf.importState(typeName, id, nil)
				if diags != "" {
					t.Fatalf("import: %s", diags)
				}
				old := testInstance{state: tf.read(typeName, imported.State, nil, nil).NewState}

				read := tf.read(typeName, old.state, nil, nil)
				if got, want := tf.identity(typeName, read.NewIdentity), tf.identity(typeName, results[0].Identity); got != want {
					t.Errorf("identity = %q, want %q", got, want)
				}
				before, after := tf.attributes(old.state, tf.stateType(typeName)), tf.attributes(read.NewState, tf.stateType(typeName))
				for name := range before {
					if !before[name].Equal(after[name]) {
						t.Errorf("the refresh changed %s from %s to %s", name, before[name], after[name])
					}
				}

				planned := tf.plan(typeName, old, old.state, old.state)
				after = tf.attributes(planned.PlannedState, tf.stateType(typeName))
				for name := range before {
					if !before[name].Equal(after[name]) {
						t.Errorf("the plan changes %s from %s to %s", name, before[name], after[name])
					}
				}
				if len(planned.RequiresReplace) != 0 {
					t.Errorf("the plan replaces the resource: %v", planned.RequiresReplace)
				}
			})
		}

		tf.t = t
		const typeName = "routeros_interface_list"
		imported, _ := tf.importState(typeName, "*1", nil)
		old := testInstance{state: tf.read(typeName, imported.State, nil, nil).NewState}
		updated := tf.change(typeName, old, map[string]tftypes.Value{"name": testStringValue("wan"), "comment": testStringValue("new")})
		if got := tf.identity(typeName, updated.identity); got != "*1" {
			t.Errorf("identity after an update without a refresh = %q, want *1", got)
		}
	})
}

// A state from before v2.21.0 has no identity, and Terraform before v1.12 never sends one.
func TestResourceIdentityOfAMissingObject(t *testing.T) {
	testTransports(t, func(t *testing.T, transport string) {
		const typeName = "routeros_ip_pool"
		tf := newTestTerraform(t, transport, NewProvider(), testMenus)
		imported, _ := tf.importState(typeName, "*1", nil)
		read := tf.read(typeName, imported.State, imported.Identity, imported.Private)
		missing, _ := tf.importState(typeName, "*99", nil)

		tf.router.clear("/ip/pool")
		for name, instance := range map[string]testInstance{
			"with an identity":    {read.NewState, read.NewIdentity, read.Private},
			"without an identity": {read.NewState, nil, read.Private},
			"a null identity": {read.NewState, &tfprotov6.ResourceIdentityData{
				IdentityData: tf.encode(tftypes.NewValue(tf.identities[typeName].ValueType(), nil))}, read.Private},
			"imported":                     {missing.State, missing.Identity, missing.Private},
			"imported without an identity": {missing.State, nil, missing.Private},
		} {
			gone := tf.read(typeName, instance.state, instance.identity, instance.private)
			if state := tf.attributes(gone.NewState, tf.stateType(typeName)); len(state) != 0 {
				t.Errorf("%s: the state still has the object: %v", name, state)
			}
		}
	})
}

func TestReadOfAMissingObject(t *testing.T) {
	testClearProviderEnv(t)
	for _, listed := range listedResources {
		if listed.identityAttribute() != "id" {
			continue // a menu without entries is always there
		}
		for _, transport := range testNames {
			l := newLife(t, listed.typeName, transport)
			arguments := map[string]cty.Value{}
			for name, s := range l.r.Schema {
				if s.Required {
					arguments[name], _, _ = samples(s, s.AttributeType())
				}
			}
			l.router.rows = map[string]MikrotikItem{}
			if err := l.step(l.failedConfig(arguments)); err != nil {
				t.Fatalf("%s: %v", listed.typeName, err)
			}
			l.router.rows = map[string]MikrotikItem{}
			if err := l.read(); err != nil || !l.state.IsNull() {
				t.Errorf("%s over %s: the object is gone, error %v, null state %t", listed.typeName, transport, err, l.state.IsNull())
			}
		}
	}
}

// CI runs it also with the oldest Terraform, which knows no identities.
func TestAccObjectIsGone(t *testing.T) {
	const name, menu = "tf-acc-gone", "/ip/pool"
	config := providerConfig + `
resource "routeros_ip_pool" "test" {
  name   = "` + name + `"
  ranges = ["192.0.2.10-192.0.2.20"]
}
`
	testAccResetCase(t, func(string) []resource.TestStep {
		return []resource.TestStep{
			{Config: config},
			{
				PreConfig: func() {
					client := testAccProvider.Meta().(Client)
					pools, err := ReadItemsFiltered([]string{"name=" + name}, menu, client)
					if err != nil || len(*pools) != 1 {
						t.Fatalf("the pool is not there: %v", err)
					}
					if err := DeleteItem(&ItemId{Id, (*pools)[0][".id"]}, menu, client); err != nil {
						t.Fatal(err)
					}
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction("routeros_ip_pool.test", plancheck.ResourceActionCreate)},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: testAccMenuHas(menu, []string{"name=" + name}, MikrotikItem{KeyName: name}),
			},
			{
				ResourceName: "routeros_ip_pool.test", ImportState: true, ImportStateId: "*FFFFFF",
				ExpectError: regexp.MustCompile(`Cannot\s+import\s+non-existent\s+remote\s+object`),
			},
		}
	}, nil)
}

// The object exists although the create fails. Terraform keeps it in the state as tainted and has to know what it is.
func TestResourceIdentityAfterAFailedCreate(t *testing.T) {
	const typeName = "routeros_interface_list"
	tf := newTestTerraform(t, "API", NewProvider(), testMenus)
	tf.router.fail("/interface/list/print", "action timed out")

	config := tf.object(typeName, map[string]tftypes.Value{"name": testStringValue("guest")})
	created, diags := tf.apply(typeName, testInstance{state: tf.null(typeName)}, config, config)
	wantDiagnostic(t, diags, "ERROR", "action timed out")
	if got, want := tf.identity(typeName, created.identity), tf.id(typeName, created); got != want {
		t.Errorf("identity = %q, want the ID %q", got, want)
	}
}

func TestResourceIdentityImport(t *testing.T) {
	testTransports(t, func(t *testing.T, transport string) {
		tf := newTestTerraform(t, transport, NewProvider(), testMenus)

		for name, tc := range map[string]struct {
			typeName, id, identity string
			want, wantID           string
			wantErr                []string
		}{
			"by ID":                     {typeName: "routeros_interface_list", id: "*3", want: "*3", wantID: "*3"},
			"by name":                   {typeName: "routeros_interface_list", id: "lan", want: "*3", wantID: "*3"},
			"by another attribute":      {typeName: "routeros_interface_list", id: "comment=local", want: "*3", wantID: "*3"},
			"by identity":               {typeName: "routeros_interface_list", identity: "*3", want: "*3", wantID: "*3"},
			"settings by any ID":        {typeName: "routeros_snmp", id: "x", want: "/snmp", wantID: "snmp"},
			"settings by identity":      {typeName: "routeros_snmp", identity: "/snmp", want: "/snmp", wantID: "snmp"},
			"settings by a wrong path":  {typeName: "routeros_snmp", identity: "/ip/dns", wantErr: []string{"routeros_snmp", `"/snmp"`, `"/ip/dns"`}},
			"by nothing":                {typeName: "routeros_interface_list", wantErr: []string{"needs an ID", `"id"`}},
			"settings by nothing":       {typeName: "routeros_snmp", wantErr: []string{"needs an ID", `"path"`}},
			"by a name that is missing": {typeName: "routeros_interface_list", id: "guest", wantErr: []string{"not found", "guest"}},
		} {
			t.Run(name, func(t *testing.T) {
				tf.t = t
				var identity *tfprotov6.ResourceIdentityData
				if tc.id == "" {
					identity = tf.identityData(tc.typeName, tc.identity)
				}
				imported, diags := tf.importState(tc.typeName, tc.id, identity)
				if tc.wantErr != nil {
					if imported != nil {
						t.Errorf("imported %v, want an error", imported)
					}
					wantDiagnostic(t, diags, tc.wantErr...)
					return
				}
				if diags != "" {
					t.Fatalf("unexpected diagnostics: %s", diags)
				}

				read := tf.read(tc.typeName, imported.State, imported.Identity, imported.Private)
				if got := tf.identity(tc.typeName, imported.Identity); got != tc.want {
					t.Errorf("identity = %q, want %q", got, tc.want)
				}
				if got := tf.identity(tc.typeName, read.NewIdentity); got != tc.want {
					t.Errorf("identity after the read = %q, want %q", got, tc.want)
				}
				if got := tf.id(tc.typeName, testInstance{state: read.NewState}); got != tc.wantID {
					t.Errorf("ID after the read = %q, want %q", got, tc.wantID)
				}
			})
		}
	})
}

// Only the resources of the registry have an identity. #113 builds on the names of the attributes.
func TestResourceIdentitySchemas(t *testing.T) {
	testClearProviderEnv(t)
	resp, err := NewServer(NewProvider()).GetResourceIdentitySchemas(context.Background(), &tfprotov6.GetResourceIdentitySchemasRequest{})
	if err != nil || len(resp.Diagnostics) != 0 {
		t.Fatalf("GetResourceIdentitySchemas() returned %v: %s", err, testDiagnosticText(resp.Diagnostics))
	}

	var want []string
	for _, listed := range listedResources {
		want = append(want, listed.typeName)

		name := "id"
		if strings.HasPrefix(listed.typeName, "routeros_system_") || listed.typeName == "routeros_snmp" {
			name = "path"
		}
		identity := resp.IdentitySchemas[listed.typeName]
		if identity == nil {
			t.Errorf("%s has no identity", listed.typeName)
			continue
		}
		if identity.Version != 0 {
			t.Errorf("%s: identity version = %d, want 0", listed.typeName, identity.Version)
		}
		if len(identity.IdentityAttributes) != 1 {
			t.Errorf("%s: the identity has %d attributes, want 1", listed.typeName, len(identity.IdentityAttributes))
			continue
		}
		if a := identity.IdentityAttributes[0]; a.Name != name || !a.RequiredForImport || !a.Type.Is(tftypes.String) || a.Description == "" {
			t.Errorf("%s: identity attribute = %+v, want %s, a described string that an import requires", listed.typeName, a, name)
		}
	}

	slices.Sort(want)
	if got := slices.Sorted(maps.Keys(resp.IdentitySchemas)); !slices.Equal(got, want) {
		t.Errorf("resources with an identity = %v, want %v", got, want)
	}
}
