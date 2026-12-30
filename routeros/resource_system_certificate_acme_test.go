package routeros

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-log/tflogtest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

const (
	testACMEType   = "routeros_system_certificate_acme"
	testACMESecret = "dG9wLXNlY3JldC1obWFj"
)

// testACMEServer runs the steps of Terraform for the resource against a fake router.
type testACMEServer struct {
	tfprotov6.ProviderServer
	t       *testing.T
	router  *fakeRouter
	schema  *tfprotov6.Schema
	logs    bytes.Buffer
	seen    bytes.Buffer // everything the provider returned
	private []byte
}

// testACMEValues are the attributes that are not null, as strings. Domain names are separated by commas.
type testACMEValues map[string]string

const testACMEUnknown = "<unknown>"

func newTestACMEServer(t *testing.T, transport string) *testACMEServer {
	t.Helper()
	testClearProviderEnv(t)

	previousPoll, previousLookup := acmePollInterval, lookupTimeout
	acmePollInterval, lookupTimeout = 20*time.Millisecond, 500*time.Millisecond
	t.Cleanup(func() { acmePollInterval, lookupTimeout = previousPoll, previousLookup })

	s := &testACMEServer{t: t, router: newFakeRouter(t)}
	s.router.handle("/certificate/add-acme", s.add(nil))
	s.router.handle("/certificate/remove", func(args map[string]string) fakeReply {
		s.router.mu.Lock()
		defer s.router.mu.Unlock()
		before := len(s.router.certs)
		s.router.certs = slices.DeleteFunc(s.router.certs, func(c MikrotikItem) bool { return c[".id"] == args["numbers"] })
		if len(s.router.certs) == before {
			return fakeReply{trap: "no such item"}
		}
		return fakeReply{}
	})
	s.router.handle("/certificate/set", func(args map[string]string) fakeReply {
		s.set(args[".id"], MikrotikItem{"name": args["name"]})
		return fakeReply{}
	})

	s.ProviderServer = testMuxServer(t, NewProvider())
	s.schema = testProviderSchema(t, s).ResourceSchemas[testACMEType]
	diags := testConfigureServer(t, s, map[string]any{
		"hosturl": s.router.hostURL(t, transport), "username": "admin", "password": "secret", "rest_timeout": 1,
	})
	if testHasErrorDiagnostic(diags) {
		t.Fatal(testDiagnosticText(diags))
	}

	return s
}

func testACMETransports(t *testing.T, test func(t *testing.T, s *testACMEServer)) {
	t.Helper()
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) { test(t, newTestACMEServer(t, transport)) })
	}
}

// issued is what the router shows for a certificate it got from the authority.
func testACMEIssued(fingerprint string) MikrotikItem {
	return MikrotikItem{
		"fingerprint": fingerprint, "invalid-after": "until-" + fingerprint, "acme-status": "next update at 2027.01.27-07:09:16",
		"comment": "", "private-key": "true",
	}
}

// add creates a certificate that is not issued. A moment later it gets the result, by default an issued certificate.
func (s *testACMEServer) add(result MikrotikItem) func(map[string]string) fakeReply {
	return func(args map[string]string) fakeReply {
		s.router.mu.Lock()
		id := fmt.Sprintf("*%d", len(s.router.commands))
		s.router.certs = append(s.router.certs, MikrotikItem{
			".id": id, "name": args["name"], "domain-names": args["domain-names"], "directory-url": args["directory-url"],
			"acme-managed": "true",
		})
		s.router.mu.Unlock()

		later := result
		if later == nil {
			later = testACMEIssued("first")
		}
		time.AfterFunc(80*time.Millisecond, func() { s.set(id, later) })
		return fakeReply{}
	}
}

func (s *testACMEServer) set(id string, values MikrotikItem) {
	s.router.mu.Lock()
	defer s.router.mu.Unlock()
	for _, certificate := range s.router.certs {
		if certificate[".id"] == id {
			maps.Copy(certificate, values)
		}
	}
}

func (s *testACMEServer) certificates() []MikrotikItem {
	s.router.mu.Lock()
	defer s.router.mu.Unlock()
	var certificates []MikrotikItem
	for _, certificate := range s.router.certs {
		certificates = append(certificates, maps.Clone(certificate))
	}
	return certificates
}

func (s *testACMEServer) context() context.Context {
	return tflogtest.RootLogger(context.Background(), &s.logs)
}

