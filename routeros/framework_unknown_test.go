package routeros

import (
	"context"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"maps"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/go-cty/cty/msgpack"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// Terraform plans again during the apply, when everything is known. A value that the first plan has as known must be the
// same then, whatever the unknown ones turned out to be: "Provider produced inconsistent final plan". See checkPlannedChange in
// https://github.com/hashicorp/terraform/blob/v1.17.3/internal/terraform/node_resource_apply_instance.go
func TestKnownValuesStayInTheFinalPlan(t *testing.T) {
	testClearProviderEnv(t)
	p := NewProvider()
	names := everything(p)
	server := newRouterServer(p)
	resp, err := server.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}

	defer log.SetOutput(log.Writer())
	log.SetOutput(io.Discard)
	count, failures, found := 0, 0, map[string][]string{}
	for _, name := range names.resources {
		r, announced := p.ResourcesMap[name], resp.ResourceSchemas[name].Block
		hash := fnv.New64a()
		hash.Write([]byte(name))
		random := rand.New(rand.NewSource(int64(hash.Sum64()))) //nolint:gosec // the same cases in every run
		for i, masked := range maskable(r.Schema, "") {
			// The whole server takes a hundred times longer, so it gets only a part of the cases.
			plan := func(prior, config cty.Value) (string, cty.Value) { return planDirectly(r, prior, config) }
			if i%20 == 0 {
				plan = func(prior, config cty.Value) (string, cty.Value) {
					return planOf(t, server, announced, name, r, prior, config)
				}
			}
			for _, zeroForNone := range []bool{true, false} { // the states of SDKv2, and those of the Framework
				for _, others := range []string{"kept", "changed", "new"} {
					isNew := others == "new"
					g := unknownCase{random: random, zeroForNone: zeroForNone, kept: others == "kept", masked: masked}
					prior, config, resolved := g.objects(r.Schema, "", isNew)
					state := cty.NullVal(r.ImpliedType())
					if !isNew {
						prior["id"] = cty.StringVal("*1")
						state = conform(r, prior)
					}
					action, first := plan(state, conform(r, config))
					if strings.HasPrefix(action, "error") {
						failures++
						continue
					}
					if action == "nothing" || action == "replace" { // the replacement is a plan of a new object
						continue
					}
					for i, all := range resolved {
						final, second := plan(state, conform(r, all))
						if strings.HasPrefix(final, "error") {
							failures++
							continue
						}
						count++
						at := fmt.Sprintf("%s masked %s, resolved %d, others %s", name, masked, i, others)
						if final != action && final != "nothing" {
							key := action + " becomes " + final
							found[key] = append(found[key], at)
						}
						for _, refused := range refusedResult("", first, second) {
							found[name+" "+refused] = append(found[name+" "+refused], at)
						}
					}
				}
			}
		}
	}
	t.Logf("%d final plans, %d plans with an error", count, failures)
	for _, problem := range slices.Sorted(maps.Keys(found)) {
		t.Errorf("%s: %d times, such as %s", problem, len(found[problem]), found[problem][0])
	}
}

// planDirectly is planOf without the server.
func planDirectly(r *schema.Resource, prior, config cty.Value) (action string, planned cty.Value) {
	plan, err := r.Plan(context.Background(), prior, config, nil)
	switch {
	case err != nil:
		return "error " + err.Error(), cty.NilVal
	case prior.IsNull():
		return "create", plan.Planned
	case len(plan.RequiresReplace) != 0:
		return "replace", plan.Planned
	case plan.Unchanged || plan.Planned.RawEquals(prior):
		return "nothing", prior
	}
	return "update", plan.Planned
}

// maskable returns the arguments that can be unknown, also those in a block as "block.argument".
func maskable(attributes map[string]*schema.Schema, prefix string) (paths []string) {
	for _, name := range slices.Sorted(maps.Keys(attributes)) {
		s := attributes[name]
		if s.ReadOnly() || strings.HasPrefix(name, "___") || name == "id" {
			continue
		}
		block, isBlock := s.Elem.(*schema.Resource)
		if _, ok := s.Block(); !ok {
			paths = append(paths, prefix+name)
		}
		if isBlock {
			paths = append(paths, maskable(block.Schema, prefix+name+".")...)
		}
	}
	return paths
}

