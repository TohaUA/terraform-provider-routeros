package routeros

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-routeros/routeros/v3"
	"github.com/go-routeros/routeros/v3/proto"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-log/tflogtest"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// Every Sensitive field in the provider has to be in the redaction set, nested
// blocks included, or its value is logged in clear.
func TestSensitiveNamesCoverEverySensitiveField(t *testing.T) {
	loadSensitiveNames()
	if len(sensitiveNames) == 0 {
		t.Fatal("no sensitive field names were collected")
	}

	var walk func(owner string, s map[string]*schema.Schema)
	walk = func(owner string, s map[string]*schema.Schema) {
		for name, field := range s {
			if field.Sensitive {
				if _, ok := sensitiveNames[SnakeToKebab(name)]; !ok {
					t.Errorf("%s.%s is Sensitive but would be logged in clear", owner, name)
				}
			}
			if elem, ok := field.Elem.(*schema.Resource); ok {
				walk(owner+"."+name, elem.Schema)
			}
		}
	}

	p := Provider()
	for name, r := range p.ResourcesMap {
		walk(name, r.Schema)
	}
	for name, r := range p.DataSourcesMap {
		walk(name, r.Schema)
	}
}

func TestRedactAPIWords(t *testing.T) {
	words := []string{
		"/ppp/secret/add",
		"=name=alice",
		"=password=hunter2",
		"=private-key=abc=def=",   // a value containing '=' is redacted whole
		"=!password=",             // an unset has no value to hide
		"=input.auth-key=k3y",     // a sensitive name inside a nested block
		"=comment=password=nope",  // a sensitive word in a value is not a key
		"?.id=*1",                 // an id query is kept
		"?=password=f1lter",       // ReadItemsFiltered, for a filtered read or an import
		"?secret=qu3ry",           // a query on a property
		"?>preshared-key=gr3ater", // a comparison query
		"?#|",                     // a query operator has no value
	}
	sent := append([]string(nil), words...)

	logged := strings.Join(redactAPIWords(words), " ")

	for _, secret := range []string{"hunter2", "abc=def=", "k3y", "f1lter", "qu3ry", "gr3ater"} {
		if strings.Contains(logged, secret) {
			t.Errorf("the log still carries %q: %s", secret, logged)
		}
	}
	for _, kept := range []string{"/ppp/secret/add", "=name=alice", "=password=***", "=private-key=***",
		"=!password= ", "=input.auth-key=***", "=comment=password=nope", "?.id=*1",
		"?=password=***", "?secret=***", "?>preshared-key=***", "?#|"} {
		if !strings.Contains(logged+" ", kept) {
			t.Errorf("the log lost %q: %s", kept, logged)
		}
	}

	for i := range words {
		if words[i] != sent[i] {
			t.Fatalf("redacting the log changed word %d of the command sent to the router: %q -> %q", i, sent[i], words[i])
		}
	}
}

