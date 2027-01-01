package routeros

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// refusingClient is a recordingClient, which answers reads and refuses every write, over the native API.
type refusingClient struct{ recordingClient }

func (*refusingClient) GetTransport() TransportType { return TransportAPI }

// applyVersion applies one new secret version, which has to fail. Without an ID it is a create.
func applyVersion(t *testing.T, res *schema.Resource, id, version string, client Client) *InstanceState {
	t.Helper()

	attrs := map[string]cty.Value{}
	for name, attrType := range res.ImpliedType().AttributeTypes() {
		attrs[name] = cty.NullVal(attrType)
	}
	attrs[version] = cty.NumberIntVal(2)
	config := cty.ObjectVal(attrs)

	state := &InstanceState{ID: id, Attributes: map[string]string{}}
	attrs["id"] = cty.UnknownVal(cty.String)
	if id != "" {
		state.Attributes[version] = "1"
		attrs["id"] = cty.StringVal(id)
	}
	after, diags := flat(res).Apply(context.Background(), state, &InstanceDiff{Planned: cty.ObjectVal(attrs), RawConfig: config}, client)
	if !diags.HasError() || isWrongReport(diags) || after == nil {
		t.Fatalf("state %v, diagnostics %v, want a state and an error", after, diags)
	}

	return after
}

// The router does not report the version of a secret, so no refresh corrects a version that it never accepted: the next
// plan would be empty, and the old secret would stay in use.
func TestRefusedUpdateKeepsSecretVersion(t *testing.T) {
	resources := NewProvider().ResourcesMap
	for _, name := range slices.Sorted(maps.Keys(resources)) {
		if name == "routeros_mac_bootstrap" {
			continue // its update writes nothing to the router
		}
		if name == "routeros_container_envs" {
			continue // it refuses a version without a secret, see TestContainerEnvSecretAfterAFailedUpdate
		}
		res := resources[name]
		for _, version := range slices.Sorted(maps.Keys(res.Schema)) {
			if !strings.HasSuffix(version, "_wo_version") || res.Schema[version].ForceNew {
				continue
			}
			api, rest := &refusingClient{}, &recordingClient{}
			for failure, client := range map[string]Client{
				"refused_API": api, "refused_REST": rest, "no_answer": stubClient{},
			} {
				t.Run(name+"/"+version+"/"+failure, func(t *testing.T) {
					if got := applyVersion(t, res, "*1", version, client).Attributes[version]; got != "1" {
						t.Errorf("%s = %q after a failed update, want 1", version, got)
					}
				})
			}
			if len(api.sent) == 0 || len(rest.sent) == 0 {
				t.Errorf("%s: no write reached the router: API %v, REST %v", name, api.sent, rest.sent)
			}
		}
	}
}

// A create of an entry that always exists goes through the same functions and can fail after the ID is set. Terraform
// marks such a resource as tainted, and its state keeps the planned values.
func TestRefusedCreateKeepsPlannedValues(t *testing.T) {
	for name, version := range map[string]string{
		"routeros_interface_w60g": "password_wo_version",
		"routeros_interface_lte":  "pin_wo_version",
	} {
		t.Run(name, func(t *testing.T) {
			after := applyVersion(t, NewProvider().ResourcesMap[name], "", version, &recordingClient{})
			if after.ID != "*1" || after.Attributes[version] != "2" {
				t.Errorf("ID = %q and %s = %q after a refused create, want *1 and 2", after.ID, version, after.Attributes[version])
			}
		})
	}
}

// The router refuses the update because of another value. With that one corrected, the next apply sends the secret.
func TestRefusedUpdateSendsSecretAgain(t *testing.T) {
	for name, version := range map[string]cty.Value{
		"version_raised": cty.NumberIntVal(1), "version_added": cty.NullVal(cty.Number),
	} {
		t.Run(name, func(t *testing.T) {
			forEachUnsetTransport(t, "routeros_interface_pppoe_client", func(t *testing.T, core *unsetCore) {
				config := unsetConfig{
					"name": cty.StringVal("pppoe-out1"), "interface": cty.StringVal("ether1"), "user": cty.StringVal("user"),
					"password": cty.StringVal("old"), "password_wo_version": version,
				}
				core.apply(config)

				config["password"], config["password_wo_version"] = cty.StringVal("new"), cty.NumberIntVal(2)
				config["comment"] = cty.StringVal("refused")
				core.router.reject = true
				if changed, err := core.tryApply(config); !changed || err == nil {
					t.Fatalf("changed = %v, error = %v, want an error of the router", changed, err)
				}
				core.router.reject = false

				config["comment"] = cty.StringVal("correct")
				core.apply(config)
				if got := core.router.row()["password"]; got != "new" {
					t.Errorf("the password on the router is %q, want the new one", got)
				}
				core.wantNoChange(config)
			})
		})
	}
}
