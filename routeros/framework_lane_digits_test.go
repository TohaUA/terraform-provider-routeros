package routeros

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	ctyjson "github.com/hashicorp/go-cty/cty/json"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"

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
}

func TestAccUpgradeDigits(t *testing.T) { testUpgrades(t, digitsUpgrades) }

func TestLaneDigitsIsCovered(t *testing.T) {
	testLaneIsCovered(t, frameworkLaneDigits, digitsUpgrades, nil)
}

// The whole way of a name that begins with a digit through the server, over both transports.
func TestDigitNames(t *testing.T) {
	text := cty.StringVal
	for _, tc := range []struct {
		name, attribute, wire string
		required              map[string]cty.Value
	}{
		{"routeros_ipv6_nd_prefix", "6to4_interface", "6to4-interface", map[string]cty.Value{"prefix": text("0:0:0:1::/64"), "interface": text("ether1")}},
		{"routeros_wifi_interworking", "3gpp_raw", "3gpp-info-raw", map[string]cty.Value{"name": text("test")}},
	} {
		for _, transport := range testNames {
			t.Run(tc.name+"/"+transport, func(t *testing.T) {
				l := newLife(t, tc.name, transport, true)
				if !slices.ContainsFunc(l.announced.Attributes, func(a *tfprotov6.SchemaAttribute) bool { return a.Name == tc.attribute }) {
					t.Fatalf("Terraform does not see %s", tc.attribute)
				}
				l.start()
				for _, value := range []string{"a1", "b2"} {
					config := withAttribute(l.config(tc.required), tc.attribute, text(value))
					if err := l.validate(config); err != nil {
						t.Fatal(err)
					}
					if err := l.step(config); err != nil {
						t.Fatal(err)
					}
					if err := l.read(); err != nil {
						t.Fatal(err)
					}
					if got := l.state.GetAttr(tc.attribute); !got.RawEquals(text(value)) {
						t.Errorf("the state has %#v, want %q", got, value)
					}
					if got := l.router.rows[l.state.GetAttr("id").AsString()][tc.wire]; got != value {
						t.Errorf("the router has %q, want %q", got, value)
					}
				}
			})
		}
	}
}

func TestDigitNamesThatAreRefused(t *testing.T) {
	text := &schema.Schema{Type: schema.TypeString, Optional: true}
	block := func(name string) *schema.Schema {
		return &schema.Schema{Type: schema.TypeList, Optional: true, Elem: &schema.Resource{Schema: map[string]*schema.Schema{name: text}}}
	}
	for name, tc := range map[string]struct {
		added map[string]*schema.Schema
		want  string // empty if it is accepted
	}{
		"attribute":                {map[string]*schema.Schema{"3x": text}, ""},
		"in a block":               {map[string]*schema.Schema{"block": block("3x")}, `"3x" at schema path "block.3x"`},
		"a block":                  {map[string]*schema.Schema{"3x": block("x")}, `"3x" at schema path "3x"`},
		"both names":               {map[string]*schema.Schema{"3x": text, "_3x": text}, `"_3x" cannot be told from "3x"`},
		"only the name with a _":   {map[string]*schema.Schema{"_3x": text}, `"_3x" cannot be told from "3x"`},
		"a name with a _ as usual": {map[string]*schema.Schema{"_x3": text}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			p := NewProvider()
			for added, s := range tc.added {
				p.ResourcesMap["routeros_ip_pool"].Schema[added] = s
			}
			server, err := newRouterServer(context.Background(), p, servedNames{resources: []string{"routeros_ip_pool"}})
			if err != nil {
				t.Fatal(err)
			}
			resp, err := server.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
			if err != nil {
				t.Fatal(err)
			}
			got := testDiagnosticText(resp.Diagnostics)
			if tc.want == "" && got != "" || !strings.Contains(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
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
