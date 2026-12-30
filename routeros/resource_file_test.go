package routeros

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"math/big"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-log/tflogtest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const testFile = "routeros_file.test"

// testFileValues are the attributes of a file that are not null.
type testFileValues map[string]any

// testFileServer runs the steps of Terraform for routeros_file against a fake router.
type testFileServer struct {
	tfprotov6.ProviderServer
	t          *testing.T
	router     *fakeRouter
	schema     *tfprotov6.Schema
	logs       bytes.Buffer
	seen       bytes.Buffer // everything the provider returned: plans, states, private data and diagnostics
	private    []byte
	planned    testFileValues // the last plan
	replaced   bool           // whether the last plan replaces the file
	namedByID  bool           // the ID of a file contains its name, as on the disk in upstream issue 812
	noIDInAdd  bool
	loseReply  bool   // the connection ends after a write, without a reply
	writeError string // the router rejects a write with this text and the contents
}

func newTestFileServer(t *testing.T, transport string) *testFileServer {
	t.Helper()
	testClearProviderEnv(t)

	s := &testFileServer{t: t, router: newFakeRouter(t)}
	s.router.handle("/file/add", func(args map[string]string) fakeReply { return s.write(nil, args, false) })
	s.router.handle("/file", func(args map[string]string) fakeReply { return s.write(nil, args, true) }) // REST: PUT
	s.router.handle("/file/set", func(args map[string]string) fakeReply { return s.write(s.file(args[".id"]), args, false) })
	s.router.handle("/file/remove", func(args map[string]string) fakeReply {
		s.router.mu.Lock()
		defer s.router.mu.Unlock()
		s.router.files = slices.DeleteFunc(s.router.files, func(file MikrotikItem) bool { return file[".id"] == args[".id"] })
		return fakeReply{}
	})

	s.ProviderServer = testMuxServer(t, NewProvider())
	providerSchema := testProviderSchema(t, s)
	s.schema = providerSchema.ResourceSchemas["routeros_file"]

	value := testProviderConfigValue(t, providerSchema.Provider, map[string]any{
		"hosturl": s.router.hostURL(t, transport), "username": "admin", "password": "secret",
	})
	config, err := tfprotov6.NewDynamicValue(value.Type(), value)
	if err != nil {
		t.Fatal(err)
	}
	// The client keeps this context for its log.
	resp, err := s.ConfigureProvider(s.context(), &tfprotov6.ConfigureProviderRequest{Config: &config})
	if err != nil || testHasErrorDiagnostic(resp.Diagnostics) {
		t.Fatalf("ConfigureProvider() = %v, %v", resp, err)
	}

	return s
}

func (s *testFileServer) context() context.Context {
	return tflogtest.RootLogger(context.Background(), &s.logs)
}

func (s *testFileServer) file(id string) MikrotikItem {
	s.router.mu.Lock()
	defer s.router.mu.Unlock()
	for _, file := range s.router.files {
		if file[".id"] == id {
			return file
		}
	}

	return nil
}

// write creates the file if it is nil. The time of the file tells how often the router wrote it.
func (s *testFileServer) write(file MikrotikItem, args map[string]string, returnFile bool) fakeReply {
	s.router.mu.Lock()
	defer s.router.mu.Unlock()

	if s.writeError != "" {
		return fakeReply{trap: s.writeError + args["contents"]}
	}
	if file == nil {
		file = MikrotikItem{".id": fmt.Sprintf("*%d", len(s.router.commands)), "type": "file", "contents": "", "last-modified": "0"}
		s.router.files = append(s.router.files, file)
	}
	for _, name := range []string{"name", "contents"} {
		if value, ok := args[name]; ok {
			file[name] = value
		}
	}
	file["size"] = strconv.Itoa(len(file["contents"]))
	times, _ := strconv.Atoi(file["last-modified"])
	file["last-modified"] = strconv.Itoa(times + 1)
	if s.namedByID {
		file[".id"] = fmt.Sprintf("*/1000FE21%02X%X", len(file["name"]), file["name"])
	}

	switch {
	case s.loseReply:
		return fakeReply{closed: true}
	case returnFile:
		return fakeReply{rows: []MikrotikItem{maps.Clone(file)}}
	case s.noIDInAdd:
		return fakeReply{}
	default:
		return fakeReply{rows: []MikrotikItem{{"ret": file[".id"]}}}
	}
}

func (s *testFileServer) encode(values testFileValues) *tfprotov6.DynamicValue {
	s.t.Helper()

	value := tftypes.NewValue(s.schema.ValueType(), nil)
	if values != nil {
		value = testProviderConfigValue(s.t, s.schema, values)
	}
	encoded, err := tfprotov6.NewDynamicValue(value.Type(), value)
	if err != nil {
		s.t.Fatal(err)
	}

	return &encoded
}

func (s *testFileServer) decode(encoded *tfprotov6.DynamicValue) testFileValues {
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
	values := testFileValues{}
	for name, attr := range attrs {
		switch {
		case attr.IsNull():
		case !attr.IsKnown():
			values[name] = tftypes.UnknownValue
		case attr.Type().Is(tftypes.String):
			var text string
			err = attr.As(&text)
			values[name] = text
		default:
			var number big.Float
			err = attr.As(&number)
			integer, _ := number.Int64()
			values[name] = int(integer)
		}
		if err != nil {
			s.t.Fatal(err)
		}
	}

	return values
}

