package routeros

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// releasedSchemaFile is the schema that v2.24.0 announces to Terraform. It is a record of a release: do not generate it anew.
const releasedSchemaFile = "testdata/schema_v2.24.0.json.gz"

type snapshotAttribute struct {
	Type        string `json:"type"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
	Optional    bool   `json:"optional,omitempty"`
	Computed    bool   `json:"computed,omitempty"`
	Sensitive   bool   `json:"sensitive,omitempty"`
	WriteOnly   bool   `json:"write_only,omitempty"`
	Deprecated  bool   `json:"deprecated,omitempty"`
}

type snapshotBlock struct {
	Nesting    string                       `json:"nesting,omitempty"`
	MinItems   int64                        `json:"min_items,omitempty"`
	MaxItems   int64                        `json:"max_items,omitempty"`
	Version    int64                        `json:"version,omitempty"`
	Deprecated bool                         `json:"deprecated,omitempty"`
	Attributes map[string]snapshotAttribute `json:"attributes,omitempty"`
	Blocks     map[string]snapshotBlock     `json:"blocks,omitempty"`
}

type schemaSnapshot struct {
	Resources   map[string]snapshotBlock     `json:"resources"`
	DataSources map[string]snapshotBlock     `json:"data_sources"`
	Identities  map[string]map[string]string `json:"identities"`
}

func snapshotOf(ctx context.Context, server tfprotov6.ProviderServer) (schemaSnapshot, error) {
	result := schemaSnapshot{Resources: map[string]snapshotBlock{}, DataSources: map[string]snapshotBlock{}, Identities: map[string]map[string]string{}}
	schemas, err := server.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		return result, err
	}
	for _, d := range schemas.Diagnostics {
		return result, fmt.Errorf("%s: %s", d.Summary, d.Detail)
	}
	identities, err := server.GetResourceIdentitySchemas(ctx, &tfprotov6.GetResourceIdentitySchemasRequest{})
	if err != nil {
		return result, err
	}
	for name, s := range schemas.ResourceSchemas {
		result.Resources[name] = snapshotOfBlock(s.Block, s.Version)
	}
	for name, s := range schemas.DataSourceSchemas {
		result.DataSources[name] = snapshotOfBlock(s.Block, s.Version)
	}
	for name, s := range identities.IdentitySchemas {
		attributes := map[string]string{}
		for _, a := range s.IdentityAttributes {
			attributes[a.Name] = a.Type.String()
		}
		result.Identities[name] = attributes
	}

	return result, nil
}

func snapshotOfBlock(b *tfprotov6.SchemaBlock, version int64) snapshotBlock {
	result := snapshotBlock{Version: version, Deprecated: b.Deprecated, Attributes: map[string]snapshotAttribute{}, Blocks: map[string]snapshotBlock{}}
	for _, a := range b.Attributes {
		result.Attributes[a.Name] = snapshotAttribute{
			Type: a.Type.String(), Description: a.Description, Required: a.Required, Optional: a.Optional, Computed: a.Computed,
			Sensitive: a.Sensitive, WriteOnly: a.WriteOnly, Deprecated: a.Deprecated,
		}
	}
	for _, nested := range b.BlockTypes {
		block := snapshotOfBlock(nested.Block, 0)
		block.Nesting, block.MinItems, block.MaxItems = nested.Nesting.String(), nested.MinItems, nested.MaxItems
		result.Blocks[nested.TypeName] = block
	}

	return result
}

func releasedSchema(t *testing.T) schemaSnapshot {
	t.Helper()
	packed, err := os.ReadFile(releasedSchemaFile)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	var snapshot schemaSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		t.Fatal(err)
	}

	return snapshot
}

// everything is all the names.
func everything(p *schema.Provider) servedNames {
	return servedNames{slices.Sorted(maps.Keys(p.ResourcesMap)), slices.Sorted(maps.Keys(p.DataSourcesMap))}
}

func announcedSchema(t *testing.T) schemaSnapshot {
	t.Helper()
	p := NewProvider()
	snapshot, err := snapshotOf(context.Background(), newRouterServer(p))
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

// newSinceRelease are the paths that v2.24.0 did not have, or had with another value. An entry needs a reason: each is
// something that an existing configuration or state can notice.
var newSinceRelease = map[string]string{
	"routeros_ipv6_firewall_mangle.src_prefix": "for snpt and dnpt",
	"routeros_ipv6_firewall_mangle.dst_prefix": "for snpt and dnpt",

	"routeros_ipv6_firewall.mangle.src_prefix":    "the resource has it",
	"routeros_ipv6_firewall.mangle.dst_prefix":    "the resource has it",
	"routeros_ipv6_firewall.mangle.hop_limit":     "the resource has it",
	"routeros_ipv6_firewall.mangle.new_hop_limit": "the resource has it",

	"routeros_wifi_steering.probe_delay_2g":                  "RouterOS 7.25 has it",
	"routeros_wifi_steering.transition_request_count":        "RouterOS 7.25 has it",
	"routeros_wifi_steering.transition_request_period":       "RouterOS 7.25 has it",
	"routeros_wifi_steering.transition_threshold":            "RouterOS 7.25 has it",
	"routeros_wifi_steering.transition_threshold_time":       "RouterOS 7.25 has it",
	"routeros_wifi_steering.transition_time":                 "RouterOS 7.25 has it",
	"routeros_wifi_access_list.days":                         "RouterOS 7.25 has it",
	"routeros_wifi_access_list.multi_passphrase_group":       "RouterOS 7.25 has it",
	"routeros_wifi_datapath.batman_adv":                      "new in RouterOS 7.26",
	"routeros_interface_wifi_network.datapath_batman_adv":    "new in RouterOS 7.26",
	"routeros_interface_wifi_radio_settings.default_country": "new in RouterOS 7.26",

	"routeros_interface_ethernet.equipment_id":                  "new in RouterOS 7.26",
	"routeros_interface_ethernet.hw_version":                    "new in RouterOS 7.26",
	"routeros_interface_ethernet.loid":                          "new in RouterOS 7.26",
	"routeros_interface_ethernet.loid_password":                 "new in RouterOS 7.26",
	"routeros_interface_ethernet.loid_password_wo_version":      "new in RouterOS 7.26",
	"routeros_interface_ethernet.omcc_version":                  "new in RouterOS 7.26",
	"routeros_interface_ethernet.ploam_password":                "new in RouterOS 7.26",
	"routeros_interface_ethernet.ploam_password_wo_version":     "new in RouterOS 7.26",
	"routeros_interface_ethernet.registration_id":               "new in RouterOS 7.26",
	"routeros_interface_ethernet.serial_number":                 "new in RouterOS 7.26",
	"routeros_interface_ethernet.sw_version":                    "new in RouterOS 7.26",
	"routeros_interface_ethernet.vendor_id":                     "new in RouterOS 7.26",
	"routeros_interface_ethernet.___unset___":                   "internal",
	"routeros_interface_ethernet_pon.disabled":                  "new in RouterOS 7.26",
	"routeros_interface_ethernet_pon.equipment_id":              "new in RouterOS 7.26",
	"routeros_interface_ethernet_pon.hw_version":                "new in RouterOS 7.26",
	"routeros_interface_ethernet_pon.loid":                      "new in RouterOS 7.26",
	"routeros_interface_ethernet_pon.loid_password":             "new in RouterOS 7.26",
	"routeros_interface_ethernet_pon.loid_password_wo_version":  "new in RouterOS 7.26",
	"routeros_interface_ethernet_pon.omcc_version":              "new in RouterOS 7.26",
	"routeros_interface_ethernet_pon.ploam_password":            "new in RouterOS 7.26",
	"routeros_interface_ethernet_pon.ploam_password_wo_version": "new in RouterOS 7.26",
	"routeros_interface_ethernet_pon.registration_id":           "new in RouterOS 7.26",
	"routeros_interface_ethernet_pon.serial_number":             "new in RouterOS 7.26",
	"routeros_interface_ethernet_pon.sw_version":                "new in RouterOS 7.26",
	"routeros_interface_ethernet_pon.vendor_id":                 "new in RouterOS 7.26",
	"routeros_interface_ethernet_pon.___unset___":               "internal",

	"routeros_wifi_steering.___ts___":             "internal",
	"routeros_wifi_steering.___unset___":          "internal",
	"routeros_wifi_access_list.___unset___":       "internal",
	"routeros_wifi_datapath.___unset___":          "internal",
	"routeros_interface_wifi_network.___unset___": "internal",
}

// A block that is Optional and Computed cannot be a block in the Framework, see tools/framework-parity/README.md.
var blocksAsAttributes = map[string]bool{
	"routeros_routing_bgp_connection.output": true,
	"routeros_routing_bgp_template.output":   true,
}

// onFramework is the one allowed difference between the libraries: an Optional attribute is Computed too.
func onFramework(path string, b snapshotBlock) snapshotBlock {
	attributes, blocks := map[string]snapshotAttribute{}, map[string]snapshotBlock{}
	for name, a := range b.Attributes {
		a.Computed = a.Computed || a.Optional && !a.WriteOnly && b.Nesting != "SINGLE"
		attributes[name] = a
	}
	for name, nested := range b.Blocks {
		if blocksAsAttributes[path+"."+name] {
			attributes[name] = snapshotAttribute{Optional: true, Computed: true, Type: listOfObjects(nested)}
			continue
		}
		blocks[name] = onFramework(path+"."+name, nested)
	}
	b.Attributes, b.Blocks = attributes, blocks
	return b
}

func listOfObjects(b snapshotBlock) string {
	var fields []string
	for _, name := range slices.Sorted(maps.Keys(b.Attributes)) {
		fields = append(fields, fmt.Sprintf("%q:%s", name, b.Attributes[name].Type))
	}
	return "tftypes.List[tftypes.Object[" + strings.Join(fields, ", ") + "]]"
}

func compareBlocks(t *testing.T, kind, path string, got, want snapshotBlock) {
	t.Helper()
	report := func(path string, got, want any) {
		_, known := newSinceRelease[path]
		if name, attribute, ok := strings.Cut(path, "."); ok && !known && kind == "resource" {
			if _, known = changeOf(name, attribute); !known && reflect.ValueOf(want).IsZero() {
				reportNew(t, name+" "+attribute)
				return
			}
		}
		if !known {
			t.Errorf("%s %s: got %+v, v2.24.0 has %+v. A change on purpose needs a reason in newSinceRelease in routeros/framework_parity_test.go", kind, path, got, want)
		}
	}
	gotSelf, wantSelf := got, want
	gotSelf.Attributes, gotSelf.Blocks, wantSelf.Attributes, wantSelf.Blocks = nil, nil, nil, nil
	if !reflect.DeepEqual(gotSelf, wantSelf) {
		report(path, gotSelf, wantSelf)
	}
	for _, name := range slices.Sorted(maps.Keys(union(got.Attributes, want.Attributes))) {
		a, inGot := got.Attributes[name]
		b, inWant := want.Attributes[name]
		a.Description, b.Description = "", "" // a text can get better
		if inGot != inWant || a != b {
			report(path+"."+name, a, b)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(union(got.Blocks, want.Blocks))) {
		a, inGot := got.Blocks[name]
		b, inWant := want.Blocks[name]
		if inGot != inWant {
			report(path+"."+name, a, b)
			continue
		}
		compareBlocks(t, kind, path+"."+name, a, b)
	}
}

func union[V any](a, b map[string]V) map[string]V {
	all := maps.Clone(a)
	if all == nil {
		all = map[string]V{}
	}
	maps.Copy(all, b)
	return all
}

// Every resource and data source is compared with v2.24.0.
func TestSchemaIsTheReleasedOne(t *testing.T) {
	testClearProviderEnv(t)
	released := releasedSchema(t)
	got := announcedSchema(t)
	for name := range union(got.Identities, released.Identities) {
		if kind := sinceRecord[name].kind; kind == isNew || kind == isRemoved {
			delete(got.Identities, name)
			delete(released.Identities, name)
		}
	}
	if !reflect.DeepEqual(got.Identities, released.Identities) {
		t.Errorf("identities: got %v, v2.24.0 has %v", got.Identities, released.Identities)
	}
	for kind, maps := range map[string][2]map[string]snapshotBlock{
		"resource":    {got.Resources, released.Resources},
		"data source": {got.DataSources, released.DataSources},
	} {
		for name, want := range maps[1] {
			block, ok := maps[0][name]
			if !ok {
				if sinceRecord[name].kind == isRemoved && kind == "resource" {
					continue
				}
				t.Errorf("the %s %s is gone", kind, name)
				continue
			}
			compareBlocks(t, kind, name, block, onFramework(name, want))
		}
	}
}

// Terraform refuses an output with a whole object that has a sensitive attribute, unless the output is sensitive. So the first such
// attribute of a resource or data source breaks configurations that never use it.
var firstSensitiveIsFine = map[string]string{
	"resource routeros_interface_ethernet_pon": "it has no other place for the passwords of a PON, and it only works with a PON module",
}

func TestNoFirstSensitiveAttribute(t *testing.T) {
	testClearProviderEnv(t)
	served, released, used := announcedSchema(t), releasedSchema(t), map[string]bool{}
	for kind, blocks := range map[string][2]map[string]snapshotBlock{
		"resource":    {served.Resources, released.Resources},
		"data source": {served.DataSources, released.DataSources},
	} {
		for name, before := range blocks[1] {
			added := sensitivePaths(blocks[0][name], "")
			if len(added) == 0 || len(sensitivePaths(before, "")) != 0 {
				continue
			}
			key := kind + " " + name
			if used[key] = true; firstSensitiveIsFine[key] == "" {
				t.Errorf("the %s had no sensitive attribute in v2.24.0, and now has %v: an output with the whole object fails", key, added)
			}
		}
	}
	for key := range firstSensitiveIsFine {
		if !used[key] {
			t.Errorf("%s is in firstSensitiveIsFine without need", key)
		}
	}
}

func sensitivePaths(b snapshotBlock, prefix string) (paths []string) {
	for _, name := range slices.Sorted(maps.Keys(b.Attributes)) {
		if b.Attributes[name].Sensitive {
			paths = append(paths, prefix+name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(b.Blocks)) {
		paths = append(paths, sensitivePaths(b.Blocks[name], prefix+name+".")...)
	}
	return paths
}

func TestLaneNames(t *testing.T) {
	p, seen := NewProvider(), map[string]string{}
	for lane, served := range frameworkLanes {
		check := func(kind string, names []string, declared map[string]*schema.Resource) {
			for _, name := range names {
				if declared[name] == nil {
					t.Errorf("lane %s: there is no %s %s", lane, kind, name)
				}
				if other, ok := seen[kind+name]; ok {
					t.Errorf("the %s %s is in the lanes %s and %s", kind, name, other, lane)
				}
				seen[kind+name] = lane
			}
		}
		check("resource", served.resources, p.ResourcesMap)
		check("data source", served.dataSources, p.DataSourcesMap)
	}
}
