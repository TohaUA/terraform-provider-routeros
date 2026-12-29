package routeros

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// TestAccRouterOS726CertificateProbe records how /certificate treats the
// curve names and the pem field on the connected build. It creates disposable
// self-signed certificates and logs only shapes, never PEM content.
func TestAccRouterOS726CertificateProbe(t *testing.T) {
	const path = "/certificate"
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
						shape := func(row MikrotikItem) string {
							pem, has := row["pem"]
							return fmt.Sprintf("key-size=%q key-type=%q has-pem=%t pem-len=%d pem-cert=%t pem-private=%t private-key=%q",
								row["key-size"], row["key-type"], has, len(pem), strings.Contains(pem, "BEGIN CERTIFICATE"),
								strings.Contains(pem, "PRIVATE"), row["private-key"])
						}
						read := func(id string) MikrotikItem {
							rows, err := ReadItems(&ItemId{Id, id}, path, c)
							if err != nil || rows == nil || len(*rows) != 1 {
								return MikrotikItem{"key-size": fmt.Sprintf("read failed: %v", err)}
							}
							return (*rows)[0]
						}
						var ids []string
						defer func() {
							for _, id := range ids {
								if err := DeleteItem(&ItemId{Id, id}, path, c); err != nil {
									obs("(cleanup)", fmt.Sprintf("failed err=%q", err.Error()))
								}
							}
						}()
						for _, curve := range []string{"secp256r1", "prime256v1", "secp384r1", "2048"} {
							certName := strings.ToLower("tf-probe-" + name + "-" + curve)
							if _, err := CreateItem(context.Background(), MikrotikItem{"name": certName,
								"common-name": certName, "key-size": curve}, path, c); err != nil {
								obs("add key-size="+curve, fmt.Sprintf("rejected err=%q", err.Error()))
								continue
							}
							// The API reply to a create carries no row; look the entry up by name.
							found, err := ReadItemsFiltered([]string{"name=" + certName}, path, c)
							if err != nil || found == nil || len(*found) != 1 {
								obs("add key-size="+curve, fmt.Sprintf("accepted but not found err=%v", err))
								continue
							}
							id := (*found)[0][".id"]
							ids = append(ids, id)
							obs("add key-size="+curve, "accepted template "+shape(read(id)))
							url := &URL{Path: path}
							if c.GetTransport() == TransportREST {
								url.Path += "/sign"
							}
							if err := c.SendRequest(crudSign, url, MikrotikItem{".id": id}, nil); err != nil {
								obs("sign key-size="+curve, fmt.Sprintf("failed err=%q", err.Error()))
								continue
							}
							signed := MikrotikItem{}
							for i := 0; i < 20; i++ {
								time.Sleep(time.Second)
								if signed = read(id); signed["fingerprint"] != "" {
									break
								}
							}
							obs("sign key-size="+curve, fmt.Sprintf("signed=%t %s", signed["fingerprint"] != "", shape(signed)))
						}
						if len(ids) != 0 {
							url := &URL{Path: path}
							if c.GetTransport() == TransportREST {
								url.Path += "/set"
							}
							err := c.SendRequest(crudPost, url, MikrotikItem{".id": ids[0], "pem": "not-a-certificate"}, nil)
							obs("set pem", fmt.Sprintf("err=%v", err))
						}
						return nil
					}),
				}},
			})
		})
	}
}