func (s *testFileServer) diagnostics(diags []*tfprotov6.Diagnostic) string {
	text := testDiagnosticText(diags)
	s.seen.WriteString(text)
	return text
}

func (s *testFileServer) validate(config testFileValues) string {
	s.t.Helper()

	resp, err := s.ValidateResourceConfig(s.context(), &tfprotov6.ValidateResourceConfigRequest{
		TypeName: "routeros_file", Config: s.encode(config),
		ClientCapabilities: &tfprotov6.ValidateResourceConfigClientCapabilities{WriteOnlyAttributesAllowed: true},
	})
	if err != nil {
		s.t.Fatal(err)
	}

	return s.diagnostics(resp.Diagnostics)
}

func (s *testFileServer) refresh(state testFileValues) testFileValues {
	s.t.Helper()

	resp, err := s.ReadResource(s.context(), &tfprotov6.ReadResourceRequest{
		TypeName: "routeros_file", CurrentState: s.encode(state), Private: s.private,
	})
	if err != nil {
		s.t.Fatal(err)
	}
	if text := s.diagnostics(resp.Diagnostics); text != "" {
		s.t.Fatalf("ReadResource() returned diagnostics: %s", text)
	}

	return s.decode(resp.NewState)
}

func (s *testFileServer) importFile(id string) testFileValues {
	s.t.Helper()

	resp, err := s.ImportResourceState(s.context(), &tfprotov6.ImportResourceStateRequest{TypeName: "routeros_file", ID: id})
	if err != nil {
		s.t.Fatal(err)
	}
	if text := s.diagnostics(resp.Diagnostics); text != "" {
		s.t.Fatalf("ImportResourceState() returned diagnostics: %s", text)
	}
	s.private = resp.ImportedResources[0].Private

	return s.refresh(s.decode(resp.ImportedResources[0].State))
}

// plan returns the planned state. Like Terraform, it proposes the configuration with the computed values of the state.
func (s *testFileServer) plan(state, config testFileValues) testFileValues {
	s.t.Helper()

	proposed := maps.Clone(config)
	for _, attr := range s.schema.Block.Attributes {
		if value, ok := state[attr.Name]; ok && attr.Computed {
			proposed[attr.Name] = value
		}
	}
	resp, err := s.PlanResourceChange(s.context(), &tfprotov6.PlanResourceChangeRequest{
		TypeName: "routeros_file", PriorState: s.encode(state), ProposedNewState: s.encode(proposed), Config: s.encode(config),
		PriorPrivate: s.private,
	})
	if err != nil {
		s.t.Fatal(err)
	}
	if text := s.diagnostics(resp.Diagnostics); text != "" {
		s.t.Fatalf("PlanResourceChange() returned diagnostics: %s", text)
	}
	s.seen.Write(resp.PlannedPrivate)

	s.private, s.replaced = resp.PlannedPrivate, state != nil && len(resp.RequiresReplace) > 0
	s.planned = s.decode(resp.PlannedState)

	return s.planned
}

// change applies a planned state and returns the new state with the text of the diagnostics.
func (s *testFileServer) change(state, planned, config testFileValues) (testFileValues, string) {
	s.t.Helper()

	resp, err := s.ApplyResourceChange(s.context(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName: "routeros_file", PriorState: s.encode(state), PlannedState: s.encode(planned), Config: s.encode(config),
		PlannedPrivate: s.private,
	})
	if err != nil {
		s.t.Fatal(err)
	}
	s.seen.Write(resp.Private)
	s.private = resp.Private

	return s.decode(resp.NewState), s.diagnostics(resp.Diagnostics)
}

// tryApply runs a whole `terraform apply`: refresh, validate, plan and the change, or both changes of a replacement.
func (s *testFileServer) tryApply(state, config testFileValues) (testFileValues, string) {
	s.t.Helper()

	if state != nil {
		state = s.refresh(state)
	}
	if text := s.validate(config); text != "" {
		return state, text
	}

	planned := s.plan(state, config)
	if s.replaced {
		if _, text := s.change(state, nil, nil); text != "" {
			return state, text
		}
		state, s.private = nil, nil
		planned = s.plan(nil, config)
		s.replaced = true
	}

	return s.change(state, planned, config)
}

func (s *testFileServer) apply(state, config testFileValues) testFileValues {
	s.t.Helper()

	state, text := s.tryApply(state, config)
	if text != "" {
		s.t.Fatalf("the apply returned diagnostics: %s", text)
	}

	return state
}

// wantNoChanges checks that a refresh and a plan find nothing to do.
func (s *testFileServer) wantNoChanges(state, config testFileValues) {
	s.t.Helper()

	refreshed := s.refresh(state)
	s.wantSame("the refreshed state", refreshed, state)
	s.wantSame("the plan", s.plan(refreshed, config), refreshed)
}

