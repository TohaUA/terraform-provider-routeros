package routeros

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

// tlsVersionResources726 are the five menus whose tls-version choices grew in
// 7.26, with the least configuration each one plans with.
var tlsVersionResources726 = map[string]struct {
	resource func() *schema.Resource
	config   map[string]interface{}
}{
	"ip_service":            {ResourceIpService, map[string]interface{}{"numbers": "api-ssl", "port": 8729}},
	"ovpn_client":           {ResourceOpenVPNClient, map[string]interface{}{"name": "c", "connect_to": "192.0.2.10", "user": "u"}},
	"ovpn_server":           {ResourceOpenVPNServer, map[string]interface{}{"name": "s", "certificate": "crt"}},
	"interface_sstp_client": {ResourceInterfaceSSTPClient, map[string]interface{}{"name": "c", "connect_to": "192.0.2.10", "user": "u", "password": "p"}},
	"interface_sstp_server": {ResourceInterfaceSSTPServer, map[string]interface{}{}},
}

func TestRouterOS726TLSVersions(t *testing.T) {
	all := []string{"any", "only-1.2", "only-1.3", "min-1.2", "min-1.3"}

	t.Run("check by router build", func(t *testing.T) {
		for _, tc := range []struct {
			build string
			m     interface{}
			new   bool // whether the 7.26 choices pass
		}{
			{"7.25.3 (stable)", nil, false},
			{"7.25.1", nil, false},
			{"7.26rc4 (testing)", nil, true},
			{"7.26 (stable)", nil, true},
			{"7.27.1 (stable)", nil, true},
			{"unknown version", &recorder726{}, true},
			{"no client", "not a client", true},
		} {
			m := tc.m
			if m == nil {
				m = &recorder726{build: tc.build}
			}
			for _, v := range all {
				err := checkTLSVersion726(v, m)
				want := tc.new || v == "any" || v == "only-1.2"
				if (err == nil) != want {
					t.Errorf("%s, %s: err = %v, want accepted = %t", tc.build, v, err, want)
				}
				if err != nil && !(strings.Contains(err.Error(), v) && strings.Contains(err.Error(), "7.26") && strings.Contains(err.Error(), "7.25")) {
					t.Errorf("%s, %s: message names neither the value nor the versions: %v", tc.build, v, err)
				}
			}
		}
	})

	for name, tc := range tlsVersionResources726 {
		t.Run(name, func(t *testing.T) {
			r := tc.resource()
			validate := r.Schema["tls_version"].ValidateFunc
			if validate == nil {
				t.Fatal("tls_version has no validator")
			}
			for _, v := range all {
				if _, errs := validate(v, "tls_version"); len(errs) != 0 {
					t.Errorf("validator rejects %s: %v", v, errs)
				}
			}
			for _, v := range []string{"min-1.4", "only-1.1", "ANY", ""} {
				if _, errs := validate(v, "tls_version"); len(errs) == 0 {
					t.Errorf("validator accepts %q", v)
				}
			}

			// The plan itself must carry the version check, per resource.
			plan := func(build, value string, prior ...map[string]string) error {
				raw := map[string]interface{}{"tls_version": value}
				for k, v := range tc.config {
					raw[k] = v
				}
				// Diff-suppress functions read the raw config, so supply it.
				attrs := map[string]cty.Value{}
				for attr, typ := range r.CoreConfigSchema().ImpliedType().AttributeTypes() {
					attrs[attr] = cty.NullVal(typ)
					if typ.IsListType() && typ.ElementType().IsObjectType() {
						attrs[attr] = cty.ListValEmpty(typ.ElementType())
					}
				}
				for k, v := range raw {
					switch v := v.(type) {
					case string:
						attrs[k] = cty.StringVal(v)
					case int:
						attrs[k] = cty.NumberIntVal(int64(v))
					}
				}
				config := terraform.NewResourceConfigRaw(raw)
				config.CtyValue = cty.ObjectVal(attrs)
				state := &terraform.InstanceState{Attributes: map[string]string{}, RawConfig: config.CtyValue}
				if len(prior) != 0 {
					// An existing resource: the plan is an update.
					state.ID = "*1"
					state.Attributes = map[string]string{"id": "*1"}
					for k, v := range prior[0] {
						state.Attributes[k] = v
					}
				}
				_, err := r.Diff(context.Background(), state, config, &recorder726{build: build, transport: TransportREST})
				return err
			}
			for _, v := range []string{"only-1.3", "min-1.2", "min-1.3"} {
				if err := plan("7.25.3 (stable)", v); err == nil || !strings.Contains(err.Error(), "requires RouterOS 7.26") {
					t.Errorf("plan with %s on 7.25.3: err = %v, want the version error", v, err)
				}
				if err := plan("7.26rc4 (testing)", v); err != nil {
					t.Errorf("plan with %s on 7.26rc4: %v", v, err)
				}
			}
			for _, v := range []string{"any", "only-1.2"} {
				if err := plan("7.25.3 (stable)", v); err != nil {
					t.Errorf("plan with %s on 7.25.3: %v", v, err)
				}
			}

			// An update that changes nothing but tls_version is checked too.
			prior := map[string]string{"tls_version": "only-1.2"}
			for k, v := range tc.config {
				prior[k] = fmt.Sprint(v)
			}
			if err := plan("7.25.3 (stable)", "min-1.2", prior); err == nil || !strings.Contains(err.Error(), "requires RouterOS 7.26") {
				t.Errorf("update to min-1.2 on 7.25.3: err = %v, want the version error", err)
			}
			if err := plan("7.26rc4 (testing)", "min-1.2", prior); err != nil {
				t.Errorf("update to min-1.2 on 7.26rc4: %v", err)
			}
		})
	}
}

