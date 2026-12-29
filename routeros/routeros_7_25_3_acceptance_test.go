package routeros

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestRouterOS7253BuildUnit(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		want  string
		valid bool
	}{
		{"7.25.3 (stable)", "7.25.3", true},
		// The CHR in CI reports the bare version, without a channel.
		{"7.25.3", "7.25.3", true},
		{"7.25.2 (stable)", "7.25.3", false},
		{"7.25.30 (stable)", "7.25.3", false},
		{"7.26rc4 (testing)", "7.26", false},
		{"7.26rc4 (testing)", "7.26rc4", true},
		{"7.25.3 (stable)", "", true},
		{"", "", false},
	} {
		client := newMockRESTClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/rest/system/resource" {
				t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			}
			fmt.Fprintf(w, `{"version":%q}`, tc.raw)
		})
		client.Version = tc.want
		got, err := testReadRouterOSBuild(client, "REST", tc.want)
		if (err == nil) != tc.valid || (tc.valid && got != tc.raw) {
			t.Errorf("raw=%q expected=%q got=%q err=%v", tc.raw, tc.want, got, err)
		}
	}
	if _, err := testReadRouterOSBuild(&RestClient{Transport: TransportREST}, "API", ""); err == nil {
		t.Fatal("accepted REST client for API test")
	}
}

func testReadRouterOSBuild(client Client, name, want string) (string, error) {
	switch c := client.(type) {
	case *ApiClient:
		if name != "API" || c == nil || c.GetTransport() != TransportAPI {
			return "", fmt.Errorf("expected %s transport, got inconsistent API client", name)
		}
	case *RestClient:
		if name != "REST" || c == nil || c.GetTransport() != TransportREST {
			return "", fmt.Errorf("expected %s transport, got inconsistent REST client", name)
		}
	default:
		return "", fmt.Errorf("expected %s transport, got %T", name, client)
	}

	var rows []MikrotikItem
	if err := client.SendRequest(crudRead, &URL{Path: "/system/resource"}, nil, &rows); err != nil {
		return "", err
	}
	if len(rows) != 1 {
		return "", fmt.Errorf("/system/resource returned %d rows, expected one", len(rows))
	}
	raw := rows[0]["version"]
	fields := strings.Fields(raw)
	if len(fields) == 0 || (want != "" && fields[0] != want) {
		return "", fmt.Errorf("%s /system/resource version %q, expected a build matching ROS_VERSION=%q", name, raw, want)
	}
	return raw, nil
}

func testAccCheckBuild(t *testing.T, name string, check func(Client, *terraform.State) error) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		client, _ := testAccProvider.Meta().(Client)
		raw, err := testReadRouterOSBuild(client, name, os.Getenv("ROS_VERSION"))
		if err != nil {
			return err
		}
		t.Logf("%s /system/resource version %q", name, raw)
		if check != nil {
			return check(client, s)
		}
		return nil
	}
}

func TestAccRouterOS7253Build(t *testing.T) {
	if os.Getenv("TF_ACC") != "" && os.Getenv("ROS_VERSION") == "" {
		t.Skip("set ROS_VERSION to the router's build: this test proves the router matches it")
	}
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{{
					Config: testAccDatasourceSystemResourceConfig(),
					Check:  testAccCheckBuild(t, name, nil),
				}},
			})
		})
	}
}