type unknownCase struct {
	random      *rand.Rand
	zeroForNone bool
	kept        bool // the other arguments mean what the state has
	masked      string
}

// objects returns a random state and configuration in which the masked argument is unknown, and that configuration with the
// argument as the state has it, with other values, empty, and not set.
func (g unknownCase) objects(attributes map[string]*schema.Schema, prefix string, isNew bool) (prior, config map[string]cty.Value, resolved [4]map[string]cty.Value) {
	prior, config = map[string]cty.Value{}, map[string]cty.Value{}
	for i := range resolved {
		resolved[i] = map[string]cty.Value{}
	}
	set := func(name string, value cty.Value, after ...cty.Value) {
		config[name] = value
		for i := range resolved {
			if resolved[i][name] = value; len(after) != 0 {
				resolved[i][name] = after[i]
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(attributes)) {
		s := attributes[name]
		attributeType := s.AttributeType()
		a, b, zero := samples(s, attributeType)
		null := cty.NullVal(attributeType)
		none := null
		if g.zeroForNone || attributeType.IsCollectionType() && s.Computed {
			none = zero
		}
		block, isBlock := s.Elem.(*schema.Resource)
		path := prefix + name
		_, isReal := s.Block()
		switch {
		case s.ReadOnly() || strings.HasPrefix(name, "___") || name == "id":
			prior[name] = none
			if !s.Computed && s.Default != nil {
				prior[name] = defaultOf(s, attributeType)
			}
			set(name, null)
		case isBlock && (strings.HasPrefix(g.masked, path+".") || path != g.masked && s.Type != schema.TypeMap && g.random.Intn(3) > 0):
			before, during, after := g.objects(block.Schema, path+".", isNew)
			list := func(values map[string]cty.Value) cty.Value {
				if s.Type == schema.TypeSet {
					return cty.SetVal([]cty.Value{cty.ObjectVal(values)})
				}
				return cty.ListVal([]cty.Value{cty.ObjectVal(values)})
			}
			prior[name] = list(before)
			set(name, list(during), list(after[0]), list(after[1]), list(after[2]), list(after[3]))
		case isBlock && isReal:
			prior[name] = zero
			set(name, zero)
		case path == g.masked:
			prior[name] = []cty.Value{a, none}[g.random.Intn(2)]
			if s.WriteOnly {
				prior[name] = null
			}
			unset, same := null, prior[name]
			if s.Required {
				unset = a
				if prior[name] = a; s.WriteOnly {
					prior[name] = null
				}
				same = a
			}
			unknown := cty.UnknownVal(attributeType)
			if attributeType.IsCollectionType() && !isBlock && g.random.Intn(2) == 0 { // only one element of it is unknown
				first, second, _ := samples(nil, attributeType.ElementType())
				elements := func(value cty.Value) cty.Value {
					switch {
					case attributeType.IsMapType():
						return cty.MapVal(map[string]cty.Value{"k": first, "l": value})
					case attributeType.IsSetType():
						return cty.SetVal([]cty.Value{first, value})
					}
					return cty.ListVal([]cty.Value{first, value})
				}
				if prior[name] = elements(first); s.WriteOnly {
					prior[name] = null
				}
				unknown, same, b, zero, unset = elements(cty.UnknownVal(attributeType.ElementType())), elements(first), elements(second), elements(second), elements(second)
				if attributeType.IsMapType() {
					unset = elements(cty.NullVal(attributeType.ElementType()))
				}
			}
			set(name, unknown, same, b, zero, unset)
		default:
			prior[name] = []cty.Value{a, a, zero, none}[g.random.Intn(4)]
			if s.WriteOnly {
				prior[name] = null
			}
			value := []cty.Value{prior[name], a, b, zero, null, null}[g.random.Intn(6)]
			if g.kept {
				value = prior[name]
				if prior[name].RawEquals(none) || prior[name].RawEquals(zero) {
					value = []cty.Value{null, zero}[g.random.Intn(2)]
				}
			}
			if s.Required && value.IsNull() {
				value = a
			}
			if len(s.ConflictsWith)+len(s.ExactlyOneOf) != 0 && !s.Required {
				value = null
			}
			set(name, value)
		}
	}
	return prior, config, resolved
}

// conform adds what the schema of a resource does not have, such as the ID.
func conform(r *schema.Resource, values map[string]cty.Value) cty.Value {
	all := map[string]cty.Value{}
	for name, attributeType := range r.ImpliedType().AttributeTypes() {
		if all[name] = cty.NullVal(attributeType); values[name] != cty.NilVal {
			all[name] = values[name]
		}
	}
	return cty.ObjectVal(all)
}

// The same with Terraform itself: the network is unknown in the plan, and turns out to be what it was.
func TestUnknownValueInOutputKeepsTheOthers(t *testing.T) {
	for _, ofSDKv2 := range []bool{false, true} {
		for _, extra := range []string{"", "comment = \"${terraform_data.nets.id}\""} {
			t.Run(fmt.Sprintf("state of SDKv2=%v extra=%v", ofSDKv2, extra != ""), func(t *testing.T) {
				router := &unsetRouter{rows: map[string]MikrotikItem{}, always: MikrotikItem{"output.default-prepend": "0", "output.filter-chain": ""}}
				p := NewProvider()
				client := router.client(t, "REST")
				p.ConfigureContextFunc = func(context.Context, *schema.ResourceData) (any, diag.Diagnostics) { return client, nil }
				with := func(server tfprotov6.ProviderServer) map[string]func() (tfprotov6.ProviderServer, error) {
					return map[string]func() (tfprotov6.ProviderServer, error){
						"routeros": func() (tfprotov6.ProviderServer, error) { return server, nil },
					}
				}
				now := with(newStoppableServer(newRouterServer(p)))
				old := now
				if ofSDKv2 {
					old = with(savesLikeSDKv2{newStoppableServer(newRouterServer(p)), p.ResourcesMap["routeros_routing_bgp_template"]})
				}
				config := func(trigger string) string {
					return fmt.Sprintf(`
provider "routeros" {
  hosturl = "https://127.0.0.1"
  username = "a"
  password = "b"
}
resource "terraform_data" "nets" {
  input            = "nets"
  triggers_replace = %q
}
resource "routeros_routing_bgp_template" "t" {
  name = "a"
  as   = "1"
  %s
  output {
    affinity = "alone"
    network  = terraform_data.nets.output
  }
}`, trigger, extra)
				}
				empty := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}
				resource.UnitTest(t, resource.TestCase{Steps: []resource.TestStep{
					{ProtoV6ProviderFactories: old, Config: config("1")},
					{ProtoV6ProviderFactories: now, Config: config("1"), ConfigPlanChecks: empty},
					{ProtoV6ProviderFactories: now, Config: config("2")},
					{ProtoV6ProviderFactories: now, Config: config("2"), ConfigPlanChecks: empty},
				}})
			})
		}
	}
}

// savesLikeSDKv2 puts the zero value into the output block for each attribute that is not set, which is what SDKv2 saved.
type savesLikeSDKv2 struct {
	tfprotov6.ProviderServer
	r *schema.Resource
}

func (s savesLikeSDKv2) ApplyResourceChange(ctx context.Context, req *tfprotov6.ApplyResourceChangeRequest) (*tfprotov6.ApplyResourceChangeResponse, error) {
	resp, err := s.ProviderServer.ApplyResourceChange(ctx, req)
	if err != nil {
		return resp, err
	}
	state, err := msgpack.Unmarshal(resp.NewState.MsgPack, s.r.ImpliedType())
	if err != nil || state.IsNull() || state.GetAttr("output").LengthInt() == 0 {
		return resp, err
	}
	output := state.GetAttr("output").AsValueSlice()[0].AsValueMap()
	for name, value := range output {
		if value.IsNull() {
			output[name] = map[cty.Type]cty.Value{cty.String: cty.StringVal(""), cty.Bool: cty.False, cty.Number: cty.Zero}[value.Type()]
		}
	}
	state = withAttribute(state, "output", cty.ListVal([]cty.Value{cty.ObjectVal(output)}))
	resp.NewState.MsgPack, err = msgpack.Marshal(state, s.r.ImpliedType())
	resp.UnsafeToUseLegacyTypeSystem = true //nolint:staticcheck // SDKv2 set it, so Terraform accepts the zero values
	return resp, err
}
