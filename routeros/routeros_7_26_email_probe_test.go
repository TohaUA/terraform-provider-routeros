package routeros

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// TestAccRouterOS726EmailProbe records how /tool/e-mail treats tls-version on
// the connected build, and whether changing it leaves the tls policy alone.
func TestAccRouterOS726EmailProbe(t *testing.T) {
	const path = "/tool/e-mail"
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
						obs := func(what, result string) {
							t.Logf("OBS726 build=%q transport=%s path=%s %s %s", build, name, path, what, result)
						}
						read := func() MikrotikItem {
							var rows []MikrotikItem
							if err := c.SendRequest(crudRead, &URL{Path: path}, nil, &rows); err != nil || len(rows) != 1 {
								obs("(read)", fmt.Sprintf("failed rows=%d err=%v", len(rows), err))
								return MikrotikItem{}
							}
							return rows[0]
						}
						set := func(item MikrotikItem) error {
							url := &URL{Path: path}
							if c.GetTransport() == TransportREST {
								url.Path += "/set"
							}
							return c.SendRequest(crudPost, url, item, nil)
						}
						first := read()
						_, has := first["tls-version"]
						obs("(initial)", fmt.Sprintf("has-tls-version=%t tls-version=%q tls=%q", has, first["tls-version"], first["tls"]))
						if err := set(MikrotikItem{"tls": "starttls"}); err != nil {
							obs("tls=starttls", fmt.Sprintf("rejected err=%q", err.Error()))
						}
						for _, v := range []string{"any", "only-1.2", "only-1.3", "min-1.2", "min-1.3", "bogus-9.9"} {
							if err := set(MikrotikItem{"tls-version": v}); err != nil {
								obs("tls-version="+v, fmt.Sprintf("rejected err=%q", err.Error()))
								continue
							}
							after := read()
							obs("tls-version="+v, fmt.Sprintf("accepted readback=%q tls=%q", after["tls-version"], after["tls"]))
						}
						restore := MikrotikItem{"tls": first["tls"]}
						if has {
							restore["tls-version"] = first["tls-version"]
						}
						if err := set(restore); err != nil {
							obs("(restore)", fmt.Sprintf("failed err=%q", err.Error()))
						}
						return nil
					}),
				}},
			})
		})
	}
}
