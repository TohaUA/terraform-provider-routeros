package routeros

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/go-cty/cty/msgpack"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/macboot"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// servedRecordFile is what SDKv2 answered for the data sources and for the provider block. Where it comes from is in
// tools/framework-parity/README.md.
const servedRecordFile = "testdata/sdkv2_record_served.json.gz"

type servedRecord struct {
	Commit      string                                                  `json:"commit"`
	DataSources map[string][]sdkCase[dataSourceInput, dataSourceAnswer] `json:"data_sources"`
	Provider    map[string]providerAnswer                               `json:"provider"`
}

func readServedRecord(t *testing.T) (record servedRecord) {
	t.Helper()
	packed, err := os.ReadFile(servedRecordFile)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewDecoder(reader).Decode(&record); err != nil {
		t.Fatal(err)
	}
	return record
}

type dataSourceInput struct {
	Transport string                  `json:"transport"`
	Rows      map[string]MikrotikItem `json:"rows"`
	Trap      string                  `json:"trap,omitempty"`
	Config    recordedObject          `json:"config"`
}

type dataSourceAnswer struct {
	Validation []string       `json:"validation"`
	Read       []string       `json:"read"`
	Requests   []string       `json:"requests"`
	State      recordedObject `json:"state"`
}

func readDataSource(t *testing.T, name string, in dataSourceInput) (out dataSourceAnswer) {
	t.Helper()
	ctx, p := context.Background(), NewProvider()
	router := &unsetRouter{rows: in.Rows, printsAlways: true}
	if in.Trap != "" {
		router.hook = func(string, map[string]string) (string, bool) { return in.Trap, true }
	}
	p.SetMeta(router.client(t, in.Transport))
	server := newRouterServer(p)
	r := p.DataSourcesMap[name]
	packed, err := msgpack.Marshal(argumentsOfDataSource(t, r, in.Config), r.ImpliedType())
	if err != nil {
		t.Fatal(err)
	}
	config := &tfprotov6.DynamicValue{MsgPack: packed}
	validation, err := server.ValidateDataResourceConfig(ctx, &tfprotov6.ValidateDataResourceConfigRequest{TypeName: name, Config: config})
	if err != nil {
		t.Fatal(err)
	}
	if out.Validation = diagnosticsToRecord(validation.Diagnostics); testHasErrorDiagnostic(validation.Diagnostics) {
		return out // Terraform ends here
	}
	read, err := server.ReadDataSource(ctx, &tfprotov6.ReadDataSourceRequest{TypeName: name, Config: config})
	if err != nil {
		t.Fatal(err)
	}
	out.Read, out.Requests = diagnosticsToRecord(read.Diagnostics), router.asked
	if read.State == nil {
		return out
	}
	state, err := msgpack.Unmarshal(read.State.MsgPack, r.ImpliedType())
	if err != nil {
		t.Fatal(err)
	}
	out.State = toRecord(state)
	if id, _ := out.State["id"].(string); strings.HasPrefix(id, UniqueIdPrefix) {
		out.State["id"] = "(unique)"
	}
	return out
}

func argumentsOfDataSource(t *testing.T, r *schema.Resource, recorded recordedObject) cty.Value {
	t.Helper()
	value := fromRecord(t, map[string]any(recorded), r.ImpliedType())
	for attribute, s := range r.Schema {
		if _, ok := recorded[attribute]; !ok && isConfigurableBlock(s) {
			_, _, empty := samples(s, s.AttributeType())
			value = withAttribute(value, attribute, empty)
		}
	}
	return value
}

// diagnosticsToRecord sorts them, as a read goes through the properties of a row in a random order.
func diagnosticsToRecord(diags []*tfprotov6.Diagnostic) []string {
	lines := []string{}
	for _, d := range diags {
		at := ""
		if d.Attribute != nil {
			at = d.Attribute.String() + ": "
		}
		lines = append(lines, testPort.ReplaceAllString(d.Severity.String()+": "+at+d.Summary+": "+d.Detail, "router"))
	}
	slices.Sort(lines)
	return lines
}

// dataSourceDiffers are arguments that come back from SDKv2 with another value than the configured one.
var dataSourceDiffers = map[string]string{
	"routeros_ip_services filter": "the read puts dynamic into the map for its own query, and SDKv2 saved that",
}

// emptyAsOnSDK is for an entry that the router prints without any property, not even an ID. SDKv2 has null for each
// attribute of it, unless the data source sets them itself, and the Framework the zero value, as both have it for a property
// that is missing from another entry. This is a known difference. Nobody has seen such an entry from RouterOS.
func emptyAsOnSDK(state, onSDK recordedObject) recordedObject {
	result := maps.Clone(state)
	for name, value := range state {
		entries, ok := value.([]any)
		if !ok || len(entries) != 1 || !reflect.DeepEqual(onSDK[name], []any{map[string]any{}}) {
			continue
		}
		entry, ok := entries[0].(map[string]any)
		if !ok {
			continue
		}
		empty := true
		for _, value := range entry {
			switch fmt.Sprint(value) {
			case "", "0", "false", "[]", "map[]":
			default:
				empty = false
			}
		}
		if empty {
			result[name] = []any{map[string]any{}}
		}
	}
	return result
}

// Each data source has to give the same answer as SDKv2 for the same configuration and the same entries on the router. One
// that is newer than the record needs a test of its own.
func TestDataSourcesAreTheSame(t *testing.T) {
	testClearProviderEnv(t)
	discover := discoverMNDPFunc
	defer func() { discoverMNDPFunc = discover }()
	discoverMNDPFunc = func(_ context.Context, options macboot.DiscoverOptions) ([]macboot.MNDPNeighbor, error) {
		return []macboot.MNDPNeighbor{{MACAddress: "02:00:00:00:00:01", Identity: "7", UptimeSeconds: 7, InterfaceName: options.Interface}, {}}, nil
	}

	p := NewProvider()
	recorded := readServedRecord(t).DataSources
	compared := 0
	for name, cases := range recorded {
		if p.DataSourcesMap[name] == nil {
			t.Errorf("the provider has lost the data source %s", name)
			continue
		}
		for i, c := range cases {
			got := asRecorded(t, readDataSource(t, name, c.In))
			if slices.ContainsFunc(got.Read, func(line string) bool { return strings.HasPrefix(line, "ERROR") }) {
				got.State, c.Out.State = nil, nil // Terraform does not look at it
			}
			if first := c.In.Rows["*1"]; first != nil && len(first) == 0 && got.State != nil {
				got.State = emptyAsOnSDK(got.State, c.Out.State)
			}
			for attribute, value := range c.In.Config {
				if differs := dataSourceDiffers[name+" "+attribute] != "" || value == "" || reflect.DeepEqual(value, map[string]any{}); differs && c.Out.State != nil && got.State != nil {
					// Terraform wants to have back what is configured. SDKv2 took an empty value for none.
					c.Out.State[attribute] = value
				}
			}
			if compared++; !reflect.DeepEqual(got, c.Out) {
				t.Errorf("%s, case %d, %s, %v:\n got  %s\n SDK  %s", name, i, c.In.Transport, c.In.Config, inShort(got), inShort(c.Out))
			}
		}
	}
	if len(recorded) < 33 || compared < 20*len(recorded) {
		t.Errorf("only %d cases of %d data sources are compared", compared, len(recorded))
	}
	t.Logf("%d cases of %d data sources", compared, len(recorded))
}

func inShort(value any) string {
	data, _ := json.Marshal(value)
	return fmt.Sprintf("%.1500s", data)
}