// Email tls_version exists only from 7.26. Observed on CHR: 7.25.3 answers
// "unknown parameter tls-version"; 7.26rc4 defaults to min-1.2, accepts all
// five choices and leaves the tls policy as it was.
func TestRouterOS726EmailTLSVersion(t *testing.T) {
	r := ResourceToolEmail()
	str := cty.StringVal
	write := func(t *testing.T, build string, prior map[string]string, values map[string]cty.Value) MikrotikItem {
		t.Helper()
		c := &recorder726{build: build, transport: TransportREST}
		if _, diags := apply726(t, r, prior, values, c); diags.HasError() {
			t.Fatal(diags)
		}
		if len(c.writes) != 1 {
			t.Fatalf("writes = %d, want 1", len(c.writes))
		}
		return c.writes[0]
	}

	t.Run("older router never receives the parameter", func(t *testing.T) {
		item := write(t, "7.25.3 (stable)", nil, map[string]cty.Value{"server": str("smtp.example.com")})
		if v, ok := item["tls-version"]; ok {
			t.Fatalf("tls-version=%q sent to 7.25.3: %v", v, item)
		}
		item = write(t, "7.25.3 (stable)", map[string]string{"server": "old", "tls": "starttls"}, map[string]cty.Value{"server": str("smtp.example.com")})
		if v, ok := item["tls-version"]; ok {
			t.Fatalf("tls-version=%q sent to 7.25.3 on update: %v", v, item)
		}
		// State last refreshed on 7.26, router since downgraded or replaced.
		item = write(t, "7.25.3 (stable)", map[string]string{"server": "old", "tls_version": "only-1.3"}, map[string]cty.Value{"server": str("smtp.example.com")})
		if v, ok := item["tls-version"]; ok {
			t.Fatalf("stale tls-version=%q sent to 7.25.3: %v", v, item)
		}
		if item["server"] != "smtp.example.com" {
			t.Fatalf("payload = %v", item)
		}
	})
	t.Run("configured on an older router is refused at plan", func(t *testing.T) {
		for _, v := range []string{"any", "min-1.2"} {
			raw := map[string]interface{}{"tls_version": v}
			attrs := map[string]cty.Value{}
			for attr, typ := range r.CoreConfigSchema().ImpliedType().AttributeTypes() {
				attrs[attr] = cty.NullVal(typ)
			}
			attrs["tls_version"] = str(v)
			config := terraform.NewResourceConfigRaw(raw)
			config.CtyValue = cty.ObjectVal(attrs)
			state := &terraform.InstanceState{Attributes: map[string]string{}, RawConfig: config.CtyValue}
			_, err := r.Diff(context.Background(), state, config, &recorder726{build: "7.25.3 (stable)", transport: TransportREST})
			if err == nil || !strings.Contains(err.Error(), "tls_version requires RouterOS 7.26") {
				t.Errorf("%s on 7.25.3: err = %v, want the version error", v, err)
			}
			if _, err := r.Diff(context.Background(), state, config, &recorder726{build: "7.26rc4 (testing)", transport: TransportREST}); err != nil {
				t.Errorf("%s on 7.26rc4: %v", v, err)
			}
		}
	})
	t.Run("7.26 sends the choice and does not change the tls policy", func(t *testing.T) {
		prior := map[string]string{"tls": "starttls", "tls_version": "min-1.2"}
		item := write(t, "7.26rc4 (testing)", prior, map[string]cty.Value{"tls_version": str("only-1.3")})
		if item["tls-version"] != "only-1.3" {
			t.Fatalf("payload = %v", item)
		}
		if v, ok := item["tls"]; ok && v != "starttls" {
			t.Fatalf("tls policy changed to %q: %v", v, item)
		}
	})
	t.Run("an unconfigured choice is not replaced by another value", func(t *testing.T) {
		prior := map[string]string{"server": "old", "tls_version": "only-1.3"}
		item := write(t, "7.26rc4 (testing)", prior, map[string]cty.Value{"server": str("smtp.example.com")})
		if v, ok := item["tls-version"]; ok && v != "only-1.3" {
			t.Fatalf("tls-version rewritten to %q: %v", v, item)
		}
	})
}

