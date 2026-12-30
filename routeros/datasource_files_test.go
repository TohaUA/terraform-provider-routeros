package routeros

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const (
	testDatasourceFiles                = "data.routeros_files.files"
	testDatasourceFilesWithoutContents = "data.routeros_files.without_contents"
)

func TestAccDatasourceFilesTest_basic(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{
					{
						Config: testAccDatasourceFilesConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testDatasourceFiles),
							// A row created in the same configuration must come back.
							resource.TestCheckTypeSetElemNestedAttrs(testDatasourceFiles, "files.*", map[string]string{"name": "tf-ds-fixture.txt"}),
							resource.TestCheckResourceAttr(testDatasourceFilesWithoutContents, "files.#", "1"),
							resource.TestCheckResourceAttr(testDatasourceFilesWithoutContents, "files.0.name", "tf-ds-fixture.txt"),
							resource.TestCheckResourceAttr(testDatasourceFilesWithoutContents, "files.0.contents", ""),
						),
					},
				},
			})

		})
	}
}

func testAccDatasourceFilesConfig() string {
	return providerConfig + `

resource "routeros_file" "ds_fixture" {
  name     = "tf-ds-fixture.txt"
  contents = "tf-ds-fixture"
}

data "routeros_files" "files" {
  depends_on = [routeros_file.ds_fixture]
}

data "routeros_files" "without_contents" {
  include_contents = false
  filter = {
    name = routeros_file.ds_fixture.name
  }
}
`
}

func TestDatasourceFilesIncludeContents(t *testing.T) {
	ds := DatasourceFiles()

	// The list for the request has to follow the schema.
	var want []string
	for name := range ds.Schema["files"].Elem.(*schema.Resource).Schema {
		switch name {
		case "contents":
		case "id":
			want = append(want, ".id")
		default:
			want = append(want, SnakeToKebab(name))
		}
	}
	slices.Sort(want)

	for _, transport := range []TransportType{TransportREST, TransportAPI} {
		for _, tc := range []struct {
			name     string
			config   map[string]interface{}
			contents string
		}{
			{"default", map[string]interface{}{}, "secret"},
			{"true", map[string]interface{}{"include_contents": true}, "secret"},
			{"false", map[string]interface{}{"include_contents": false}, ""},
		} {
			t.Run(fmt.Sprintf("%v/%s", transport, tc.name), func(t *testing.T) {
				client := &fakeFilesClient{transport: transport}
				tc.config[KeyFilter] = map[string]interface{}{"name": "a.txt"}
				d := schema.TestResourceDataRaw(t, ds.Schema, tc.config)
				if diags := ds.ReadContext(context.Background(), d, client); len(diags) != 0 {
					t.Fatalf("unexpected diagnostics: %+v", diags)
				}

				filter, prefix := "name=a.txt", ".proplist="
				if transport == TransportAPI {
					filter, prefix = "?=name=a.txt", "=.proplist="
				}
				if len(client.query) == 0 || client.query[0] != filter {
					t.Fatalf("query = %q, want it to start with %q", client.query, filter)
				}
				if tc.contents != "" {
					if len(client.query) != 1 {
						t.Fatalf("query = %q, want only the filter", client.query)
					}
				} else {
					if len(client.query) != 2 {
						t.Fatalf("query = %q, want the filter and a list of properties", client.query)
					}
					list, ok := strings.CutPrefix(client.query[1], prefix)
					got := strings.Split(list, ",")
					slices.Sort(got)
					if !ok || !slices.Equal(got, want) {
						t.Fatalf("requested properties = %q, want %q", client.query[1], want)
					}
				}

				file := d.Get("files").([]interface{})[0].(map[string]interface{})
				if file["name"] != "a.txt" || file["size"] != 6 || file["contents"] != tc.contents {
					t.Fatalf("file = %v, want a.txt with size 6 and contents %q", file, tc.contents)
				}
			})
		}
	}
}

// fakeFilesClient returns one file. Like the router, it adds the contents unless the request names the properties.
type fakeFilesClient struct {
	transport TransportType
	query     []string
}

func (c *fakeFilesClient) GetExtraParams() *ExtraParams { return &ExtraParams{} }
func (c *fakeFilesClient) GetTransport() TransportType  { return c.transport }
func (c *fakeFilesClient) SendRequest(method crudMethod, u *URL, _ MikrotikItem, result interface{}) error {
	if method != crudRead || u.Path != "/file" {
		return fmt.Errorf("unexpected request %v %s", method, u.Path)
	}
	c.query = slices.Clone(u.Query)

	file := MikrotikItem{".id": "*1", "name": "a.txt", "type": ".txt file", "size": "6"}
	if !slices.ContainsFunc(u.Query, func(q string) bool { return strings.Contains(q, ".proplist=") }) {
		file["contents"] = "secret"
	}
	*result.(*[]MikrotikItem) = []MikrotikItem{file}
	return nil
}
