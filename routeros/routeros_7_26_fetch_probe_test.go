package routeros

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// TestAccRouterOS726FetchProbe records how /tool/fetch treats tls-version on
// the connected build. It fetches only this router's own identity.
func TestAccRouterOS726FetchProbe(t *testing.T) {
	const path = "/tool/fetch"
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
						for _, v := range []string{"", "any", "only-1.2", "only-1.3", "min-1.2", "min-1.3", "bogus-9.9"} {
							args := MikrotikItem{"url": "https://127.0.0.1/rest/system/identity", "user": "admin", "password": "",
								"check-certificate": "no", "output": "user"}
							if v != "" {
								args["tls-version"] = v
							}
							rows := make([]MikrotikItem, 0)
							result := ""
							if err := c.SendRequest(crudExecute, &URL{Path: path}, args, &rows); err != nil {
								result = fmt.Sprintf("error=%q", err.Error())
							} else {
								status := ""
								for _, row := range rows {
									if row["status"] != "" {
										status = row["status"]
									}
								}
								result = fmt.Sprintf("ok rows=%d status=%q", len(rows), status)
							}
							t.Logf("OBS726 build=%q transport=%s path=%s tls-version=%q %s", build, name, path, v, result)
						}
						return nil
					}),
				}},
			})
		})
	}
}