func (s *testFileServer) wantSame(what string, got, want testFileValues) {
	s.t.Helper()

	if !maps.Equal(got, want) {
		s.t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func (s *testFileServer) wantState(state testFileValues, want testFileValues) {
	s.t.Helper()

	for name, value := range want {
		if state[name] != value {
			s.t.Errorf("%s = %v, want %v", name, state[name], value)
		}
	}
}

func (s *testFileServer) wantOnRouter(name, contents string) {
	s.t.Helper()

	s.router.mu.Lock()
	defer s.router.mu.Unlock()
	if len(s.router.files) != 1 || s.router.files[0]["name"] != name || s.router.files[0]["contents"] != contents {
		s.t.Errorf("files on the router = %v, want only %s with %q", s.router.files, name, contents)
	}
}

// wantCommands checks what the router was told to do, and forgets it.
func (s *testFileServer) wantCommands(want ...string) {
	s.t.Helper()

	if got := s.router.paths(); !slices.Equal(got, want) {
		s.t.Errorf("commands = %v, want %v", got, want)
	}
	s.router.mu.Lock()
	defer s.router.mu.Unlock()
	s.router.commands = nil
}

func (s *testFileServer) wantHidden(secrets ...string) {
	s.t.Helper()

	if s.logs.Len() == 0 || s.seen.Len() == 0 {
		s.t.Fatal("nothing was recorded")
	}
	for _, secret := range secrets {
		if strings.Contains(s.logs.String(), secret) {
			s.t.Errorf("the log contains %q", secret)
		}
		if strings.Contains(s.seen.String(), secret) {
			s.t.Errorf("a plan, a state, private data or a diagnostic contains %q", secret)
		}
	}
}

// readsContents tells whether the router returned the contents of a file. The log has the reply with the value redacted.
func (s *testFileServer) readsContents() bool {
	return regexp.MustCompile(`contents[^a-z]+\*\*\*`).MatchString(s.logs.String())
}

func testFileWo(contents string, version int) testFileValues {
	return testFileValues{"name": "token.txt", "contents_wo": contents, "contents_wo_version": version}
}

func testFileTransports(t *testing.T, test func(t *testing.T, s *testFileServer)) {
	t.Helper()
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) { test(t, newTestFileServer(t, transport)) })
	}
}

func TestFileContentsWo(t *testing.T) {
	testFileTransports(t, func(t *testing.T, s *testFileServer) {
		config := testFileWo("s3cret-one", 1)
		state := s.apply(nil, config)
		s.wantOnRouter("token.txt", "s3cret-one")
		s.wantCommands("/file/add")
		s.wantState(state, testFileValues{
			"name": "token.txt", "contents": nil, "contents_wo": nil, "contents_wo_version": 1, "size": 10, "last_modified": "1",
		})
		s.wantNoChanges(state, config)

		// Terraform cannot see a new value without a new version.
		s.wantNoChanges(state, testFileWo("s3cret-two", 1))
		s.wantCommands()

		id := state["id"]
		state = s.apply(state, testFileWo("s3cret-number-two", 2))
		if s.replaced {
			t.Error("a new version replaces the file, want an update in place")
		}
		s.wantState(s.planned, testFileValues{"id": id, "size": tftypes.UnknownValue, "last_modified": tftypes.UnknownValue})
		if sent := s.router.sent(); len(sent) != 1 || len(sent[0].args) != 2 {
			t.Errorf("sent %v, want one command with only the ID and the contents", sent)
		}
		s.wantCommands("/file/set")
		s.wantOnRouter("token.txt", "s3cret-number-two")
		s.wantState(state, testFileValues{
			"id": id, "contents": nil, "contents_wo": nil, "contents_wo_version": 2, "size": 17, "last_modified": "2",
		})
		s.wantNoChanges(state, testFileWo("s3cret-number-two", 2))

		// A rename does not send the contents again.
		config = testFileValues{"name": "renamed.txt", "contents_wo": "s3cret-three", "contents_wo_version": 2}
		state = s.apply(state, config)
		s.wantCommands("/file/set")
		s.wantOnRouter("renamed.txt", "s3cret-number-two")
		s.wantState(state, testFileValues{"id": id, "name": "renamed.txt", "contents": nil})
		s.wantNoChanges(state, config)

		if _, text := s.change(state, nil, nil); text != "" {
			t.Errorf("the destroy returned diagnostics: %s", text)
		}
		s.wantCommands("/file/remove")
		if s.readsContents() {
			t.Error("the provider read the contents of the file")
		}
		s.wantHidden("s3cret")
	})
}

// Without its arguments the resource declares a file without contents, so the secret must not stay on the router. A later
// refresh would also read it into state.
func TestFileContentsWoRemoved(t *testing.T) {
	testFileTransports(t, func(t *testing.T, s *testFileServer) {
		state := s.apply(nil, testFileWo("s3cret", 1))
		config := testFileValues{"name": "token.txt"}
		state = s.apply(state, config)
		s.wantCommands("/file/add", "/file/set")
		s.wantOnRouter("token.txt", "")
		s.wantState(state, testFileValues{"size": 0})
		s.wantNoChanges(state, config)
		s.wantHidden("s3cret")
	})
}

func TestFileContentsWoReplacedByContents(t *testing.T) {
	testFileTransports(t, func(t *testing.T, s *testFileServer) {
		state := s.apply(nil, testFileWo("s3cret", 1))
		config := testFileValues{"name": "token.txt", "contents": "not a secret"}
		state = s.apply(state, config)
		s.wantOnRouter("token.txt", "not a secret")
		s.wantState(state, testFileValues{"contents": "not a secret"})
		s.wantNoChanges(state, config)

		// Read compares the contents again.
		s.router.files[0]["contents"] = "changed on the router"
		s.wantState(s.refresh(state), testFileValues{"contents": "changed on the router"})
		s.wantHidden("s3cret")
	})
}