func TestRedactURL(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"https://r/rest/ppp/secret", "https://r/rest/ppp/secret"},
		{"https://r/rest/ppp/secret?name=alice&password=hunter2", "https://r/rest/ppp/secret?name=alice&password=***"},
		{"https://r/rest/ppp/secret?password=hun%20ter2&name=alice", "https://r/rest/ppp/secret?password=***&name=alice"},
		{"https://r/rest/ppp/secret?pass%77ord=hunter2", "https://r/rest/ppp/secret?pass%77ord=***"},
		// Escaped query values keep '&', '#', '+', '%', and spaces within a single parameter.
		{"https://r/rest/ppp/secret?password=hun%26ter2&name=alice", "https://r/rest/ppp/secret?password=***&name=alice"},
		{"https://r/rest/ppp/secret?password=web%232&name=alice", "https://r/rest/ppp/secret?password=***&name=alice"},
		{"https://r/rest/ppp/secret?password=a%2Bb&name=alice", "https://r/rest/ppp/secret?password=***&name=alice"},
		{"https://r/rest/ppp/secret?password=100%25&name=alice", "https://r/rest/ppp/secret?password=***&name=alice"},
		{"https://r/rest/ppp/secret?password=a%20b&name=alice", "https://r/rest/ppp/secret?password=***&name=alice"},
		{"https://r/rest/routing/bgp/connection?input.auth-key=k3y", "https://r/rest/routing/bgp/connection?input.auth-key=***"},
		{"https://r/rest/ppp/secret?password=&comment=password", "https://r/rest/ppp/secret?password=&comment=password"},
		{"https://r/rest/interface/vlan?.id=%2A39", "https://r/rest/interface/vlan?.id=%2A39"},
		{"https://r/rest/interface/vlan?.id=*39", "https://r/rest/interface/vlan?.id=*39"},
	} {
		if got := redactURL(tc.raw); got != tc.want {
			t.Errorf("redactURL(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

// A filtered read or an import puts its filter in the REST query string. The
// router has to receive it as it is, but neither the debug log nor the error
// returned for a failed request may carry a sensitive value from it.
func TestRESTRequestKeepsASensitiveQueryOutOfLogsAndErrors(t *testing.T) {
	tests := []struct {
		name         string
		password     string
		wantRawQuery string
		forbidden    []string
	}{
		{
			name:         "plain password",
			password:     "hunter2",
			wantRawQuery: "name=alice&password=hunter2",
			forbidden:    []string{"hunter2"},
		},
		{
			name:         "password with URL metacharacters",
			password:     "hun&ter#2+100% pass",
			wantRawQuery: "name=alice&password=hun%26ter%232%2B100%25%20pass",
			forbidden:    []string{"hun&ter#2+100% pass", "hun%26ter", "hunter"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var gotQuery, gotPassword string
			var gotParams int
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotQuery = r.URL.RawQuery
				gotPassword = r.URL.Query().Get("password")
				gotParams = len(r.URL.Query())
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":400,"message":"Bad Request","detail":"no such item"}`))
			}))
			defer srv.Close()

			var logs bytes.Buffer
			c := &RestClient{
				ctx:       tflogtest.RootLogger(context.Background(), &logs),
				HostURL:   srv.URL,
				Transport: TransportREST,
				Client:    srv.Client(),
			}

			var res []MikrotikItem
			err := c.SendRequest(crudRead, &URL{Path: "/ppp/secret", Query: []string{"name=alice", "password=" + tc.password}}, nil, &res)

			if gotQuery != tc.wantRawQuery {
				t.Fatalf("the router got the query %q, want %q; redacting the log must not change the request", gotQuery, tc.wantRawQuery)
			}
			if gotPassword != tc.password || gotParams != 2 {
				t.Fatalf("decoded password = %q (params=%d), want %q (params=2)", gotPassword, gotParams, tc.password)
			}
			if err == nil {
				t.Fatal("want the error for the 400 response")
			}
			for _, secret := range tc.forbidden {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("the returned error carries secret %q: %v", secret, err)
				}
				if strings.Contains(logs.String(), secret) {
					t.Errorf("the debug log carries secret %q:\n%s", secret, logs.String())
				}
			}
			if !strings.Contains(err.Error(), "password=***") {
				t.Errorf("the returned error lost the redacted query: %v", err)
			}
		})
	}
}

// A filtered read or an import sends its filter as "?=name=value" query words.
// The router has to receive them as they are, but the debug log must not carry a
// sensitive value from them.
func TestAPIRequestKeepsSensitiveQueryWordsOutOfLogs(t *testing.T) {
	f := &fakeDialer{}
	pool := newAPIPool(f.dial, time.Second, 1)
	s, err := pool.acquire()
	if err != nil {
		t.Fatal(err)
	}
	pool.release(s, true)

	sent := make(chan []byte, 1)
	go func() {
		peer := f.peer(0)
		buf := make([]byte, 4096)
		n, err := peer.Read(buf)
		if err != nil {
			sent <- nil
			return
		}
		sent <- buf[:n]
		w := proto.NewWriter(peer)
		w.BeginSentence()
		w.WriteWord("!done")
		_ = w.EndSentence()
	}()

	var logs bytes.Buffer
	c := &ApiClient{ctx: tflogtest.RootLogger(context.Background(), &logs), Transport: TransportAPI, pool: pool}

	var res []MikrotikItem
	if err := c.SendRequest(crudRead, &URL{Path: "/ppp/secret", Query: []string{"?=name=alice", "?=password=hunter2"}}, nil, &res); err != nil {
		t.Fatal(err)
	}

	if raw := <-sent; !bytes.Contains(raw, []byte("?=password=hunter2")) {
		t.Fatalf("the router did not get the query word as it was built; got %q", raw)
	}
	if strings.Contains(logs.String(), "hunter2") {
		t.Errorf("the debug log carries the password:\n%s", logs.String())
	}
	if !strings.Contains(logs.String(), "?=password=***") {
		t.Errorf("the debug log lost the redacted query word:\n%s", logs.String())
	}
}

