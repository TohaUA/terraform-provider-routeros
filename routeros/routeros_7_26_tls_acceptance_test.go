package routeros

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// TestAccRouterOS726TLSVersions sets every tls-version choice on each of the
// five menus through the raw client and requires the connected build to
// answer as the provider's version check assumes: before 7.26 only the legacy
// pair is accepted, from 7.26 all five are. The log lines are the observation.
func TestAccRouterOS726TLSVersions(t *testing.T) {
	values := []string{"any", "only-1.2", "only-1.3", "min-1.2", "min-1.3", "bogus-9.9"}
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
					Check: testAccCheckBuild(t, name, func(c Client, _ *terraform.State) error {
						build := c.(interface{ GetRouterOSBuild() string }).GetRouterOSBuild()
						var failures []string
						obs := func(path, value, result string) {
							t.Logf("OBS726 build=%q transport=%s path=%s value=%s %s", build, name, path, value, result)
							if strings.Contains(result, "-failed") {
								failures = append(failures, path+" "+value+": "+result)
								return
							}
							if strings.HasPrefix(value, "(") {
								return
							}
							// The provider check is the expectation.
							wantAccepted := value != "bogus-9.9" && checkTLSVersion726(value, c) == nil
							accepted := strings.HasPrefix(result, "accepted readback="+value)
							// From 7.26 the SSTP server takes the TLS 1.3 choices only
							// with a certificate; that answer still recognises the value.
							if wantAccepted && strings.Contains(result, "TLS 1.3 requires a certificate") {
								return
							}
							if accepted != wantAccepted {
								failures = append(failures, fmt.Sprintf("%s %s: %s, want accepted=%t", path, value, result, wantAccepted))
							}
						}
						readBack := func(path, id string) string {
							rows, err := ReadItems(&ItemId{Id, id}, path, c)
							if err != nil || rows == nil || len(*rows) != 1 {
								return fmt.Sprintf("readback-failed(%v)", err)
							}
							return (*rows)[0]["tls-version"]
						}
						// try sets every value on one row and restores the original.
						try := func(path, id string, set func(v string) error) {
							original := readBack(path, id)
							obs(path, "(initial)", "readback="+original)
							for _, v := range values {
								if err := set(v); err != nil {
									obs(path, v, fmt.Sprintf("rejected err=%q", err.Error()))
									continue
								}
								obs(path, v, "accepted readback="+readBack(path, id))
							}
							if original != "" {
								if err := set(original); err != nil {
									obs(path, original, fmt.Sprintf("restore-failed err=%q", err.Error()))
								}
							}
						}
						byID := func(path, id string) func(string) error {
							return func(v string) error {
								_, err := UpdateItem(&ItemId{Id, id}, path, MikrotikItem{"tls-version": v}, c)
								return err
							}
						}
						// added creates a disabled fixture row, probes it and removes it.
						added := func(path string, item MikrotikItem) {
							res, err := CreateItem(context.Background(), item, path, c)
							if err != nil {
								obs(path, "(add)", fmt.Sprintf("fixture-failed err=%q", err.Error()))
								return
							}
							id := res.GetID(Id)
							defer func() {
								if err := DeleteItem(&ItemId{Id, id}, path, c); err != nil {
									obs(path, "(remove)", fmt.Sprintf("cleanup-failed err=%q", err.Error()))
								}
							}()
							try(path, id, byID(path, id))
						}

						// The service this connection does not use.
						service := "api-ssl"
						if name == "API" {
							service = "www-ssl"
						}
						if id, err := resolveIpServiceId(service, "/ip/service", c); err != nil {
							obs("/ip/service", "(lookup)", fmt.Sprintf("fixture-failed err=%q", err.Error()))
						} else {
							try("/ip/service", id, byID("/ip/service", id))
						}

						added("/interface/ovpn-client", MikrotikItem{"name": "tls-probe-ovpn-c", "connect-to": "192.0.2.10", "user": "probe", "disabled": "yes"})
						added("/interface/sstp-client", MikrotikItem{"name": "tls-probe-sstp-c", "connect-to": "192.0.2.10", "user": "probe", "password": "probe", "disabled": "yes"})
						added("/interface/ovpn-server/server", MikrotikItem{"name": "tls-probe-ovpn-s", "disabled": "yes"})

						// SSTP server is a single settings record.
						const sstp = "/interface/sstp-server/server"
						setSSTP := func(v string) error {
							url := &URL{Path: sstp}
							if c.GetTransport() == TransportREST {
								url.Path += "/set"
							}
							return c.SendRequest(crudPost, url, MikrotikItem{"tls-version": v}, nil)
						}
						var rows []MikrotikItem
						if err := c.SendRequest(crudRead, &URL{Path: sstp}, nil, &rows); err != nil || len(rows) != 1 {
							obs(sstp, "(read)", fmt.Sprintf("fixture-failed rows=%d err=%v", len(rows), err))
						} else {
							original := rows[0]["tls-version"]
							obs(sstp, "(initial)", "readback="+original)
							for _, v := range append(values, original) {
								if err := setSSTP(v); err != nil {
									obs(sstp, v, fmt.Sprintf("rejected err=%q", err.Error()))
									continue
								}
								var after []MikrotikItem
								_ = c.SendRequest(crudRead, &URL{Path: sstp}, nil, &after)
								got := "?"
								if len(after) == 1 {
									got = after[0]["tls-version"]
								}
								obs(sstp, v, "accepted readback="+got)
							}
						}
						if len(failures) != 0 {
							return fmt.Errorf("tls-version behaviour differs from the provider check on %s:\n%s", build, strings.Join(failures, "\n"))
						}
						return nil
					}),
				}},
			})
		})
	}
}

