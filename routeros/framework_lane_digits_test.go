package routeros

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	ctyjson "github.com/hashicorp/go-cty/cty/json"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

var digitsUpgrades = []upgradeCase{
	{
		name: "routeros_ipv6_nd_prefix",
		config: `
resource "routeros_ipv6_nd_prefix" "test" {
  prefix         = "0:0:0:1::/64"
  interface      = "ether1"
  comment        = "digit-names"
  disabled       = false
  valid_lifetime = "4w2d"
}
`,
		jsonOverride: `{"resource": {"routeros_ipv6_nd_prefix": {"test": {"6to4_interface": "ether1"}}}}`,
		importOf:     "routeros_ipv6_nd_prefix.test", importID: "comment=digit-names",
		change: [2]string{`"6to4_interface": "ether1"`, `"6to4_interface": "none"`},
	},
	{
		name: "routeros_wifi_interworking",
		config: `
resource "routeros_wifi_interworking" "test" {
  name     = "digit-names"
  comment  = ""
  disabled = false
}
`,
		jsonOverride: `{"resource": {"routeros_wifi_interworking": {"test": {"3gpp_raw": "000700050102F810"}}}}`,
		importOf:     "routeros_wifi_interworking.test", importID: "name=digit-names",
		change: [2]string{"F810", "F820"},
	},
	{
		name: "routeros_wifi_interworking",
		config: `
resource "routeros_wifi_interworking" "info" {
  name = "digit-names-info"
}
`,
		jsonOverride: `{"resource": {"routeros_wifi_interworking": {"info": {"3gpp_info": ["208/01"]}}}}`,
		importOf:     "routeros_wifi_interworking.info", importID: "name=digit-names-info",
		change: [2]string{"208/01", "208/02"},
	},
}

func TestAccUpgradeDigits(t *testing.T) { testUpgrades(t, digitsUpgrades) }

func TestLaneDigitsIsCovered(t *testing.T) {
	testLaneIsCovered(t, frameworkLaneDigits, digitsUpgrades, nil)
}

// The step that takes the object out of the state has no resource to override, but it can still have another of the same type.
func TestOverrideOnlyWithItsResource(t *testing.T) {
	tc := upgradeCase{
		name:         "routeros_ip_pool",
		config:       "\nresource \"routeros_ip_pool\" \"test\" {\n}\n\nresource \"routeros_ip_pool\" \"other\" {\n}\n",
		jsonOverride: "{}", importOf: "routeros_ip_pool.test",
	}
	for text, want := range map[string]bool{tc.config: true, forget(tc): false} {
		step := withOverride(t, resource.TestStep{Config: text}, addressIn(tc), releasedVersion, tc.jsonOverride)
		if got := step.ConfigDirectory != nil; got != want {
			t.Errorf("override %v, want %v, for %s", got, want, text)
		}
	}
}

// The whole way of a name that begins with a digit through the server, over both transports.
func TestDigitNames(t *testing.T) {
	text := cty.StringVal
	for _, tc := range []struct {
		name, attribute, wire string
		required              map[string]cty.Value
		value                 func(string) cty.Value
	}{
		{"routeros_ipv6_nd_prefix", "6to4_interface", "6to4-interface", map[string]cty.Value{"prefix": text("0:0:0:1::/64"), "interface": text("ether1")}, text},
		{"routeros_wifi_interworking", "3gpp_raw", "3gpp-info-raw", map[string]cty.Value{"name": text("test")}, text},
		{"routeros_wifi_interworking", "3gpp_info", "3gpp-info", map[string]cty.Value{"name": text("test")}, func(v string) cty.Value { return cty.ListVal([]cty.Value{text(v)}) }},
	} {
		for _, transport := range testNames {
			t.Run(tc.name+"/"+tc.attribute+"/"+transport, func(t *testing.T) {
				l := newLife(t, tc.name, transport, true)
				if !slices.ContainsFunc(l.announced.Attributes, func(a *tfprotov6.SchemaAttribute) bool { return a.Name == tc.attribute }) {
					t.Fatalf("Terraform does not see %s", tc.attribute)
				}
				l.start()
				for _, value := range []string{"a1", "b2"} {
					config := withAttribute(l.config(tc.required), tc.attribute, tc.value(value))
					if err := l.validate(config); err != nil {
						t.Fatal(err)
					}
					if err := l.step(config); err != nil {
						t.Fatal(err)
					}
					if err := l.read(); err != nil {
						t.Fatal(err)
					}
					if got := l.state.GetAttr(tc.attribute); !got.RawEquals(tc.value(value)) {
						t.Errorf("the state has %#v, want %q", got, value)
					}
					if got := l.router.rows[l.state.GetAttr("id").AsString()][tc.wire]; got != value {
						t.Errorf("the router has %q, want %q", got, value)
					}
				}

				before := l.state
				imported, err := l.server.ImportResourceState(context.Background(), &tfprotov6.ImportResourceStateRequest{
					TypeName: tc.name, ID: before.GetAttr("id").AsString(),
				})
				if err == nil {
					err = unsetErrors(imported.Diagnostics)
				}
				if err != nil {
					t.Fatal(err)
				}
				l.state, l.private = l.unpack(imported.ImportedResources[0].State), imported.ImportedResources[0].Private
				if err := l.read(); err != nil {
					t.Fatal(err)
				}
				if got := l.state.GetAttr(tc.attribute); !got.RawEquals(before.GetAttr(tc.attribute)) {
					t.Errorf("the state after an import has %#v", got)
				}

				gone := cty.NullVal(l.state.Type())
				plan, err := l.server.PlanResourceChange(context.Background(), &tfprotov6.PlanResourceChangeRequest{
					TypeName: tc.name, PriorState: l.pack(l.state), PriorPrivate: l.private, Config: l.pack(gone), ProposedNewState: l.pack(gone),
				})
				if err == nil {
					err = unsetErrors(plan.Diagnostics)
				}
				if err != nil {
					t.Fatal(err)
				}
				if err := l.apply(l.unpack(plan.PlannedState), plan.PlannedPrivate, gone); err != nil {
					t.Fatal(err)
				}
				if _, ok := l.router.rows[before.GetAttr("id").AsString()]; ok {
					t.Error("the router still has the object")
				}
			})
		}
	}
}