func TestRedactReply(t *testing.T) {
	reply := &routeros.Reply{
		Re: []*proto.Sentence{{
			Word: "!re",
			List: []proto.Pair{{Key: ".id", Value: "*1"}, {Key: "name", Value: "alice"}, {Key: "password", Value: "hunter2"}},
			Map:  map[string]string{".id": "*1", "name": "alice", "password": "hunter2"},
		}},
		Done: &proto.Sentence{Word: "!done"},
	}

	logged := redactReply(reply)

	if strings.Contains(logged, "hunter2") {
		t.Errorf("the logged reply still carries the password: %s", logged)
	}
	if !strings.Contains(logged, "alice") || !strings.Contains(logged, "!done") {
		t.Errorf("the logged reply lost non-sensitive content: %s", logged)
	}
	if reply.Re[0].List[2].Value != "hunter2" || reply.Re[0].Map["password"] != "hunter2" {
		t.Fatal("redacting the log changed the reply the provider decodes")
	}
}

func TestRedactJSON(t *testing.T) {
	body := []byte(`[{".id":"*1","name":"alice","password":"hun\"ter2","private-key":"abc",` +
		`"comment":"the password is not here","!password":"","input.auth-key":"k3y"}]`)
	original := string(body)

	logged := redactJSON(body)

	for _, secret := range []string{`hun\"ter2`, `"abc"`, `k3y`} {
		if strings.Contains(logged, secret) {
			t.Errorf("the log still carries %s: %s", secret, logged)
		}
	}
	for _, kept := range []string{`"name":"alice"`, `"password":"***"`, `"private-key":"***"`,
		`"comment":"the password is not here"`, `"!password":""`, `"input.auth-key":"***"`} {
		if !strings.Contains(logged, kept) {
			t.Errorf("the log lost %s: %s", kept, logged)
		}
	}
	if string(body) != original {
		t.Fatal("redacting the log changed the body that is decoded")
	}
}

// announcedAttribute finds an attribute in the schema that Terraform gets.
func announcedAttribute(block *tfprotov6.SchemaBlock, name string) *tfprotov6.SchemaAttribute {
	for _, attribute := range block.Attributes {
		if attribute.Name == name {
			return attribute
		}
	}
	return nil
}

// Attributes that carry a secret. Each must stay Sensitive, or its value shows
// in plan output and is logged in clear (the redaction set is built from the
// Sensitive flags). A path names a nested attribute as "block.attribute".
func TestSensitiveSecretsInventory(t *testing.T) {
	p := Provider()
	served := testProviderSchema(t, testMuxServer(t, p))

	for _, tc := range []struct {
		dataSource bool
		name, path string
	}{
		{false, "routeros_wifi_security", "passphrase"},
		{false, "routeros_wifi_security", "eap_password"},
		{false, "routeros_wifi_access_list", "passphrase"},
		{false, "routeros_capsman_access_list", "private_passphrase"},
		{false, "routeros_interface_wireguard_peer", "private_key"},
		{false, "routeros_system_certificate", "import.key_file_content"},
		{false, "routeros_interface_l2tp_server", "ipsec_secret"},
		{false, "routeros_interface_lte", "pin"},
		{false, "routeros_interface_ethernet", "loid_password"},
		{false, "routeros_interface_ethernet", "ploam_password"},
		{false, "routeros_interface_ethernet", "registration_id"},
		{false, "routeros_interface_ethernet_pon", "loid_password"},
		{false, "routeros_interface_ethernet_pon", "ploam_password"},
		{false, "routeros_interface_ethernet_pon", "registration_id"},
		{false, "routeros_interface_lte_apn", "password"},
		{false, "routeros_user_manager_user", "password"},
		{false, "routeros_user_manager_user", "otp_secret"},
		{false, "routeros_user_manager_advanced", "paypal_password"},
		{false, "routeros_user_manager_advanced", "web_private_password"},
		{false, "routeros_interface_wireless_access_list", "private_pre_shared_key"},
		{false, "routeros_interface_wireless_access_list", "private_key"},
		{false, "routeros_interface_wireless_access_list", "management_protection_key"},
		{false, "routeros_interface_wireless_security_profiles", "mschapv2_password"},
		{false, "routeros_system_ntp_server", "auth_key"},
		{false, "routeros_file", "contents"},
		{false, "routeros_zerotier", "identity"},
		{true, "routeros_files", "files.contents"},
		{true, "routeros_wifi_easy_connect", "qr_code"},
	} {
		t.Run(tc.name+"."+tc.path, func(t *testing.T) {
			res := p.ResourcesMap[tc.name]
			if tc.dataSource {
				res = p.DataSourcesMap[tc.name]
			}
			if res == nil {
				t.Fatalf("%s is not registered", tc.name)
			}

			parts := strings.Split(tc.path, ".")
			s := res.Schema
			for _, block := range parts[:len(parts)-1] {
				field, ok := s[block]
				if !ok {
					t.Fatalf("%s has no block %q", tc.name, block)
				}
				elem, ok := field.Elem.(*schema.Resource)
				if !ok {
					t.Fatalf("%s.%s is not a nested block", tc.name, block)
				}
				s = elem.Schema
			}

			field, ok := s[parts[len(parts)-1]]
			if !ok {
				t.Fatalf("%s has no attribute %q", tc.name, tc.path)
			}
			if !field.Sensitive {
				t.Errorf("%s.%s carries a secret but is not Sensitive", tc.name, tc.path)
			}

			// Terraform core decides what is hidden, from the core schema. A
			// Computed-only list becomes one attribute there and takes only
			// its own Sensitive flag, so a nested flag alone has no effect.
			announced := served.ResourceSchemas
			if tc.dataSource {
				announced = served.DataSourceSchemas
			}
			core := announced[tc.name].Block
			for _, block := range parts[:len(parts)-1] {
				if attr := announcedAttribute(core, block); attr != nil {
					if !attr.Sensitive {
						t.Errorf("%s.%s is one attribute in the core schema and is not Sensitive, so %s shows in plan output",
							tc.name, block, tc.path)
					}
					return
				}
				i := slices.IndexFunc(core.BlockTypes, func(b *tfprotov6.SchemaNestedBlock) bool { return b.TypeName == block })
				if i < 0 {
					t.Fatalf("%s has no core block %q", tc.name, block)
				}
				core = core.BlockTypes[i].Block
			}
			if attr := announcedAttribute(core, parts[len(parts)-1]); attr == nil || !attr.Sensitive {
				t.Errorf("%s.%s is not Sensitive in the core schema", tc.name, tc.path)
			}
		})
	}
}