func TestFileImport(t *testing.T) {
	const onRouter = "s3cret-on-router"

	for _, id := range []string{"*7", "name=token.txt", "token.txt"} {
		t.Run(id, func(t *testing.T) {
			testFileTransports(t, func(t *testing.T, s *testFileServer) {
				s.router.files = []MikrotikItem{{
					".id": "*7", "name": "token.txt", "type": "file", "contents": onRouter, "size": "16", "last-modified": "1",
				}}
				imported := s.importFile(id)
				s.wantState(imported, testFileValues{"id": "*7", "name": "token.txt", "contents": nil, "size": 16, "last_modified": "1"})
				s.wantNoChanges(imported, testFileValues{"name": "token.txt"})
				s.wantCommands()
				if s.readsContents() {
					t.Error("the provider read the contents of the file")
				}

				state := s.apply(imported, testFileWo("s3cret-new", 1))
				if s.replaced {
					t.Error("contents_wo replaces an imported file, want an update in place")
				}
				s.wantCommands("/file/set")
				s.wantOnRouter("token.txt", "s3cret-new")
				s.wantState(state, testFileValues{"id": "*7", "contents": nil, "contents_wo_version": 1})
				s.wantNoChanges(state, testFileWo("s3cret-new", 1))
				s.wantHidden("s3cret")
			})
		})
	}
}

// null contents mean that the file can hold a secret, "" that it holds none. A new name does not change that.
func TestFileRenameKeepsWhatContentsMean(t *testing.T) {
	testFileTransports(t, func(t *testing.T, s *testFileServer) {
		state := s.apply(nil, testFileValues{"name": "empty"})
		state = s.apply(state, testFileValues{"name": "renamed"})
		s.wantState(state, testFileValues{"name": "renamed", "contents": ""})
		s.wantNoChanges(state, testFileValues{"name": "renamed"})
	})
	testFileTransports(t, func(t *testing.T, s *testFileServer) {
		s.router.files = []MikrotikItem{{
			".id": "*7", "name": "token.txt", "type": "file", "contents": "s3cret-on-router", "size": "16", "last-modified": "1",
		}}
		state := s.apply(s.importFile("*7"), testFileValues{"name": "renamed"})
		s.wantCommands("/file/set")
		s.wantOnRouter("renamed", "s3cret-on-router")
		s.wantState(state, testFileValues{"name": "renamed", "contents": nil})
		s.wantNoChanges(state, testFileValues{"name": "renamed"})
		s.wantHidden("s3cret")
	})
}

// The import cannot know that the configuration uses `contents`, so the next apply saves it, without a replacement.
func TestFileImportWithContents(t *testing.T) {
	for _, contents := range []string{"This is a test", ""} {
		t.Run(contents, func(t *testing.T) {
			testFileTransports(t, func(t *testing.T, s *testFileServer) {
				s.router.files = []MikrotikItem{{
					".id": "*7", "name": "test", "type": "file", "contents": "This is a test", "size": "14", "last-modified": "1",
				}}
				config := testFileValues{"name": "test", "contents": contents}
				state := s.apply(s.importFile("*7"), config)
				if s.replaced {
					t.Error("contents replaces an imported file, want an update in place")
				}
				s.wantCommands("/file/set")
				s.wantOnRouter("test", contents)
				s.wantState(state, testFileValues{"id": "*7", "contents": contents, "size": len(contents)})
				s.wantNoChanges(state, config)

				// From here on it behaves like a file that Terraform created.
				s.apply(state, testFileValues{"name": "test", "contents": "changed"})
				if !s.replaced {
					t.Error("a change of contents does not replace the file")
				}
			})
		})
	}
}

// `contents` behaves as it did before `contents_wo`.
func TestFileContents(t *testing.T) {
	testFileTransports(t, func(t *testing.T, s *testFileServer) {
		config := testFileValues{"name": "test", "contents": "one"}
		state := s.apply(nil, config)
		s.wantState(state, testFileValues{"contents": "one", "contents_wo_version": nil, "size": 3})
		s.wantNoChanges(state, config)
		s.wantHiddenInLog("one")
		if !s.readsContents() {
			t.Error("the log has no reply with contents")
		}

		// A change on the router is a plan difference.
		s.router.files[0]["contents"] = "other"
		if drifted := s.refresh(state); drifted["contents"] != "other" {
			t.Errorf("contents = %v after a change on the router", drifted["contents"])
		}

		for _, contents := range []any{"two", nil, "three"} {
			config = testFileValues{"name": "test", "contents": contents}
			state = s.apply(state, config)
			if !s.replaced {
				t.Errorf("contents = %v does not replace the file", contents)
			}
			s.wantNoChanges(state, config)
		}

		s.router.commands = nil
		config = testFileValues{"name": "renamed", "contents": "three"}
		state = s.apply(state, config)
		if s.replaced {
			t.Error("a new name replaces the file, want an update in place")
		}
		s.wantCommands("/file/set")
		s.wantOnRouter("renamed", "three")
		s.wantNoChanges(state, config)
	})
}

func (s *testFileServer) wantHiddenInLog(secret string) {
	s.t.Helper()
	if s.logs.Len() == 0 || regexp.MustCompile("contents[^a-z]+"+secret).MatchString(s.logs.String()) {
		s.t.Errorf("the log is empty or contains %q", secret)
	}
}

