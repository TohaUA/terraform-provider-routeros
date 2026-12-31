package routeros

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

var activePort = regexp.MustCompile(`ActivePort:[1-9]\d*`)

// providerAnswer is what a provider block leads to.
type providerAnswer struct {
	Validation []string `json:"validation"`
	Configure  []string `json:"configure"`
	Client     string   `json:"client"`
	Requests   bool     `json:"requests"`
}

type providerBlock struct {
	env    map[string]string
	values map[string]any
}

// providerBlocks have words for what differs between runs: REST, API, HTTPS and APIS are the router, PIN is its fingerprint,
// and CA is a file with its certificate.
func providerBlocks() map[string]providerBlock {
	type (
		env = map[string]string
		set = map[string]any
	)
	with := func(url string, more set) set {
		all := set{"hosturl": url, "username": "admin", "password": "secret"}
		maps.Copy(all, more)
		return all
	}
	blocks := map[string]providerBlock{
		"nothing":                     {},
		"only hosturl":                {nil, set{"hosturl": "REST"}},
		"only username":               {nil, set{"username": "admin"}},
		"empty hosturl":               {nil, with("", nil)},
		"empty username":              {nil, with("REST", set{"username": ""})},
		"empty strings":               {nil, with("REST", set{"password": "", "ca_certificate": "", "tls_fingerprint": ""})},
		"everything":                  {nil, with("HTTPS", set{"insecure": true, "rest_timeout": 10, "suppress_syso_del_warn": true, "reset_removed_attributes": true, "reset_settings_on_destroy": true})},
		"everything false":            {nil, with("HTTPS", set{"insecure": false, "rest_timeout": 10, "tls_fingerprint": "PIN", "suppress_syso_del_warn": false, "reset_removed_attributes": false, "reset_settings_on_destroy": false})},
		"from the environment":        {env{"ROS_HOSTURL": "HTTPS", "ROS_USERNAME": "admin", "ROS_PASSWORD": "secret", "ROS_INSECURE": "true", "ROS_SUPPRESS_SYSO_DEL_WARN": "true", "ROS_RESET_REMOVED_ATTRIBUTES": "true", "ROS_RESET_SETTINGS_ON_DESTROY": "true"}, nil},
		"environment with a CA":       {env{"ROS_HOSTURL": "HTTPS", "ROS_USERNAME": "admin", "ROS_CA_CERTIFICATE": "CA"}, nil},
		"environment with a pin":      {env{"ROS_HOSTURL": "APIS", "ROS_USERNAME": "admin", "ROS_TLS_FINGERPRINT": "PIN"}, nil},
		"environment overridden":      {env{"ROS_HOSTURL": "http://127.0.0.1:1", "ROS_USERNAME": "other", "ROS_PASSWORD": "other", "ROS_INSECURE": "true", "ROS_RESET_REMOVED_ATTRIBUTES": "true"}, with("HTTPS", set{"insecure": false, "tls_fingerprint": "PIN", "reset_removed_attributes": false})},
		"empty string for a variable": {env{"ROS_HOSTURL": "HTTPS", "ROS_USERNAME": "other"}, set{"hosturl": "", "username": ""}},
		"insecure and CA":             {nil, with("HTTPS", set{"insecure": true, "ca_certificate": "CA"})},
		"insecure and pin":            {nil, with("HTTPS", set{"insecure": true, "tls_fingerprint": "PIN"})},
		"CA and pin":                  {nil, with("HTTPS", set{"ca_certificate": "CA", "tls_fingerprint": "PIN"})},
		"CA in the block, insecure in the environment": {env{"ROS_INSECURE": "true"}, with("HTTPS", set{"ca_certificate": "CA"})},
		"CA":                    {nil, with("HTTPS", set{"ca_certificate": "CA"})},
		"no CA file":            {nil, with("HTTPS", set{"ca_certificate": "/does/not/exist"})},
		"CA file without a CA":  {nil, with("HTTPS", set{"ca_certificate": "NOCA"})},
		"no trusted CA":         {nil, with("HTTPS", nil)},
		"wrong pin":             {nil, with("HTTPS", set{"tls_fingerprint": strings.Repeat("0", 64)})},
		"bad pin":               {nil, with("HTTPS", set{"tls_fingerprint": "7"})},
		"pin without TLS":       {nil, with("REST", set{"tls_fingerprint": "PIN"})},
		"pin without TLS, API":  {nil, with("API", set{"tls_fingerprint": "PIN"})},
		"API":                   {nil, with("API", nil)},
		"APIS":                  {nil, with("APIS", set{"insecure": true})},
		"REST":                  {nil, with("REST", nil)},
		"URL without a scheme":  {nil, with("127.0.0.1:1", nil)},
		"other scheme":          {nil, with("ftp://router", nil)},
		"refused connection":    {nil, with("http://127.0.0.1:1", nil)},
		"refused, API":          {nil, with("api://127.0.0.1:1", nil)},
		"rest_timeout too low":  {nil, with("REST", set{"rest_timeout": 4})},
		"rest_timeout lowest":   {nil, with("REST", set{"rest_timeout": 5})},
		"rest_timeout zero":     {nil, with("REST", set{"rest_timeout": 0})},
		"rest_timeout negative": {nil, with("REST", set{"rest_timeout": -1})},
		"rest_timeout fraction": {nil, with("REST", set{"rest_timeout": 10.5})},
		"rest_timeout huge":     {nil, with("REST", set{"rest_timeout": 1e30})},
		"two faults":            {env{"ROS_INSECURE": "maybe"}, with("REST", set{"rest_timeout": 4})},
	}
	for _, name := range []string{"ROS_INSECURE", "ROS_SUPPRESS_SYSO_DEL_WARN", "ROS_RESET_REMOVED_ATTRIBUTES", "ROS_RESET_SETTINGS_ON_DESTROY"} {
		for _, value := range []string{"true", "false", "1", "0", "TRUE", "True", "t", "yes", "maybe", " "} {
			blocks[fmt.Sprintf("%s is %q", name, value)] = providerBlock{env{name: value}, with("REST", nil)}
		}
	}
	for name := range NewProvider().Schema {
		blocks["unknown "+name] = providerBlock{nil, with("REST", set{name: tftypes.UnknownValue})}
	}
	return blocks
}