func (s *testACMEServer) encode(values testACMEValues) *tfprotov6.DynamicValue {
	s.t.Helper()

	objectType := s.schema.ValueType().(tftypes.Object)
	object := tftypes.NewValue(objectType, nil)
	if values != nil {
		attrs := map[string]tftypes.Value{}
		for name, attrType := range objectType.AttributeTypes {
			text, ok := values[name]
			switch {
			case !ok:
				attrs[name] = tftypes.NewValue(attrType, nil)
			case text == testACMEUnknown:
				attrs[name] = tftypes.NewValue(attrType, tftypes.UnknownValue)
			case name == "domain_names":
				var domains []tftypes.Value
				for _, domain := range strings.Split(text, ",") {
					domains = append(domains, tftypes.NewValue(tftypes.String, domain))
				}
				attrs[name] = tftypes.NewValue(attrType, domains)
			case name == "timeouts":
				attrs[name] = tftypes.NewValue(attrType, map[string]tftypes.Value{
					"create": tftypes.NewValue(tftypes.String, text), "update": tftypes.NewValue(tftypes.String, text),
				})
			case attrType.Is(tftypes.Bool):
				attrs[name] = tftypes.NewValue(attrType, text == "true")
			case attrType.Is(tftypes.Number):
				var number int
				if _, err := fmt.Sscan(text, &number); err != nil {
					s.t.Fatal(err)
				}
				attrs[name] = tftypes.NewValue(attrType, number)
			default:
				attrs[name] = tftypes.NewValue(attrType, text)
			}
		}
		object = tftypes.NewValue(objectType, attrs)
	}
	encoded, err := tfprotov6.NewDynamicValue(objectType, object)
	if err != nil {
		s.t.Fatal(err)
	}

	return &encoded
}

func (s *testACMEServer) decode(encoded *tfprotov6.DynamicValue) testACMEValues {
	s.t.Helper()

	s.seen.Write(encoded.MsgPack)
	value, err := encoded.Unmarshal(s.schema.ValueType())
	if err != nil {
		s.t.Fatal(err)
	}
	if value.IsNull() {
		return nil
	}
	attrs := map[string]tftypes.Value{}
	if err := value.As(&attrs); err != nil {
		s.t.Fatal(err)
	}

	values := testACMEValues{}
	for name, attr := range attrs {
		if attr.IsNull() {
			continue
		}
		if !attr.IsFullyKnown() {
			values[name] = testACMEUnknown
			continue
		}
		var text string
		var flag bool
		var list []tftypes.Value
		var object map[string]tftypes.Value
		switch {
		case attr.As(&text) == nil:
			values[name] = text
		case attr.As(&flag) == nil:
			values[name] = fmt.Sprint(flag)
		case attr.As(&list) == nil:
			var items []string
			for _, item := range list {
				if err := item.As(&text); err != nil {
					s.t.Fatal(err)
				}
				items = append(items, text)
			}
			slices.Sort(items)
			values[name] = strings.Join(items, ",")
		case attr.As(&object) == nil:
			if err := object["create"].As(&text); err != nil {
				s.t.Fatal(err)
			}
			values[name] = text
		default: // the only number is the version of the key
			for number := 1; number < 10; number++ {
				if attr.Equal(tftypes.NewValue(tftypes.Number, number)) {
					values[name] = fmt.Sprint(number)
				}
			}
		}
	}

	return values
}

func (s *testACMEServer) diagnostics(diags []*tfprotov6.Diagnostic) string {
	text := testDiagnosticText(diags)
	s.seen.WriteString(text)
	return text
}

func (s *testACMEServer) validate(config testACMEValues) string {
	s.t.Helper()
	resp, err := s.ValidateResourceConfig(s.context(), &tfprotov6.ValidateResourceConfigRequest{
		TypeName: testACMEType, Config: s.encode(config),
		ClientCapabilities: &tfprotov6.ValidateResourceConfigClientCapabilities{WriteOnlyAttributesAllowed: true},
	})
	if err != nil {
		s.t.Fatal(err)
	}
	return s.diagnostics(resp.Diagnostics)
}

func (s *testACMEServer) tryRefresh(state testACMEValues) (testACMEValues, string) {
	s.t.Helper()
	resp, err := s.ReadResource(s.context(), &tfprotov6.ReadResourceRequest{
		TypeName: testACMEType, CurrentState: s.encode(state), Private: s.private,
	})
	if err != nil {
		s.t.Fatal(err)
	}
	text := s.diagnostics(resp.Diagnostics)
	if text != "" {
		return nil, text
	}
	return s.decode(resp.NewState), ""
}

func (s *testACMEServer) refresh(state testACMEValues) testACMEValues {
	s.t.Helper()
	state, text := s.tryRefresh(state)
	if text != "" {
		s.t.Fatal(text)
	}
	return state
}