// State from an older provider version holds the contents.
func TestFileUpgradeToContentsWo(t *testing.T) {
	testFileTransports(t, func(t *testing.T, s *testFileServer) {
		s.router.files = []MikrotikItem{{
			".id": "*7", "name": "token.txt", "type": "file", "contents": "s3cret-old", "size": "10", "last-modified": "1",
		}}
		old := testFileValues{
			"id": "*7", "name": "token.txt", "type": "file", "contents": "s3cret-old", "size": 10, "last_modified": "1",
		}

		// The same configuration has nothing to do after the upgrade.
		s.wantNoChanges(old, testFileValues{"name": "token.txt", "contents": "s3cret-old"})

		state := s.apply(old, testFileWo("s3cret-new", 1))
		if !s.replaced {
			t.Error("a removal of contents does not replace the file")
		}
		s.seen.Reset()
		s.wantOnRouter("token.txt", "s3cret-new")
		s.wantState(state, testFileValues{"contents": nil, "contents_wo_version": 1})
		s.wantNoChanges(state, testFileWo("s3cret-new", 1))
		s.wantHidden("s3cret")

		// ignore_changes can leave both in state. The next refresh removes the contents.
		state["contents"] = "s3cret-old"
		if refreshed := s.refresh(state); refreshed["contents"] != nil && refreshed["contents"] != "" {
			t.Errorf("contents = %v after a refresh", refreshed["contents"])
		}
	})
}

// A file without contents in the configuration has an empty string in state, so Read asks the router for the contents.
func TestFileContentsWoAddedToEmptyFile(t *testing.T) {
	for name, config := range map[string]testFileValues{
		"no contents":    {"name": "token.txt"},
		"empty contents": {"name": "token.txt", "contents": ""},
	} {
		t.Run(name, func(t *testing.T) {
			testFileTransports(t, func(t *testing.T, s *testFileServer) {
				state := s.apply(nil, config)
				s.wantNoChanges(state, config)

				s.router.commands = nil
				state = s.apply(state, testFileWo("s3cret", 1))
				if !s.replaced {
					t.Error("contents_wo is written in place, want a replacement")
				}
				s.wantCommands("/file/remove", "/file/add")
				s.wantOnRouter("token.txt", "s3cret")
				s.wantState(state, testFileValues{"contents": nil, "contents_wo_version": 1})
				s.wantNoChanges(state, testFileWo("s3cret", 1))
				s.wantHidden("s3cret")
			})
		})
	}
}

// The router writes the file, but its reply does not arrive. The next refresh must not read the secret into state.
func TestFileContentsWoLostReply(t *testing.T) {
	applied := func(config testFileValues) func(s *testFileServer) testFileValues {
		return func(s *testFileServer) testFileValues { return s.apply(nil, config) }
	}
	for name, start := range map[string]func(s *testFileServer) testFileValues{
		"new file":       func(*testFileServer) testFileValues { return nil },
		"no contents":    applied(testFileValues{"name": "token.txt"}),
		"empty contents": applied(testFileValues{"name": "token.txt", "contents": ""}),
		"contents":       applied(testFileValues{"name": "token.txt", "contents": "not a secret"}),
		"first version":  applied(testFileWo("s3cret-one", 1)),
		"imported file": func(s *testFileServer) testFileValues {
			s.router.files = []MikrotikItem{{".id": "*7", "name": "token.txt", "type": "file", "contents": "s3cret-old", "size": "10"}}
			return s.importFile("*7")
		},
	} {
		t.Run(name, func(t *testing.T) {
			testFileTransports(t, func(t *testing.T, s *testFileServer) {
				state := start(s)

				s.loseReply = true
				state, text := s.tryApply(state, testFileWo("s3cret-two", 2))
				if text == "" {
					t.Error("the apply returned no error")
				}
				s.wantOnRouter("token.txt", "s3cret-two")

				if state != nil {
					s.wantState(s.refresh(state), testFileValues{"contents": nil, "size": 10})
				}
				s.wantHidden("s3cret")
			})
		})
	}
}

// Terraform rejects an update in place that becomes a replacement when the value is known.
func TestFilePlanWithUnknownValue(t *testing.T) {
	testFileTransports(t, func(t *testing.T, s *testFileServer) {
		unknown := []testFileValues{
			{"name": "token.txt", "contents": tftypes.UnknownValue},
			{"name": "token.txt", "contents_wo": tftypes.UnknownValue, "contents_wo_version": tftypes.UnknownValue},
		}
		for _, tc := range []struct {
			start    testFileValues
			replaced bool
		}{
			{testFileValues{"name": "token.txt"}, true},
			{testFileValues{"name": "token.txt", "contents": "text"}, true},
			{testFileWo("s3cret", 1), false},
		} {
			state := s.apply(nil, tc.start)
			for _, config := range unknown {
				planned := s.plan(state, config)
				if s.replaced != tc.replaced {
					t.Errorf("from %v to %v: replaced = %t, want %t", tc.start, config, s.replaced, tc.replaced)
				}
				s.wantState(planned, testFileValues{"size": tftypes.UnknownValue, "last_modified": tftypes.UnknownValue})
			}
		}
	})
}

func TestFileChangedOnRouter(t *testing.T) {
	testFileTransports(t, func(t *testing.T, s *testFileServer) {
		config := testFileWo("s3cret", 1)
		state := s.apply(nil, config)

		s.router.files[0]["contents"], s.router.files[0]["size"], s.router.files[0]["last-modified"] = "not from s3cret Terraform", "25", "9"
		state = s.refresh(state)
		s.wantState(state, testFileValues{"contents": nil, "size": 25, "last_modified": "9"})
		s.wantNoChanges(state, config)
		s.wantHidden("s3cret")

		s.router.files = nil
		if refreshed := s.refresh(state); refreshed != nil {
			t.Errorf("state = %v after the file was removed on the router, want none", refreshed)
		}
		state, text := s.change(state, nil, nil)
		if state != nil {
			t.Errorf("state = %v after a destroy, want none", state)
		}
		wantDiagnostic(t, text, errorNoLongerExists.Error())
	})
}

