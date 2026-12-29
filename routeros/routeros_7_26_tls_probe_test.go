package routeros

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// TestAccRouterOS726TLSProbe records which tls-version values each menu
// accepts on the connected build. It changes nothing in the provider: the
// log lines are the observation.
func TestAccRouterOS726TLSProbe(t *testing.T) {
	values := []string{"any", "only-1.2", "only-1.3", "min-1.2", "min-1.3", "bogus-9.9"}
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProviderFactories: testAccProviderFactories,
				Steps: []resource.TestStep{{
					Config: testAccDatasourceSystemResourceConfig(),
					Check: testAccCheckBuild(t, name, func(c Client, _ *terraform.State) error {
						build := c.(interface{ GetRouterOSBuild() string }).GetRouterOSBuild()
						obs := func(path, value, result string) {
							t.Logf("OBS726 build=%q transport=%s path=%s value=%s %s", build, name, path, value, result)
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
						return nil
					}),
				}},
			})
		})
	}
}