func (s *testACMEServer) importState(id string) (testACMEValues, string) {
	s.t.Helper()
	resp, err := s.ImportResourceState(s.context(), &tfprotov6.ImportResourceStateRequest{TypeName: testACMEType, ID: id})
	if err != nil {
		s.t.Fatal(err)
	}
	if text := s.diagnostics(resp.Diagnostics); text != "" {
		return nil, text
	}
	s.private = resp.ImportedResources[0].Private
	return s.tryRefresh(s.decode(resp.ImportedResources[0].State))
}

// plan returns the planned state and whether the plan replaces the certificate.
func (s *testACMEServer) plan(state, config testACMEValues) (testACMEValues, bool) {
	s.t.Helper()

	var proposed testACMEValues
	if config != nil {
		proposed = maps.Clone(config)
		for _, attr := range s.schema.Block.Attributes {
			if value, ok := state[attr.Name]; ok && attr.Computed {
				proposed[attr.Name] = value
			}
		}
	}
	resp, err := s.PlanResourceChange(s.context(), &tfprotov6.PlanResourceChangeRequest{
		TypeName: testACMEType, PriorState: s.encode(state), ProposedNewState: s.encode(proposed), Config: s.encode(config),
		PriorPrivate: s.private,
	})
	if err != nil {
		s.t.Fatal(err)
	}
	if text := s.diagnostics(resp.Diagnostics); text != "" {
		s.t.Fatal(text)
	}
	s.seen.Write(resp.PlannedPrivate)
	s.private = resp.PlannedPrivate

	return s.decode(resp.PlannedState), state != nil && len(resp.RequiresReplace) > 0
}

// change plans and applies one step. A nil configuration removes the certificate.
func (s *testACMEServer) change(state, config testACMEValues) (testACMEValues, string) {
	s.t.Helper()

	planned, _ := s.plan(state, config)
	resp, err := s.ApplyResourceChange(s.context(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName: testACMEType, PriorState: s.encode(state), PlannedState: s.encode(planned), Config: s.encode(config),
		PlannedPrivate: s.private,
	})
	if err != nil {
		s.t.Fatal(err)
	}
	s.seen.Write(resp.Private)
	s.private = resp.Private

	return s.decode(resp.NewState), s.diagnostics(resp.Diagnostics)
}

func (s *testACMEServer) create(config testACMEValues) testACMEValues {
	s.t.Helper()
	state, text := s.change(nil, config)
	if text != "" {
		s.t.Fatal(text)
	}
	return state
}

// recreate is what Terraform does with a tainted resource: refresh, remove, create.
func (s *testACMEServer) recreate(state, config testACMEValues) testACMEValues {
	s.t.Helper()
	if state = s.refresh(state); state != nil {
		if _, text := s.change(state, nil); text != "" {
			s.t.Fatal(text)
		}
	}
	s.private = nil
	return s.create(config)
}

func (s *testACMEServer) wantValues(state, want testACMEValues) {
	s.t.Helper()
	for name, value := range want {
		if state[name] != value {
			s.t.Errorf("%s = %q, want %q", name, state[name], value)
		}
	}
}

func (s *testACMEServer) wantNoChanges(state, config testACMEValues) testACMEValues {
	s.t.Helper()
	state = s.refresh(state)
	planned, replace := s.plan(state, config)
	if replace || !maps.Equal(planned, state) {
		s.t.Errorf("plan = %v, replace %t, want no change of %v", planned, replace, state)
	}
	return state
}

func (s *testACMEServer) wantCommands(want ...string) {
	s.t.Helper()
	if got := s.router.paths(); !slices.Equal(got, want) {
		s.t.Errorf("commands = %v, want %v", got, want)
	}
}

func testACMEConfig(more ...string) testACMEValues {
	config := testACMEValues{"name": "public", "domain_names": "a.example.com,b.example.com"}
	for i := 0; i < len(more); i += 2 {
		config[more[i]] = more[i+1]
	}
	return config
}