// The router can repeat an argument in an error.
func TestFileContentsWoErrors(t *testing.T) {
	testFileTransports(t, func(t *testing.T, s *testFileServer) {
		s.writeError = "no space left for "
		state, text := s.tryApply(nil, testFileWo("s3cret-one", 1))
		if state != nil {
			t.Errorf("state = %v after a failed create, want none", state)
		}
		wantDiagnostic(t, text, "/file/add", "no space left for (sensitive value)")

		s.writeError = ""
		state = s.apply(nil, testFileWo("s3cret-one", 1))
		s.writeError = "no space left for "
		state, text = s.tryApply(state, testFileWo("s3cret-two", 2))
		wantDiagnostic(t, text, "/file/set", "no space left for (sensitive value)")
		s.wantState(state, testFileValues{"contents": nil, "contents_wo_version": 1, "size": 10, "last_modified": "1"})

		// The next apply writes the file.
		s.writeError = ""
		state = s.apply(state, testFileWo("s3cret-two", 2))
		s.wantOnRouter("token.txt", "s3cret-two")
		s.wantState(state, testFileValues{"contents_wo_version": 2})
		s.wantHidden("s3cret")
	})
}

func TestFileContentsWoFindsFileByName(t *testing.T) {
	testFileTransports(t, func(t *testing.T, s *testFileServer) {
		s.noIDInAdd, s.namedByID = true, true
		state := s.apply(nil, testFileValues{"name": "usb1/one", "contents_wo": "s3cret", "contents_wo_version": 1})
		s.wantState(state, testFileValues{"id": "*/1000FE2108757362312F6F6E65"})

		config := testFileValues{"name": "usb1/two", "contents_wo": "s3cret", "contents_wo_version": 1}
		state = s.apply(state, config)
		s.wantState(state, testFileValues{"id": "*/1000FE2108757362312F74776F", "name": "usb1/two"})
		s.wantNoChanges(state, config)
		s.wantHidden("s3cret")
	})
}

// A reply may have more properties than the request names.
func TestFileContentsWoIgnoresUnrequestedContents(t *testing.T) {
	client := newMockRESTClient(t, func(w http.ResponseWriter, r *http.Request) {
		if properties := r.URL.Query().Get(".proplist"); properties == "" || slices.Contains(strings.Split(properties, ","), "contents") {
			t.Errorf(".proplist = %q, want a list without contents", properties)
		}
		_, _ = w.Write([]byte(`[{".id":"*1","name":"token.txt","size":"6","contents":"s3cret"}]`))
	})

	file, err := fileFind(&ItemId{Id, "*1"}, client)
	if err != nil || file["size"] != "6" {
		t.Fatalf("fileFind() = %v, %v", file, err)
	}
	if _, ok := file["contents"]; ok {
		t.Error("fileFind() returned the contents")
	}
}

func TestFileContentsLimit(t *testing.T) {
	s := newTestFileServer(t, "API")

	for _, tc := range []struct {
		name     string
		contents any
		tooLong  bool
	}{
		{"at the limit", strings.Repeat("a", 61439), false},
		{"one byte more", strings.Repeat("a", 61440), true},
		{"30719 characters of 2 bytes and one of 1 byte", strings.Repeat("é", 30719) + "a", false},
		{"30720 characters of 2 bytes", strings.Repeat("é", 30720), true},
		{"not known", tftypes.UnknownValue, false},
	} {
		for _, config := range []testFileValues{
			{"name": "test", "contents": tc.contents},
			{"name": "test", "contents_wo": tc.contents, "contents_wo_version": 1},
		} {
			t.Run(fmt.Sprintf("%s/%d", tc.name, len(config)), func(t *testing.T) {
				text := s.validate(config)
				if !tc.tooLong {
					if text != "" {
						t.Fatalf("diagnostics = %q, want none", text)
					}
					return
				}
				wantDiagnostic(t, text, "61440 bytes long", "at most 61439 bytes")
				if strings.Contains(text, "aaa") || strings.Contains(text, "ééé") {
					t.Error("the error contains the value")
				}
			})
		}
	}
}

// A value that was not known in the plan is checked before anything is sent.
func TestFileContentsLimitAtApply(t *testing.T) {
	testFileTransports(t, func(t *testing.T, s *testFileServer) {
		for _, name := range []string{"contents", "contents_wo"} {
			config := func(value any) testFileValues {
				values := testFileValues{"name": "test", name: value}
				if name == "contents_wo" {
					values["contents_wo_version"] = 1
				}
				return values
			}
			tooLong := config(strings.Repeat("a", 61440))
			planned := s.plan(nil, config(tftypes.UnknownValue))
			if name == "contents" {
				planned["contents"] = tooLong["contents"]
			}
			state, text := s.change(nil, planned, tooLong)
			wantDiagnostic(t, text, name+" is 61440 bytes long", "at most 61439 bytes")
			if state != nil {
				t.Error("there is a state after a failed create")
			}
		}
		s.wantCommands()
		s.wantHidden("aaa")

		longest := strings.Repeat("a", 61439)
		state := s.apply(nil, testFileWo(longest, 1))
		s.wantOnRouter("token.txt", longest)
		s.wantHidden("aaa")

		state, text := s.change(state, s.plan(state, testFileWo("s3cret", 2)), testFileWo(strings.Repeat("a", 61440), 2))
		wantDiagnostic(t, text, "contents_wo is 61440 bytes long")
		s.wantState(state, testFileValues{"contents_wo_version": 1})
		s.wantCommands("/file/add")
	})
}