// Fetch tls-version exists only from 7.26. Observed on CHR over API and REST:
// 7.25.3 refuses any fetch that carries it; 7.26rc4 completes the fetch with
// each of the five choices and refuses an invalid one.
func TestRouterOS726FetchTLSVersion(t *testing.T) {
	r := ResourceToolFetch()
	str := cty.StringVal
	url := str("https://example.test/")
	plan := func(build string, values map[string]cty.Value) error {
		raw, legacy := map[string]cty.Value{}, map[string]interface{}{}
		for attr, typ := range r.CoreConfigSchema().ImpliedType().AttributeTypes() {
			raw[attr] = cty.NullVal(typ)
		}
		for name, value := range values {
			raw[name] = value
			legacy[name] = legacyValue726(value)
		}
		config := terraform.NewResourceConfigRaw(legacy)
		config.CtyValue = cty.ObjectVal(raw)
		state := &terraform.InstanceState{Attributes: map[string]string{}, RawConfig: config.CtyValue}
		_, err := r.Diff(context.Background(), state, config, &recorder726{build: build, transport: TransportREST})
		return err
	}

	t.Run("validator", func(t *testing.T) {
		validate := r.Schema["tls_version"].ValidateFunc
		for _, v := range []string{"any", "only-1.2", "only-1.3", "min-1.2", "min-1.3"} {
			if _, errs := validate(v, "tls_version"); len(errs) != 0 {
				t.Errorf("%s rejected: %v", v, errs)
			}
		}
		if _, errs := validate("only-1.1", "tls_version"); len(errs) == 0 {
			t.Error("only-1.1 accepted")
		}
	})
	t.Run("sent on 7.26, omitted when not configured", func(t *testing.T) {
		c := &recorder726{build: "7.26rc4 (testing)", transport: TransportREST}
		if _, diags := apply726(t, r, nil, map[string]cty.Value{"url": url, "tls_version": str("only-1.3")}, c); diags.HasError() {
			t.Fatal(diags)
		}
		if len(c.writes) != 1 || c.writes[0]["tls-version"] != "only-1.3" {
			t.Fatalf("writes = %v", c.writes)
		}
		for _, build := range []string{"7.25.3 (stable)", "7.26rc4 (testing)"} {
			c := &recorder726{build: build, transport: TransportREST}
			// A value left in state by an earlier run must not be sent again.
			if _, diags := apply726(t, r, map[string]string{"url": "https://old.test/", "tls_version": "only-1.3"}, map[string]cty.Value{"url": url}, c); diags.HasError() {
				t.Fatal(diags)
			}
			if len(c.writes) != 1 {
				t.Fatalf("%s: writes = %v", build, c.writes)
			}
			if v, ok := c.writes[0]["tls-version"]; ok {
				t.Fatalf("%s: tls-version=%q sent though not configured", build, v)
			}
		}
	})
	t.Run("refused at plan before 7.26", func(t *testing.T) {
		values := map[string]cty.Value{"url": url, "tls_version": str("any")}
		if err := plan("7.25.3 (stable)", values); err == nil || !strings.Contains(err.Error(), "tls_version requires RouterOS 7.26") {
			t.Errorf("7.25.3: err = %v, want the version error", err)
		}
		if err := plan("7.26rc4 (testing)", values); err != nil {
			t.Errorf("7.26rc4: %v", err)
		}
		if err := plan("7.25.3 (stable)", map[string]cty.Value{"url": url}); err != nil {
			t.Errorf("7.25.3 without tls_version: %v", err)
		}
	})
	t.Run("typed and generic together are refused at plan", func(t *testing.T) {
		generic := cty.MapVal(map[string]cty.Value{"tls-version": str("min-1.3")})
		err := plan("7.26rc4 (testing)", map[string]cty.Value{"url": url, "tls_version": str("only-1.3"), "arguments": generic})
		if err == nil || !strings.Contains(err.Error(), "configured twice") {
			t.Errorf("err = %v, want the duplicate error", err)
		}
		if err := plan("7.26rc4 (testing)", map[string]cty.Value{"url": url, "arguments": generic}); err != nil {
			t.Errorf("generic argument alone: %v", err)
		}
	})
}