func TestSystemCertificateACMECreate(t *testing.T) {
	testACMETransports(t, func(t *testing.T, s *testACMEServer) {
		config := testACMEConfig("directory_url", "https://ca.example.com/directory", "eab_kid", "kid-1",
			"eab_key_b64", testACMESecret, "eab_key_b64_wo_version", "1", "renewal_trigger", "1")
		if text := s.validate(config); text != "" {
			t.Fatal(text)
		}
		state := s.create(config)

		s.wantCommands("/certificate/add-acme")
		want := map[string]string{
			"name": "public", "domain-names": "a.example.com,b.example.com", "directory-url": "https://ca.example.com/directory",
			"eab-kid": "kid-1", "eab-key-b64": testACMESecret,
		}
		if got := s.router.sent()[0].args; !maps.Equal(got, want) {
			t.Errorf("arguments = %v, want %v", got, want)
		}
		s.wantValues(state, testACMEValues{
			"id": "*1", "fingerprint": "first", "invalid_after": "until-first", "expired": "false",
			"acme_status": "next update at 2027.01.27-07:09:16", "eab_key_b64": "", "eab_key_b64_wo_version": "1",
		})
		state = s.wantNoChanges(state, config)

		// The router renews the certificate itself.
		s.set("*1", testACMEIssued("second"))
		state = s.wantNoChanges(state, config)
		s.wantValues(state, testACMEValues{"id": "*1", "fingerprint": "second", "invalid_after": "until-second"})

		if s.logs.Len() == 0 {
			t.Fatal("no log was recorded")
		}
		for what, text := range map[string]string{"the log": s.logs.String(), "a plan or a state": s.seen.String()} {
			if strings.Contains(text, testACMESecret) {
				t.Errorf("%s contains the key", what)
			}
		}
	})
}

// The router keeps the entry with the error as its comment.
func TestSystemCertificateACMEFailure(t *testing.T) {
	testACMETransports(t, func(t *testing.T, s *testACMEServer) {
		s.router.handle("/certificate/add-acme", s.add(MikrotikItem{"comment": "http-01 challenge validation failed " + testACMESecret}))
		config := testACMEConfig("eab_kid", "kid-1", "eab_key_b64", testACMESecret)

		started := time.Now()
		state, text := s.change(nil, config)
		wantDiagnostic(t, text, "ERROR: The certificate was not issued", "the router reports: http-01 challenge validation failed", "tainted")
		if elapsed := time.Since(started); elapsed > 5*time.Second {
			t.Errorf("the error took %s, want it at once", elapsed)
		}
		if strings.Contains(s.seen.String(), testACMESecret) {
			t.Error("a diagnostic or a state shows the key")
		}
		if strings.Contains(s.logs.String(), testACMESecret) {
			t.Error("the log shows the key")
		}
		s.wantValues(state, testACMEValues{"id": "*1"})

		s.router.handle("/certificate/add-acme", s.add(nil))
		state = s.recreate(state, config)
		s.wantValues(state, testACMEValues{"fingerprint": "first"})
		s.wantCommands("/certificate/add-acme", "/certificate/remove", "/certificate/add-acme")
		if got := s.certificates(); len(got) != 1 {
			t.Errorf("certificates = %v, want one", got)
		}
	})
}

func TestSystemCertificateACMETimeout(t *testing.T) {
	for name, result := range map[string]MikrotikItem{
		"pending": {"comment": "waiting for the authority"},
		"expired": {"comment": "waiting for the authority", "fingerprint": "old", "invalid-after": "yesterday", "expired": "true"},
	} {
		t.Run(name, func(t *testing.T) {
			testACMETransports(t, func(t *testing.T, s *testACMEServer) {
				s.router.handle("/certificate/add-acme", s.add(result))
				config := testACMEConfig("timeouts", "400ms")

				state, text := s.change(nil, config)
				wantDiagnostic(t, text, "ERROR: The certificate was not issued", "the time is over", "waiting for the authority")
				s.wantValues(state, testACMEValues{"id": "*1"})
				s.wantCommands("/certificate/add-acme")

				s.router.handle("/certificate/add-acme", s.add(nil))
				s.recreate(state, config)
				if got := s.certificates(); len(got) != 1 {
					t.Errorf("certificates = %v, want one", got)
				}
			})
		})
	}
}