// TestAccRouterOS726TLSVersionsPlan drives the same choice through Terraform:
// a 7.26 router applies and reads back the new values, and an older router is
// refused at plan time, before any request.
func TestAccRouterOS726TLSVersionsPlan(t *testing.T) {
	if os.Getenv("TF_ACC") != "" && os.Getenv("ROS_VERSION") == "" {
		t.Skip("set ROS_VERSION to the router's build: the expected outcome depends on it")
	}
	const address = "routeros_interface_ovpn_client.tls"
	config := func(version string) string {
		return providerConfig + fmt.Sprintf(`
resource "routeros_interface_ovpn_client" "tls" {
  name        = "tls-version-plan"
  user        = "user1"
  connect_to  = "192.0.2.10"
  disabled    = true
  tls_version = %q
}
`, version)
	}
	applied := func(version string) resource.TestStep {
		return resource.TestStep{Config: config(version), Check: resource.TestCheckResourceAttr(address, "tls_version", version)}
	}
	steps := []resource.TestStep{applied("only-1.2")}
	if strings.HasPrefix(os.Getenv("ROS_VERSION"), "7.25") {
		steps = append(steps, resource.TestStep{
			Config:      config("min-1.2"),
			ExpectError: regexp.MustCompile(`requires RouterOS 7\.26 or later`),
		})
	} else {
		steps = append(steps, applied("min-1.2"), applied("only-1.3"), applied("min-1.3"), applied("any"))
	}
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps:                    steps,
			})
		})
	}
}

// TestAccRouterOS726EmailTLSVersion applies the email TLS version through
// Terraform. On 7.26 the choice is stored and the tls policy stays as
// configured; before 7.26 the plan is refused.
func TestAccRouterOS726EmailTLSVersion(t *testing.T) {
	if os.Getenv("TF_ACC") != "" && os.Getenv("ROS_VERSION") == "" {
		t.Skip("set ROS_VERSION to the router's build: the expected outcome depends on it")
	}
	const address = "routeros_tool_email.tls"
	config := func(version string) string {
		return providerConfig + fmt.Sprintf(`
resource "routeros_tool_email" "tls" {
  server      = "smtp.example.com"
  tls         = "starttls"
  tls_version = %q
}
`, version)
	}
	applied := func(version string) resource.TestStep {
		return resource.TestStep{Config: config(version), Check: resource.ComposeTestCheckFunc(
			resource.TestCheckResourceAttr(address, "tls_version", version),
			resource.TestCheckResourceAttr(address, "tls", "starttls"),
			func(*terraform.State) error {
				var rows []MikrotikItem
				c := testAccProvider.Meta().(Client)
				if err := c.SendRequest(crudRead, &URL{Path: "/tool/e-mail"}, nil, &rows); err != nil {
					return err
				}
				if len(rows) != 1 || rows[0]["tls-version"] != version || rows[0]["tls"] != "starttls" {
					return fmt.Errorf("router reports %v, want tls-version=%s tls=starttls", rows, version)
				}
				return nil
			},
		)}
	}
	var steps []resource.TestStep
	if strings.HasPrefix(os.Getenv("ROS_VERSION"), "7.25") {
		steps = []resource.TestStep{{
			Config:      config("min-1.2"),
			ExpectError: regexp.MustCompile(`tls_version requires RouterOS 7\.26 or later`),
		}}
	} else {
		// Ends on the router's default.
		steps = []resource.TestStep{applied("only-1.3"), applied("any"), applied("min-1.3"), applied("only-1.2"), applied("min-1.2")}
	}
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps:                    steps,
			})
		})
	}
}