func configureBlock(t *testing.T, block providerBlock, served servedNames) (out providerAnswer) {
	t.Helper()
	isolateClientGlobals(t)
	testClearProviderEnv(t)
	secure := map[string]*tlsRouter{"HTTPS": newTLSRouter(t, "REST"), "APIS": newTLSRouter(t, "API")}
	plain := &tlsRouter{fakeRouter: newFakeRouter(t)} // without TLS
	noCA := filepath.Join(t.TempDir(), "noca.pem")
	if err := os.WriteFile(noCA, []byte("7"), 0o600); err != nil {
		t.Fatal(err)
	}
	words := map[string]string{
		"REST": plain.hostURL(t, "REST"), "API": plain.hostURL(t, "API"), "HTTPS": secure["HTTPS"].url, "APIS": secure["APIS"].url,
		"PIN": secure["HTTPS"].fingerprint(), "CA": secure["HTTPS"].caFile(t), "NOCA": noCA,
	}
	for name, value := range block.env {
		if word, ok := words[value]; ok {
			value = word
		}
		t.Setenv(name, value)
	}
	values := maps.Clone(block.values)
	for name, value := range values {
		if word, ok := value.(string); ok && words[word] != "" {
			values[name] = words[word]
		}
	}
	same := func(text string) string {
		for _, word := range slices.Sorted(maps.Keys(words)) {
			text = strings.ReplaceAll(text, words[word], word)
		}
		return testPort.ReplaceAllString(text, "router")
	}

	p := NewProvider()
	server, err := newMuxServer(context.Background(), p, served)
	if err != nil {
		t.Fatal(err)
	}
	value := testProviderConfigValue(t, testProviderSchema(t, server).Provider, values)
	config, err := tfprotov6.NewDynamicValue(value.Type(), value)
	if err != nil {
		t.Fatal(err)
	}
	validation, err := server.ValidateProviderConfig(context.Background(), &tfprotov6.ValidateProviderConfigRequest{Config: &config})
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range diagnosticsToRecord(validation.Diagnostics) {
		out.Validation = append(out.Validation, same(line))
	}
	if testHasErrorDiagnostic(validation.Diagnostics) {
		return out // Terraform ends here
	}
	configured, err := server.ConfigureProvider(context.Background(), &tfprotov6.ConfigureProviderRequest{Config: &config, TerraformVersion: "1.17.3"})
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range diagnosticsToRecord(configured.Diagnostics) {
		out.Configure = append(out.Configure, same(line))
	}
	switch client := p.Meta().(type) {
	case *ApiClient:
		out.Client = fmt.Sprintf("API %s %q %q %s %+v, timeout %v", client.HostURL, client.Username, client.Password, client.Version, *client.extra, client.pool.timeout)
	case *RestClient:
		out.Client = fmt.Sprintf("REST %s %q %q %s %+v, timeout %v", client.HostURL, client.Username, client.Password, client.Version, *client.extra, client.Timeout)
	case *unconfiguredClient:
		out.Client = fmt.Sprintf("no connection, unknown %v, %+v", client.unknown, *client.extra)
	default:
		out.Client = fmt.Sprintf("%v", client)
	}
	out.Client = activePort.ReplaceAllString(same(out.Client), "ActivePort:(port)")
	out.Requests = plain.answered()+secure["HTTPS"].answered()+secure["APIS"].answered() != 0
	return out
}

// Each provider block has to lead to the same errors and warnings and to the same client as with SDKv2.
func TestProviderBlocksAreTheSame(t *testing.T) {
	recorded := readServedRecord(t).Provider
	blocks := providerBlocks()
	if sdkMode != "" {
		recorded = map[string]providerAnswer{}
		for name, block := range blocks {
			t.Run("SDK "+name, func(t *testing.T) {
				recorded[name] = asRecorded(t, configureBlock(t, block, servedNames{}))
			})
		}
	}
	if sdkMode == "record" {
		saveServedRecord(t, func(record *servedRecord) { record.Provider = recorded })
	}
	if len(recorded) != len(blocks) {
		t.Errorf("the test has %d provider blocks, and the record of SDKv2 has %d", len(blocks), len(recorded))
	}
	for name, block := range blocks {
		t.Run(name, func(t *testing.T) {
			if got := asRecorded(t, configureBlock(t, block, frameworkNames())); !reflect.DeepEqual(got, recorded[name]) {
				t.Errorf("got  %s\nSDK  %s", inShort(got), inShort(recorded[name]))
			}
		})
	}
}