func TestSystemCertificateACMELostReply(t *testing.T) {
	lost := func(reply fakeReply) fakeReply { return fakeReply{closed: true} }

	t.Run("issued", func(t *testing.T) {
		testACMETransports(t, func(t *testing.T, s *testACMEServer) {
			add := s.add(nil)
			s.router.handle("/certificate/add-acme", func(args map[string]string) fakeReply { return lost(add(args)) })
			s.wantValues(s.create(testACMEConfig()), testACMEValues{"id": "*1", "fingerprint": "first"})
			s.wantCommands("/certificate/add-acme")
		})
	})

	// The command blocks longer than the timeout, so the reason is known only from the certificate.
	t.Run("command takes the whole time", func(t *testing.T) {
		testACMETransports(t, func(t *testing.T, s *testACMEServer) {
			add := s.add(MikrotikItem{"comment": "order failed"})
			s.router.handle("/certificate/add-acme", func(args map[string]string) fakeReply {
				add(args)
				return fakeReply{delay: time.Second}
			})
			state, text := s.change(nil, testACMEConfig("timeouts", "300ms"))
			wantDiagnostic(t, text, "the router reports: order failed")
			s.wantValues(state, testACMEValues{"id": "*1"})
		})
	})

	t.Run("did not run", func(t *testing.T) {
		testACMETransports(t, func(t *testing.T, s *testACMEServer) {
			s.router.handle("/certificate/add-acme", func(map[string]string) fakeReply { return lost(fakeReply{}) })
			state, text := s.change(nil, testACMEConfig("timeouts", "300ms"))
			wantDiagnostic(t, text, "The router has no such certificate", "did not report the result")
			s.wantCommands("/certificate/add-acme")
			if state["id"] == "" {
				t.Fatal("the state forgets a certificate that may still appear")
			}
			if got := s.refresh(state); got != nil {
				t.Errorf("state after a refresh = %v, want none", got)
			}
		})
	})

	t.Run("appears later", func(t *testing.T) {
		testACMETransports(t, func(t *testing.T, s *testACMEServer) {
			s.router.handle("/certificate/add-acme", func(map[string]string) fakeReply { return lost(fakeReply{}) })
			config := testACMEConfig("timeouts", "300ms")
			state, _ := s.change(nil, config)

			add := s.add(nil)
			add(map[string]string{"name": "public", "domain-names": "a.example.com,b.example.com"})
			s.router.handle("/certificate/add-acme", add)
			s.wantValues(s.refresh(state), testACMEValues{"id": s.certificates()[0][".id"]})
			s.recreate(state, config)
			if got := s.certificates(); len(got) != 1 {
				t.Errorf("certificates = %v, want one", got)
			}
		})
	})
}

func TestSystemCertificateACMERejected(t *testing.T) {
	testACMETransports(t, func(t *testing.T, s *testACMEServer) {
		s.router.handle("/certificate/add-acme", func(args map[string]string) fakeReply {
			return fakeReply{trap: "bad key " + args["eab-key-b64"]}
		})
		config := testACMEConfig("eab_kid", "kid-1", "eab_key_b64", testACMESecret)
		state, text := s.change(nil, config)
		wantDiagnostic(t, text, "/certificate/add-acme failed", "bad key (sensitive value)")
		if state != nil {
			t.Errorf("state = %v, want none", state)
		}

		add := s.add(MikrotikItem{})
		s.router.handle("/certificate/add-acme", func(args map[string]string) fakeReply {
			add(args)
			return fakeReply{trap: "no connection"}
		})
		state, text = s.change(nil, config)
		wantDiagnostic(t, text, "no connection")
		s.wantValues(state, testACMEValues{"id": s.certificates()[0][".id"]})
	})
}

// Somebody can take the name between the check and the command. The provider must not adopt and later remove that certificate.
func TestSystemCertificateACMENameTaken(t *testing.T) {
	for name, other := range map[string]MikrotikItem{
		"other domains": {"domain-names": "other.example.com", "acme-managed": "true"},
		"issued":        {"domain-names": "a.example.com,b.example.com", "acme-managed": "true", "fingerprint": "x", "invalid-after": "later"},
		"not ACME":      {"fingerprint": "x"},
	} {
		t.Run(name, func(t *testing.T) {
			testACMETransports(t, func(t *testing.T, s *testACMEServer) {
				s.router.handle("/certificate/add-acme", func(args map[string]string) fakeReply {
					s.router.mu.Lock()
					defer s.router.mu.Unlock()
					taken := maps.Clone(other)
					taken[".id"], taken["name"] = "*9", args["name"]
					s.router.certs = append(s.router.certs, taken)
					return fakeReply{trap: "name already exists"}
				})
				state, text := s.change(nil, testACMEConfig())
				wantDiagnostic(t, text, "name already exists")
				if state != nil {
					t.Errorf("state = %v, want none", state)
				}
			})
		})
	}
}

func TestSystemCertificateACMEWithoutConnection(t *testing.T) {
	if _, diags := acmeClient(&unconfiguredClient{}); !diags.HasError() || !strings.Contains(diags[0].Summary, "hosturl is not set") {
		t.Errorf("diagnostics = %v, want the missing setting", diags)
	}
}