// secp256r1 is the 7.26 name for prime256v1. Observed on CHR over API and
// REST: 7.25.3 rejects it; 7.26rc4 accepts it and reads back prime256v1.
func TestRouterOS726CertificateCurveAlias(t *testing.T) {
	r := ResourceSystemCertificate()
	str := cty.StringVal
	plan := func(build string, prior map[string]string, curve string) (*terraform.InstanceDiff, error) {
		values := map[string]cty.Value{"name": str("c"), "common_name": str("c"), "key_size": str(curve)}
		raw, legacy := map[string]cty.Value{}, map[string]interface{}{}
		for attr, typ := range r.CoreConfigSchema().ImpliedType().AttributeTypes() {
			raw[attr] = cty.NullVal(typ)
		}
		for name, value := range values {
			raw[name] = value
			legacy[name] = legacyValue726(value)
		}
		config := terraform.NewResourceConfigRaw(legacy)
		config.CtyValue = cty.ObjectVal(raw)
		state := &terraform.InstanceState{Attributes: map[string]string{}, RawConfig: config.CtyValue}
		if prior != nil {
			state.ID = "*1"
			state.Attributes = map[string]string{"id": "*1", "name": "c", "common_name": "c"}
			for k, v := range prior {
				state.Attributes[k] = v
			}
		}
		return r.Diff(context.Background(), state, config, &recorder726{build: build, transport: TransportREST})
	}

	if _, errs := r.Schema["key_size"].ValidateFunc("secp256r1", "key_size"); len(errs) != 0 {
		t.Errorf("secp256r1 rejected: %v", errs)
	}
	t.Run("refused at plan before 7.26", func(t *testing.T) {
		if _, err := plan("7.25.3 (stable)", nil, "secp256r1"); err == nil || !strings.Contains(err.Error(), "requires RouterOS 7.26") {
			t.Errorf("secp256r1 on 7.25.3: err = %v, want the version error", err)
		}
		if _, err := plan("7.25.3 (stable)", nil, "prime256v1"); err != nil {
			t.Errorf("prime256v1 on 7.25.3: %v", err)
		}
		diff, err := plan("7.26rc4 (testing)", nil, "secp256r1")
		if err != nil {
			t.Fatalf("secp256r1 on 7.26rc4: %v", err)
		}
		// The name the user chose is what a create sends.
		if diff == nil || diff.Attributes["key_size"] == nil || diff.Attributes["key_size"].New != "secp256r1" {
			t.Errorf("create plan = %v, want key_size secp256r1", diff)
		}
	})
	t.Run("the reported name does not plan a replacement", func(t *testing.T) {
		replaces := func(prior, curve string) bool {
			diff, err := plan("7.26rc4 (testing)", map[string]string{"key_size": prior}, curve)
			if err != nil {
				t.Fatal(err)
			}
			if diff == nil {
				return false
			}
			_, changed := diff.Attributes["key_size"]
			return changed
		}
		if replaces("prime256v1", "secp256r1") {
			t.Error("secp256r1 against a reported prime256v1 plans a change")
		}
		if replaces("prime256v1", "prime256v1") {
			t.Error("unchanged curve plans a change")
		}
		// The suppression must not hide a real change of curve.
		if !replaces("prime256v1", "secp384r1") {
			t.Error("a different curve plans no change")
		}
		if !replaces("secp384r1", "secp256r1") {
			t.Error("secp384r1 to secp256r1 plans no change")
		}
	})
}