func TestFileContentsArguments(t *testing.T) {
	s := newTestFileServer(t, "API")

	for _, tc := range []struct {
		name   string
		config testFileValues
		want   string
	}{
		{"both", testFileValues{"name": "test", "contents": "a", "contents_wo": "b", "contents_wo_version": 1}, "conflicts with"},
		{"no version", testFileValues{"name": "test", "contents_wo": "b"}, "must be specified"},
		{"only a version", testFileValues{"name": "test", "contents_wo_version": 1}, "must be specified"},
		{"contents with a version", testFileValues{"name": "test", "contents": "a", "contents_wo_version": 1}, "must be specified"},
		{"version 0", testFileWo("a", 0), "at least (1)"},
		{"an empty file", testFileWo("", 1), ""},
		{"no contents", testFileValues{"name": "test"}, ""},
		{"unknown values", testFileValues{"name": "test", "contents_wo": tftypes.UnknownValue, "contents_wo_version": tftypes.UnknownValue}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := s.validate(tc.config)
			if tc.want == "" && text != "" {
				t.Errorf("diagnostics = %q, want none", text)
			}
			wantDiagnostic(t, text, tc.want)
		})
	}
}

func TestAccFileTest_basic(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/file", "routeros_file"),
				Steps: []resource.TestStep{
					{
						Config: testAccFileConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testFile),
							resource.TestCheckResourceAttr(testFile, "name", "test"),
						),
					},
				},
			})
		})
	}
}

func testAccFileConfig() string {
	return providerConfig + `

	resource "routeros_file" "test" {
		name     = "test"
		contents = "This is a test"
	}  
`
}

// testAccCheckFileOnRouter compares the size and the contents of a file on the router.
func testAccCheckFileOnRouter(name, contents string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		client, err := testAccActionClient()
		if err != nil {
			return err
		}
		file, err := fileFind(&ItemId{Name, name}, client)
		if err != nil {
			return err
		}
		if file == nil || file["size"] != strconv.Itoa(len(contents)) {
			return fmt.Errorf("%s = %v, want a file of %d bytes", name, file, len(contents))
		}
		if contents == "" {
			return nil // the size tells it all
		}
		got, err := testAccReadFile(name)
		if err != nil {
			return err
		}
		if got != contents {
			return fmt.Errorf("the contents of %s differ from the configuration", name)
		}

		return nil
	}
}

// testAccCheckFileHidden looks for the marker of a secret in the whole state.
func testAccCheckFileHidden(s *terraform.State) error {
	return testAccFileHidden(s.RootModule().Resources[testFile].Primary.Attributes)
}

func testAccFileHidden(attributes map[string]string) error {
	for name, value := range attributes {
		if strings.Contains(value, "tfacc-secret") {
			return fmt.Errorf("%s in state contains the secret", name)
		}
	}

	return nil
}

func testAccFileCase(t *testing.T, name string, steps ...resource.TestStep) resource.TestCase {
	return resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testSetTransportEnv(t, name)
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testCheckResourceDestroy("/file", "routeros_file"),
		Steps:                    steps,
	}
}

func testAccFilePlan(action plancheck.ResourceActionType) resource.ConfigPlanChecks {
	return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(testFile, action)}}
}

func testAccFileWoConfig(name, contents string, version int) string {
	return providerConfig + fmt.Sprintf(`
	resource "routeros_file" "test" {
		name                = %q
		contents_wo         = %q
		contents_wo_version = %d
	}
`, name, contents, version)
}

func testAccFileContentsConfig(name, contents string) string {
	return providerConfig + fmt.Sprintf(`
	resource "routeros_file" "test" {
		name     = %q
		contents = %q
	}
`, name, contents)
}

func testAccFileContentsWoSteps() []resource.TestStep {
	const file, renamed = "tfacc-wo.txt", "tfacc-wo-renamed.txt"
	one, two := "tfacc-secret-one\nsecond line\n", "tfacc-secret-two"

	return []resource.TestStep{
		{
			Config: testAccFileWoConfig(file, one, 1),
			Check: resource.ComposeTestCheckFunc(
				testAccCheckFileOnRouter(file, one),
				testAccCheckFileHidden,
				resource.TestCheckNoResourceAttr(testFile, "contents"),
				resource.TestCheckNoResourceAttr(testFile, "contents_wo"),
				resource.TestCheckResourceAttr(testFile, "contents_wo_version", "1"),
				resource.TestCheckResourceAttr(testFile, "size", strconv.Itoa(len(one))),
				resource.TestCheckResourceAttrSet(testFile, "last_modified"),
			),
		},
		{
			Config:   testAccFileWoConfig(file, two, 1),
			PlanOnly: true,
		},
		{
			Config:           testAccFileWoConfig(file, two, 2),
			ConfigPlanChecks: testAccFilePlan(plancheck.ResourceActionUpdate),
			Check: resource.ComposeTestCheckFunc(
				testAccCheckFileOnRouter(file, two),
				testAccCheckFileHidden,
				resource.TestCheckNoResourceAttr(testFile, "contents"),
				resource.TestCheckResourceAttr(testFile, "size", strconv.Itoa(len(two))),
			),
		},
		{
			Config:           testAccFileWoConfig(renamed, two, 2),
			ConfigPlanChecks: testAccFilePlan(plancheck.ResourceActionUpdate),
			Check: resource.ComposeTestCheckFunc(
				testAccCheckFileOnRouter(renamed, two),
				testAccCheckFileHidden,
			),
		},
		{
			ResourceName:  testFile,
			ImportState:   true,
			ImportStateId: "name=" + renamed,
			ImportStateCheck: func(states []*terraform.InstanceState) error {
				if len(states) != 1 || states[0].Attributes["size"] != strconv.Itoa(len(two)) {
					return fmt.Errorf("imported %v, want one file of %d bytes", states, len(two))
				}
				return testAccFileHidden(states[0].Attributes)
			},
		},
		{
			Config:           testAccFileContentsConfig(renamed, "not a secret"),
			ConfigPlanChecks: testAccFilePlan(plancheck.ResourceActionUpdate),
			Check: resource.ComposeTestCheckFunc(
				testAccCheckFileOnRouter(renamed, "not a secret"),
				resource.TestCheckResourceAttr(testFile, "contents", "not a secret"),
			),
		},
	}
}