// Only the lookups after a command have the short limit. A refresh can wait for a session like every other resource.
func TestSystemCertificateACMESlowRefresh(t *testing.T) {
	testACMETransports(t, func(t *testing.T, s *testACMEServer) {
		config := testACMEConfig()
		state := s.create(config)
		lookupTimeout = time.Nanosecond
		s.wantNoChanges(state, config)
		if _, text := s.change(state, nil); text != "" {
			t.Errorf("destroy: %s", text)
		}
	})
}

func TestSystemCertificateACMEExists(t *testing.T) {
	testACMETransports(t, func(t *testing.T, s *testACMEServer) {
		s.router.certs = []MikrotikItem{{".id": "*9", "name": "public", "fingerprint": "other"}}
		state, text := s.change(nil, testACMEConfig())
		wantDiagnostic(t, text, "The certificate already exists", "*9")
		if state != nil {
			t.Errorf("state = %v, want none", state)
		}
		s.wantCommands()
	})
}

// The IP Cloud name is known only when the certificate is created, and it can still be empty then.
func TestSystemCertificateACMEEmptyDomain(t *testing.T) {
	testACMETransports(t, func(t *testing.T, s *testACMEServer) {
		config := testACMEConfig("domain_names", "")
		if state, text := s.change(nil, config); state != nil || !strings.Contains(text, "Invalid domain name") {
			t.Errorf("state = %v, diagnostics = %q, want an error only", state, text)
		}
		s.wantCommands()
	})
}

func TestSystemCertificateACMEReplacement(t *testing.T) {
	base := testACMEConfig("eab_kid", "kid-1", "eab_key_b64", testACMESecret, "eab_key_b64_wo_version", "1")
	for name, test := range map[string]struct {
		attribute, value string
		replace          bool
	}{
		"name":              {"name", "other", false},
		"renewal trigger":   {"renewal_trigger", "2", false},
		"domain names":      {"domain_names", "a.example.com", true},
		"directory":         {"directory_url", "https://ca.example.com/directory", true},
		"default directory": {"directory_url", letsEncryptDirectoryURL, false},
		"key identifier":    {"eab_kid", "kid-2", true},
		"key version":       {"eab_key_b64_wo_version", "2", true},
		"key alone":         {"eab_key_b64", "b3RoZXI", false},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestACMEServer(t, "API")
			state := s.create(base)
			config := maps.Clone(base)
			config[test.attribute] = test.value
			if _, replace := s.plan(state, config); replace != test.replace {
				t.Errorf("replace = %t, want %t", replace, test.replace)
			}
		})
	}
}

func TestSystemCertificateACMERename(t *testing.T) {
	testACMETransports(t, func(t *testing.T, s *testACMEServer) {
		state := s.create(testACMEConfig())
		config := testACMEConfig("name", "renamed")
		state, text := s.change(state, config)
		if text != "" {
			t.Fatal(text)
		}
		s.wantValues(state, testACMEValues{"id": "*1", "name": "renamed", "fingerprint": "first"})
		s.wantCommands("/certificate/add-acme", "/certificate/set")
		s.wantNoChanges(state, config)
	})
}

func TestSystemCertificateACMERenew(t *testing.T) {
	testACMETransports(t, func(t *testing.T, s *testACMEServer) {
		state := s.create(testACMEConfig("renewal_trigger", "1"))
		renew := func(result MikrotikItem, reply fakeReply) {
			s.router.handle("/certificate/acme-renew", func(args map[string]string) fakeReply {
				time.AfterFunc(80*time.Millisecond, func() { s.set(args["numbers"], result) })
				return reply
			})
		}

		// A failure keeps the old trigger, so that the next plan tries again.
		renew(MikrotikItem{"comment": "http-01 challenge validation failed"}, fakeReply{})
		config := testACMEConfig("renewal_trigger", "2", "timeouts", "2s")
		if planned, _ := s.plan(state, config); planned["fingerprint"] != testACMEUnknown || planned["invalid_after"] != testACMEUnknown {
			t.Errorf("plan = %v, want an unknown fingerprint and invalid_after", planned)
		}
		state, text := s.change(state, config)
		wantDiagnostic(t, text, "The certificate was not renewed", "http-01 challenge validation failed")
		s.wantValues(state, testACMEValues{"id": "*1", "renewal_trigger": "1", "fingerprint": "first"})

		// The old error is still there when the renewal starts, and the reply is lost.
		renew(testACMEIssued("second"), fakeReply{closed: true})
		state, text = s.change(s.refresh(state), config)
		if text != "" {
			t.Fatal(text)
		}
		s.wantValues(state, testACMEValues{"id": "*1", "renewal_trigger": "2", "fingerprint": "second"})
		s.wantCommands("/certificate/add-acme", "/certificate/acme-renew", "/certificate/acme-renew")
		s.wantNoChanges(state, config)

		// Without the trigger, nothing runs.
		if _, text = s.change(state, testACMEConfig()); text != "" {
			t.Fatal(text)
		}
		s.wantCommands("/certificate/add-acme", "/certificate/acme-renew", "/certificate/acme-renew")
	})
}