// A file's contents can be a private key (the certificate import uploads the
// PEM key through /file), so neither transport may log it.
func TestRedactFileContentsOnBothTransports(t *testing.T) {
	if !isSensitiveName("contents") {
		t.Fatal(`"contents" is not in the redaction set`)
	}

	const secret = "PEMMARKER"

	if logged := redactJSON([]byte(`{"name":"abc","contents":"` + secret + `"}`)); strings.Contains(logged, secret) {
		t.Errorf("the REST log carries the file contents: %s", logged)
	}
	for _, end := range []string{"", `\n`, `\`} {
		cut := `[{"name":"abc","contents":"` + secret + end
		if logged := redactJSON([]byte(cut)); logged != `[{"name":"abc","contents":"***"` {
			t.Errorf("the REST log of a reply that was cut off: %s", logged)
		}
	}

	words := []string{"/file/add", "=name=abc", "=contents=" + secret}
	if logged := strings.Join(redactAPIWords(words), " "); strings.Contains(logged, secret) {
		t.Errorf("the API log carries the file contents: %s", logged)
	}
}

// logRequests makes a client write its debug log to the buffer.
func logRequests(t *testing.T, client Client) *bytes.Buffer {
	t.Helper()
	logs := &bytes.Buffer{}
	ctx := tflogtest.RootLogger(context.Background(), logs)
	switch c := client.(type) {
	case *RestClient:
		c.ctx = ctx
	case *ApiClient:
		c.ctx = ctx
	default:
		t.Fatalf("unknown client %T", client)
	}
	return logs
}

// The router can repeat an argument in an error.
func TestFailedRequestKeepsSensitiveValuesOutOfLogsAndErrors(t *testing.T) {
	for _, transport := range testNames {
		for _, password := range []string{"hunter2", `hun"ter<2`, "pq", "abc=="} {
			t.Run(transport+"/"+password, func(t *testing.T) {
				router := &unsetRouter{hook: func(_ string, args map[string]string) (string, bool) {
					return "failure: user alice has a bad password (" + args["password"] + ")", true
				}}
				client := router.client(t, transport)
				logs := logRequests(t, client)

				err := client.SendRequest(crudCreate, &URL{Path: "/ppp/secret"}, MikrotikItem{"name": "alice", "password": password}, &MikrotikItem{})
				if err == nil || !strings.Contains(err.Error(), "user alice has a bad password (***)") {
					t.Errorf("error = %v", err)
				}
				if logs.Len() == 0 {
					t.Fatal("nothing was logged")
				}
				for _, secret := range []string{password, "hun"} {
					if strings.Contains(logs.String(), secret) {
						t.Errorf("the log has %q: %s", secret, logs)
					}
				}
			})
		}
	}
}
