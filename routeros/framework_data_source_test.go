package routeros

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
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

// servedRecordFile is what SDKv2 answered for the data sources and for the provider block. How to make it is in
// tools/framework-parity/README.md.
const servedRecordFile = "testdata/sdkv2_record_served.json.gz"

var servedIsRecorded bool

type servedRecord struct {
	Commit      string                                                  `json:"commit"`
	DataSources map[string][]sdkCase[dataSourceInput, dataSourceAnswer] `json:"data_sources"`
	Provider    map[string]providerAnswer                               `json:"provider"`
}

func readServedRecord(t *testing.T) (record servedRecord) {
	t.Helper()
	packed, err := os.ReadFile(servedRecordFile)
	if sdkMode == "record" && errors.Is(err, os.ErrNotExist) {
		return record
	}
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

func saveServedRecord(t *testing.T, change func(*servedRecord)) {
	t.Helper()
	record := readServedRecord(t)
	if record.Commit = os.Getenv("SDK_COMMIT"); record.Commit == "" {
		t.Fatal("SDK_COMMIT is empty")
	}
	change(&record)
	packed, err := packRecord(record)
	if err == nil {
		err = os.WriteFile(servedRecordFile, packed, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
	servedIsRecorded = true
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

const testCertificate = `-----BEGIN CERTIFICATE-----
MIIBlTCCATugAwIBAgIINLsws71B5zIwCgYIKoZIzj0EAwIwHzEdMBsGA1UEAwwU
RXh0ZXJuYWwgQ2VydGlmaWNhdGUwHhcNMjQwNTE3MjEyOTUzWhcNMjUwNTE3MjEy
OTUzWjAfMR0wGwYDVQQDDBRFeHRlcm5hbCBDZXJ0aWZpY2F0ZTBZMBMGByqGSM49
AgEGCCqGSM49AwEHA0IABKE1g0Qj4ujIold9tklu2z4BUu/K7xDFF5YmedtOfJyM
1/80APNboqn71y4m4XNE1JNtQuR2bSZPHVrzODkR16ujYTBfMA8GA1UdEwEB/wQF
MAMBAf8wDgYDVR0PAQH/BAQDAgG2MB0GA1UdJQQWMBQGCCsGAQUFBwMBBggrBgEF
BQcDAjAdBgNVHQ4EFgQUNXd5bvluIV9YAhGc5yMHc6OzXpMwCgYIKoZIzj0EAwID
SAAwRQIhAODte/qS6CE30cvnQpxP/ObWBPIPZnHtkFHIIC1AOSXwAiBGCGQE+aJY
W72Rw0Y1ckvlt6sU0urkzGuj5wxVF/gSYA==
-----END CERTIFICATE-----
`

const testCertificateWithNames = `-----BEGIN CERTIFICATE-----
MIICCzCCAbGgAwIBAgIUaSxlh4KjTpuZQgqNhzWQnyz+654wCgYIKoZIzj0EAwIw
NTELMAkGA1UEBhMCVUExDTALBgNVBAoMBFRlc3QxFzAVBgNVBAMMDnJvdXRlci5l
eGFtcGxlMB4XDTI2MTIzMTEwMTIwNloXDTM2MTIyODEwMTIwNlowNTELMAkGA1UE
BhMCVUExDTALBgNVBAoMBFRlc3QxFzAVBgNVBAMMDnJvdXRlci5leGFtcGxlMFkw
EwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEfXZElOTEi3/g3cqkwubp5wu9GFvtIKfo
aUDkQ1M3TRz1i3z5Q8jjXNv40rnDu5z3xAgwq5gmL67oIdRuspynoaOBnjCBmzAd
BgNVHQ4EFgQUmYaZy97+HLt5U6AWlzAe+5mxFC0wDAYDVR0TAQH/BAIwADBsBgNV
HREEZTBjgg5yb3V0ZXIuZXhhbXBsZYIQKi5yb3V0ZXIuZXhhbXBsZYcEwAACAYcQ
IAENuAAAAAAAAAAAAAAAAYENYUBleGFtcGxlLmNvbYYYaHR0cHM6Ly9yb3V0ZXIu
ZXhhbXBsZS9hMAoGCCqGSM49BAMCA0gAMEUCICuxyJ9KjvTiWKbOiAqzYM8918Gz
H7dclMbgOk/FA8cgAiEAmaRjqqGeriS/MwxqTXIRcK+vO0wSEoRH6GTKckjJ810=
-----END CERTIFICATE-----
`

// dataSourceInputs returns the same configurations with different entries in the menu, and an error of the router.
func dataSourceInputs(name string, r *schema.Resource) (all []dataSourceInput) {
	_, hasID := r.Schema["id"]
	isSettings := !hasID // such a menu has one entry without an ID
	for _, s := range r.Schema {
		if _, ok := s.Elem.(*schema.Resource); ok {
			isSettings = false
		}
	}
	row := func(id string, text, number, flag string) MikrotikItem {
		item := MikrotikItem{}
		if !isSettings {
			item[".id"] = id
		}
		fill := func(attributes map[string]*schema.Schema) {
			for _, attribute := range slices.Sorted(maps.Keys(attributes)) {
				s := attributes[attribute]
				if attribute == "id" || strings.HasPrefix(attribute, "___") {
					continue
				}
				value := text
				switch s.Type {
				case schema.TypeInt, schema.TypeFloat:
					value = number
				case schema.TypeBool:
					value = flag
				}
				item[SnakeToKebab(attribute)] = value
			}
		}
		fill(r.Schema)
		for _, name := range slices.Sorted(maps.Keys(r.Schema)) {
			if block, ok := r.Schema[name].Elem.(*schema.Resource); ok {
				fill(block.Schema)
			}
		}
		return item
	}
	rows := func(items ...MikrotikItem) map[string]MikrotikItem {
		result := map[string]MikrotikItem{}
		for _, item := range items {
			result[fmt.Sprintf("*%d", len(result)+1)] = item
		}
		return result
	}
	full, zero := row("*1", "7,8", "7", "true"), row("*2", "", "0", "false")
	sparse := MikrotikItem{}
	if !isSettings {
		sparse[".id"] = "*3"
	}
	other := maps.Clone(sparse)
	other["not-in-the-schema"] = "7"
	menus := []map[string]MikrotikItem{
		rows(full, zero, sparse), rows(full), rows(zero), rows(sparse), rows(),
		rows(row("*1", "7", "x", "true")), rows(other), rows(MikrotikItem{}),
	}

	null, a, b, zeros := map[string]cty.Value{}, map[string]cty.Value{}, map[string]cty.Value{}, map[string]cty.Value{}
	for attribute, t := range r.ImpliedType().AttributeTypes() {
		null[attribute] = cty.NullVal(t)
		if s := r.Schema[attribute]; s != nil && isConfigurableBlock(s) {
			_, _, null[attribute] = samples(s, t)
		}
		a[attribute], b[attribute], zeros[attribute] = null[attribute], null[attribute], null[attribute]
		if s := r.Schema[attribute]; s != nil && !s.ReadOnly() && !strings.HasPrefix(attribute, "___") {
			a[attribute], b[attribute], zeros[attribute] = configurable(s, t)
			if s.Required {
				null[attribute] = a[attribute]
			}
		}
	}
	if name == "routeros_x509" {
		a["data"], b["data"] = cty.StringVal(testCertificate), cty.StringVal("  "+strings.ReplaceAll(testCertificate, "\n", "\n  "))
	}
	if name == "routeros_wifi_easy_connect" {
		a["type"], b["type"], zeros["type"] = cty.StringVal("WPA2-EAP"), cty.StringVal("nopass"), cty.NullVal(cty.String)
		a["eap_method"], b["eap_method"] = cty.StringVal("TTLS"), cty.StringVal("PWD")
	}
	configs := []map[string]cty.Value{null, a, b, zeros}
	if name == "routeros_x509" {
		for _, data := range []string{
			testCertificateWithNames, testCertificate + testCertificateWithNames, "7" + testCertificateWithNames,
			"-----BEGIN CERTIFICATE-----\nMTIz\n-----END CERTIFICATE-----\n",
		} {
			config := maps.Clone(null)
			config["data"] = cty.StringVal(data)
			configs = append(configs, config)
		}
	}
	first := []map[string]cty.Value{null}
	if name == "routeros_ip_firewall" || name == "routeros_ipv6_firewall" { // without a section they do not ask the router
		first = append(first, a)
	}
	if s := r.Schema[KeyFilter]; s != nil {
		for _, filter := range []map[string]cty.Value{{"disabled": cty.StringVal("true")}, {"comment": cty.StringVal(""), "disabled": cty.StringVal("false")}} {
			filtered := maps.Clone(null)
			filtered[KeyFilter] = cty.MapVal(filter)
			configs = append(configs, filtered)
		}
	}
	for _, transport := range testNames {
		for _, config := range first {
			for _, menu := range menus {
				all = append(all, dataSourceInput{Transport: transport, Rows: menu, Config: toRecord(cty.ObjectVal(config))})
			}
			all = append(all, dataSourceInput{Transport: transport, Trap: "failure: rejected by the test", Config: toRecord(cty.ObjectVal(config))})
		}
		for _, config := range configs[1:] {
			all = append(all, dataSourceInput{Transport: transport, Rows: menus[0], Config: toRecord(cty.ObjectVal(config))})
		}
	}
	return all
}

// configurable returns samples without the read-only attributes of a block, which no configuration can have.
func configurable(s *schema.Schema, t cty.Type) (a, b, zero cty.Value) {
	a, b, zero = samples(s, t)
	block, ok := s.Elem.(*schema.Resource)
	if !ok {
		return a, b, zero
	}
	clean := func(list cty.Value) cty.Value {
		object := list.AsValueSlice()[0].AsValueMap()
		for name, nested := range block.Schema {
			if nested.ReadOnly() {
				object[name] = cty.NullVal(nested.AttributeType())
			}
		}
		return cty.ListVal([]cty.Value{cty.ObjectVal(object)})
	}
	return clean(a), clean(b), zero
}

func readDataSource(t *testing.T, name string, in dataSourceInput, framework bool) (out dataSourceAnswer) {
	t.Helper()
	ctx, p := context.Background(), NewProvider()
	router := &unsetRouter{rows: in.Rows, printsAlways: true}
	if in.Trap != "" {
		router.hook = func(string, map[string]string) (string, bool) { return in.Trap, true }
	}
	p.SetMeta(router.client(t, in.Transport))
	server := serverOf(t, p, framework)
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
	if sdkMode != "" {
		recorded = map[string][]sdkCase[dataSourceInput, dataSourceAnswer]{}
		for name, r := range p.DataSourcesMap {
			for _, in := range dataSourceInputs(name, r) {
				c := asRecorded(t, sdkCase[dataSourceInput, dataSourceAnswer]{In: in})
				c.Out = readDataSource(t, name, c.In, false)
				recorded[name] = append(recorded[name], asRecorded(t, c))
			}
		}
	}
	if sdkMode == "record" {
		saveServedRecord(t, func(record *servedRecord) { record.DataSources = recorded })
	}

	compared := 0
	for name, cases := range recorded {
		if p.DataSourcesMap[name] == nil {
			t.Errorf("the provider has lost the data source %s", name)
			continue
		}
		for i, c := range cases {
			got := asRecorded(t, readDataSource(t, name, c.In, true))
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