func testAccFileMigrateSteps() []resource.TestStep {
	const (
		file         = "tfacc-migrate.txt"
		testImported = "routeros_file.imported"

		// The first address gives up the file, and the second one imports it.
		handOver = `
	removed {
		from = routeros_file.test
		lifecycle {
			destroy = false
		}
	}

	import {
		to = routeros_file.imported
		id = "name=` + file + `"
	}
`
	)
	imported := func(config string) string { return strings.Replace(config, `"test"`, `"imported"`, 1) }

	return []resource.TestStep{
		{
			Config: testAccFileContentsConfig(file, "tfacc-secret-old"),
			Check:  resource.TestCheckResourceAttr(testFile, "contents", "tfacc-secret-old"),
		},
		// An import does not save the contents, so the apply writes them, but it does not replace the file.
		{
			Config: imported(testAccFileContentsConfig(file, "tfacc-secret-old")) + handOver,
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(testImported, plancheck.ResourceActionUpdate),
			}},
			Check: resource.ComposeTestCheckFunc(
				testAccCheckFileOnRouter(file, "tfacc-secret-old"),
				resource.TestCheckResourceAttr(testImported, "contents", "tfacc-secret-old"),
			),
		},
		{
			Config: imported(testAccFileWoConfig(file, "tfacc-secret-new", 1)),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(testImported, plancheck.ResourceActionDestroyBeforeCreate),
			}},
			Check: resource.ComposeTestCheckFunc(
				testAccCheckFileOnRouter(file, "tfacc-secret-new"),
				func(s *terraform.State) error {
					return testAccFileHidden(s.RootModule().Resources[testImported].Primary.Attributes)
				},
			),
		},
	}
}

func testAccFileContentsWoRemovedSteps() []resource.TestStep {
	const file = "tfacc-wo-removed.txt"

	return []resource.TestStep{
		{
			Config: testAccFileContentsConfig(file, ""),
			Check:  testAccCheckFileOnRouter(file, ""),
		},
		{
			Config:           testAccFileWoConfig(file, "tfacc-secret", 1),
			ConfigPlanChecks: testAccFilePlan(plancheck.ResourceActionDestroyBeforeCreate),
			Check:            resource.ComposeTestCheckFunc(testAccCheckFileOnRouter(file, "tfacc-secret"), testAccCheckFileHidden),
		},
		// The router must accept empty contents and drop the secret.
		{
			Config: providerConfig + fmt.Sprintf(`
	resource "routeros_file" "test" {
		name = %q
	}
`, file),
			ConfigPlanChecks: testAccFilePlan(plancheck.ResourceActionUpdate),
			Check: resource.ComposeTestCheckFunc(
				testAccCheckFileOnRouter(file, ""),
				testAccCheckFileHidden,
				testCheckRemoved(testFile, "contents_wo_version", "0"),
			),
		},
	}
}

func testAccFileLimitSteps() []resource.TestStep {
	const file = "tfacc-limit.txt"
	longest := strings.Repeat("0123456789abcde\n", 3839) + strings.Repeat("x", 15)

	return []resource.TestStep{
		{
			Config:      testAccFileWoConfig(file, longest+"x", 1),
			ExpectError: regexp.MustCompile(`61440\s+bytes`),
		},
		{
			Config:      testAccFileContentsConfig(file, longest+"x"),
			ExpectError: regexp.MustCompile(`61440\s+bytes`),
		},
		{
			Config: testAccFileWoConfig(file, longest, 1),
			Check:  testAccCheckFileOnRouter(file, longest),
		},
	}
}

func TestAccFileContentsWo(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) { resource.Test(t, testAccFileCase(t, name, testAccFileContentsWoSteps()...)) })
	}
}

func TestAccFileMigrateToContentsWo(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) { resource.Test(t, testAccFileCase(t, name, testAccFileMigrateSteps()...)) })
	}
}

func TestAccFileContentsWoRemoved(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, testAccFileCase(t, name, testAccFileContentsWoRemovedSteps()...))
		})
	}
}

func TestAccFileContentsLimit(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) { resource.Test(t, testAccFileCase(t, name, testAccFileLimitSteps()...)) })
	}
}