func TestDigitNamesThatAreRefused(t *testing.T) {
	text := &schema.Schema{Type: schema.TypeString, Optional: true}
	block := func(s schema.Schema) map[string]*schema.Schema {
		s.Type, s.Elem = schema.TypeList, &schema.Resource{Schema: map[string]*schema.Schema{"3x": text}}
		return map[string]*schema.Schema{"block": &s}
	}
	const inBlock = `"block.3x" begins with a digit`
	for name, tc := range map[string]struct {
		added      map[string]*schema.Schema
		want       string // empty if it is accepted
		dataSource string
	}{
		"attribute":  {map[string]*schema.Schema{"3x": text}, "", `"3x" at schema path "3x"`},
		"in a block": {block(schema.Schema{Optional: true}), inBlock, inBlock},
		"a block": {map[string]*schema.Schema{"3x": {Type: schema.TypeList, Optional: true, Elem: &schema.Resource{Schema: map[string]*schema.Schema{"x": text}}}},
			`"3x" at schema path "3x"`, `"3x" at schema path "3x"`},
		"in a computed block":      {block(schema.Schema{Optional: true, Computed: true}), inBlock, inBlock},
		"in a read-only block":     {block(schema.Schema{Computed: true}), inBlock, inBlock},
		"both names":               {map[string]*schema.Schema{"3x": text, "_3x": text}, `"_3x" cannot be told from "3x"`, `"3x" at schema path "3x"`},
		"only the name with a _":   {map[string]*schema.Schema{"_3x": text}, `"_3x" cannot be told from "3x"`, ""},
		"a name with a _ as usual": {map[string]*schema.Schema{"_x3": text}, "", ""},
	} {
		for kind, served := range map[string]servedNames{
			"resource": {resources: []string{"routeros_ip_pool"}}, "data source": {dataSources: []string{"routeros_ip_addresses"}}, "SDK": {},
		} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				p := NewProvider()
				attributes, want := p.ResourcesMap["routeros_ip_pool"].Schema, tc.want
				switch kind {
				case "data source":
					attributes, want = p.DataSourcesMap["routeros_ip_addresses"].Schema, tc.dataSource
				case "SDK":
					want = ""
				}
				maps.Copy(attributes, tc.added)
				server, err := newRouterServer(context.Background(), p, served)
				if err != nil {
					t.Fatal(err)
				}
				resp, err := server.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
				if err != nil {
					t.Fatal(err)
				}
				got := testDiagnosticText(resp.Diagnostics)
				if want == "" && got != "" || !strings.Contains(got, want) {
					t.Errorf("got %q, want %q", got, want)
				}
				if kind != "SDK" {
					return
				}
				announced := map[string]bool{}
				for _, a := range resp.ResourceSchemas["routeros_ip_pool"].Block.Attributes {
					announced[a.Name] = true
				}
				for added, s := range tc.added {
					if _, isBlock := s.Elem.(*schema.Resource); !isBlock && !announced[added] {
						t.Errorf("SDKv2 serves the resource, but Terraform does not see %s", added)
					}
				}
			})
		}
	}
}

// A read would hide a value that the upgrade of the state loses, so this looks at the upgraded state itself.
func TestUpgradeKeepsEveryValue(t *testing.T) {
	p := NewProvider()
	server, err := newRouterServer(context.Background(), p, everything(p))
	if err != nil {
		t.Fatal(err)
	}
	for name, r := range p.ResourcesMap {
		values := map[string]cty.Value{}
		for attribute, attributeType := range r.ImpliedType().AttributeTypes() {
			s := r.Schema[attribute]
			if values[attribute] = cty.NullVal(attributeType); s == nil || !s.WriteOnly {
				values[attribute], _, _ = samples(s, attributeType)
			}
		}
		state := cty.ObjectVal(values)
		data, err := ctyjson.Marshal(state, state.Type())
		if err != nil {
			t.Fatal(err)
		}
		for version := range int64(r.SchemaVersion) + 1 {
			resp, err := server.UpgradeResourceState(context.Background(), &tfprotov6.UpgradeResourceStateRequest{
				TypeName: name, Version: version, RawState: &tfprotov6.RawState{JSON: data},
			})
			if err == nil {
				err = unsetErrors(resp.Diagnostics)
			}
			if err != nil {
				t.Errorf("%s, version %d: %v", name, version, err)
				continue
			}
			upgraded, err := unpackStates(r, resp.UpgradedState)
			if err != nil {
				t.Errorf("%s, version %d: %v", name, version, err)
				continue
			}
			for attribute, want := range values {
				if got := upgraded[0].GetAttr(attribute); !got.RawEquals(want) {
					t.Errorf("%s, version %d: %s is %#v, want %#v", name, version, attribute, got, want)
				}
			}
		}
	}
}