func TestSystemCertificateACMELateRenewal(t *testing.T) {
	testACMETransports(t, func(t *testing.T, s *testACMEServer) {
		state := s.create(testACMEConfig("renewal_trigger", "1"))
		s.router.handle("/certificate/acme-renew", func(map[string]string) fakeReply { return fakeReply{} })

		state, text := s.change(state, testACMEConfig("renewal_trigger", "2", "timeouts", "300ms"))
		wantDiagnostic(t, text, "the time is over", "The renewal can still finish", "back to its old value")

		s.set("*1", testACMEIssued("second"))
		config := testACMEConfig("renewal_trigger", "1")
		s.wantValues(s.wantNoChanges(state, config), testACMEValues{"fingerprint": "second"})
	})
}

func TestSystemCertificateACMEFailedRemove(t *testing.T) {
	testACMETransports(t, func(t *testing.T, s *testACMEServer) {
		state := s.create(testACMEConfig())
		s.router.handle("/certificate/remove", func(map[string]string) fakeReply { return fakeReply{trap: "in use"} })

		// Terraform keeps the resource in the state after an error.
		_, text := s.change(state, nil)
		wantDiagnostic(t, text, "ERROR", "Failed to remove the certificate", "in use")
	})
}

func TestSystemCertificateACMEChangedOnRouter(t *testing.T) {
	testACMETransports(t, func(t *testing.T, s *testACMEServer) {
		config := testACMEConfig()
		state := s.create(config)

		// Another ID with the same name and domains is the same certificate for Terraform.
		s.set("*1", MikrotikItem{".id": "*7", "domain-names": "B.example.com, a.example.com"})
		state = s.wantNoChanges(state, config)
		s.wantValues(state, testACMEValues{"id": "*7"})

		s.set("*7", MikrotikItem{".id": "*8", "domain-names": "c.example.com"})
		if _, replace := s.plan(s.refresh(state), config); !replace {
			t.Error("a certificate for another domain is not replaced")
		}

		s.set("*8", MikrotikItem{".id": "*7", "revoked": "2026-12-02 16:50:31"})
		if _, replace := s.plan(s.refresh(state), config); !replace {
			t.Error("a revoked certificate is not replaced")
		}

		s.router.certs = []MikrotikItem{{".id": "*9", "name": "public", "fingerprint": "imported"}}
		if got := s.refresh(state); got != nil {
			t.Errorf("state = %v, want none: the certificate is from another source", got)
		}
		s.router.certs = nil
		if got := s.refresh(state); got != nil {
			t.Errorf("state = %v, want none", got)
		}
		if _, text := s.change(state, nil); !strings.HasPrefix(text, "WARNING") {
			t.Errorf("diagnostics = %q, want a warning", text)
		}
		s.wantCommands("/certificate/add-acme")
	})
}

func TestSystemCertificateACMEImport(t *testing.T) {
	testACMETransports(t, func(t *testing.T, s *testACMEServer) {
		certificate := MikrotikItem{
			".id": "*5", "name": "public", "acme-managed": "true", "domain-names": "A.example.com,b.example.com",
			"directory-url": letsEncryptDirectoryURL,
		}
		maps.Copy(certificate, testACMEIssued("first"))
		s.router.certs = []MikrotikItem{certificate, {".id": "*6", "name": "self-signed", "fingerprint": "x"}}

		for _, id := range []string{"*5", "public"} {
			state, text := s.importState(id)
			if text != "" {
				t.Fatal(text)
			}
			s.wantValues(state, testACMEValues{"id": "*5", "domain_names": "a.example.com,b.example.com", "fingerprint": "first"})
			if _, replace := s.plan(state, testACMEConfig()); replace {
				t.Error("an imported certificate of the default authority is replaced")
			}
		}

		_, text := s.importState("*6")
		wantDiagnostic(t, text, "Not an ACME certificate")
	})
}