// TestAccRouterOS726FetchTLSVersion runs Fetch with each TLS choice against
// this router's own REST API. No external service is contacted. Before 7.26
// the plan is refused.
func TestAccRouterOS726FetchTLSVersion(t *testing.T) {
	if os.Getenv("TF_ACC") != "" && os.Getenv("ROS_VERSION") == "" {
		t.Skip("set ROS_VERSION to the router's build: the expected outcome depends on it")
	}
	const address = "routeros_tool_fetch.tls"
	config := func(version string) string {
		return providerConfig + fmt.Sprintf(`
resource "routeros_tool_fetch" "tls" {
  url               = "https://127.0.0.1/rest/system/identity"
  user              = "admin"
  password          = ""
  check_certificate = "no"
  output            = "user"
  tls_version       = %q
}
`, version)
	}
	var steps []resource.TestStep
	if strings.HasPrefix(os.Getenv("ROS_VERSION"), "7.25") {
		steps = []resource.TestStep{{
			Config:      config("min-1.2"),
			ExpectError: regexp.MustCompile(`tls_version requires RouterOS 7\.26 or later`),
		}}
	} else {
		for _, v := range []string{"any", "only-1.2", "only-1.3", "min-1.2", "min-1.3"} {
			steps = append(steps, resource.TestStep{Config: config(v), Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(address, "tls_version", v),
				resource.TestCheckResourceAttr(address, "status", "finished"),
			)})
		}
	}
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps:                    steps,
			})
		})
	}
}

// TestAccRouterOS726CertificateCurveAlias creates a self-signed certificate
// with the secp256r1 name. On 7.26 the router reports prime256v1 and the next
// plan is empty; before 7.26 the plan is refused.
func TestAccRouterOS726CertificateCurveAlias(t *testing.T) {
	if os.Getenv("TF_ACC") != "" && os.Getenv("ROS_VERSION") == "" {
		t.Skip("set ROS_VERSION to the router's build: the expected outcome depends on it")
	}
	const address = "routeros_system_certificate.curve"
	config := providerConfig + `
resource "routeros_system_certificate" "curve" {
  name        = "tf-726-curve"
  common_name = "tf-726-curve"
  key_size    = "secp256r1"
  sign {
  }
}
`
	signed := []resource.TestCheckFunc{
		resource.TestCheckResourceAttr(address, "key_type", "ec"),
		resource.TestCheckResourceAttrSet(address, "fingerprint"),
	}
	steps := []resource.TestStep{
		{Config: config, Check: resource.ComposeTestCheckFunc(signed...)},
		// The state has the name of the router after the refresh.
		{Config: config, Check: resource.ComposeTestCheckFunc(append(signed, resource.TestCheckResourceAttr(address, "key_size", "prime256v1"))...)},
		{Config: config, PlanOnly: true},
	}
	if strings.HasPrefix(os.Getenv("ROS_VERSION"), "7.25") {
		steps = []resource.TestStep{{Config: config, ExpectError: regexp.MustCompile(`"secp256r1" requires RouterOS 7\.26 or later`)}}
	}
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             testCheckResourceDestroy("/certificate", "routeros_system_certificate"),
				Steps:                    steps,
			})
		})
	}
}