func TestSystemCertificateACMEArguments(t *testing.T) {
	s := newTestACMEServer(t, "REST")
	for name, test := range map[string]struct {
		config testACMEValues
		want   string
	}{
		"key without identifier": {testACMEConfig("eab_key_b64", testACMESecret), "eab_kid"},
		"identifier without key": {testACMEConfig("eab_kid", "kid-1"), "eab_key_b64"},
		"version without key":    {testACMEConfig("eab_key_b64_wo_version", "1"), "eab_key_b64"},
		"two domains in one":     {testACMEConfig("domain_names", "a.example.com b.example.com"), "one domain name"},
		"upper case in a domain": {testACMEConfig("domain_names", "Router.example.com"), "lower case"},
		"directory without URL":  {testACMEConfig("directory_url", "letsencrypt"), "directory_url"},
	} {
		t.Run(name, func(t *testing.T) {
			text := s.validate(test.config)
			wantDiagnostic(t, text, "ERROR", test.want)
			if strings.Contains(text, testACMESecret) {
				t.Error("the error shows the key")
			}
		})
	}
}

// Nothing listens on this port of the router. A real certificate needs a public name, which the router in CI lacks.
const testAccACMEUnreachable = `
resource "routeros_system_certificate_acme" "test" {
  name          = "tfacc-acme"
  domain_names  = ["tfacc-acme.example.com"]
  directory_url = "https://127.0.0.1:1/directory"
%s
  timeouts {
    create = "45s"
  }
}
`

func TestAccSystemCertificateACME_unreachable(t *testing.T) {
	notIssued := regexp.MustCompile(`The certificate was not issued|RouterOS did not issue the certificate`)
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			testAccRemoveAfter(t, "/certificate", "tfacc-acme")
			// The log of the test shows what the router really answers.
			showCertificate := func() {
				client, err := testAccActionClient()
				if err != nil {
					t.Fatal(err)
				}
				rows, err := ReadItemsFiltered([]string{"name=tfacc-acme"}, "/certificate", client)
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("the router shows after a failed request: %v", *rows)
				if len(*rows) > 1 {
					t.Errorf("the router has %d certificates, want at most one", len(*rows))
				}
			}

			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy: func(*terraform.State) error {
					client, err := testAccActionClient()
					if err != nil {
						return err
					}
					rows, err := ReadItemsFiltered([]string{"name=tfacc-acme"}, "/certificate", client)
					if err == nil && len(*rows) != 0 {
						err = fmt.Errorf("the failed request is still on the router: %v", *rows)
					}
					return err
				},
				Steps: []resource.TestStep{
					{Config: providerConfig + fmt.Sprintf(testAccACMEUnreachable, ""), ExpectError: notIssued},
					{
						// The second run must not find the rest of the first one in its way.
						PreConfig: showCertificate,
						Config: providerConfig + fmt.Sprintf(testAccACMEUnreachable, `
  eab_kid                = "tfacc-kid"
  eab_key_b64            = "dGZhY2MtaG1hYy1rZXktZm9yLXRoZS1hY21lLXRlc3Q"
  eab_key_b64_wo_version = 1
`),
						ExpectError: notIssued,
					},
				},
			})
		})
	}
}

func TestAccSystemCertificateACME_exists(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/certificate", "routeros_system_certificate"),
				Steps: []resource.TestStep{
					{
						Config: providerConfig + testAccACMESelfSigned,
						Check: func(*terraform.State) error {
							client, err := testAccActionClient()
							if err != nil {
								return err
							}
							rows, err := ReadItemsFiltered([]string{"name=tfacc-acme-taken"}, "/certificate", client)
							if err != nil || len(*rows) != 1 {
								return fmt.Errorf("certificates = %v, %v, want one", rows, err)
							}
							// The certificate is not from the ACME client. The command has to know its argument anyway.
							_, err = runCommand(context.Background(), client.(contextClient), "/certificate/acme-renew",
								MikrotikItem{"numbers": (*rows)[0][".id"]})
							if err == nil {
								return nil
							}
							t.Logf("acme-renew answered: %s", commandCause(err))
							if strings.Contains(commandCause(err), "unknown parameter") || strings.Contains(commandCause(err), "no such command") {
								return fmt.Errorf("the router does not know the command or its argument: %s", commandCause(err))
							}
							return nil
						},
					},
					{
						Config: providerConfig + testAccACMESelfSigned + `
resource "routeros_system_certificate_acme" "test" {
  name         = routeros_system_certificate.test.name
  domain_names = ["tfacc-acme.example.com"]
}
`,
						ExpectError: regexp.MustCompile("The certificate already exists"),
					},
				},
			})
		})
	}
}

const testAccACMESelfSigned = `
resource "routeros_system_certificate" "test" {
  name        = "tfacc-acme-taken"
  common_name = "tfacc-acme-taken"
  key_usage   = ["key-cert-sign", "crl-sign"]
  sign {}
}
`
