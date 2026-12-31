package routeros

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// RouterOS finds an IPv4 host only as an IPv6 address.
func TestSSHKnownHostImportByHost(t *testing.T) {
	forEachUnsetTransport(t, "routeros_ip_ssh_known_hosts", func(t *testing.T, core *unsetCore) {
		core.router.rows["*1"] = MikrotikItem{".id": "*1", "host": "::ffff:192.0.2.1"}
		core.router.rows["*2"] = MikrotikItem{".id": "*2", "host": "2001:db8::1", "comment": "192.0.2.1"}
		for id, want := range map[string]string{"host=192.0.2.1": "*1", "host=2001:db8::1": "*2", "comment=192.0.2.1": "*2", "*2": "*2"} {
			resp, err := core.server.ImportResourceState(context.Background(), &tfprotov6.ImportResourceStateRequest{TypeName: core.typeName, ID: id})
			if err == nil {
				err = unsetErrors(resp.Diagnostics)
			}
			if err != nil {
				t.Errorf("import of %s: %v", id, err)
				continue
			}
			if got := core.unpack(resp.ImportedResources[0].State).GetAttr("id").AsString(); got != want {
				t.Errorf("the import of %s found %s, want %s", id, got, want)
			}
		}
	})
}

func TestAccIPSSHKnownHosts_importByHost(t *testing.T) {
	const name = "routeros_ip_ssh_known_hosts"
	config := func(host string) string {
		return `
resource "` + name + `" "test" {
  host = "` + host + `"
  key  = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIDtqJ7zOtqQtYqOo0CpvDXNlMhV3HeJDpjrASKGLWdop"
}
`
	}
	var steps []resource.TestStep
	for _, host := range []string{"192.0.2.44", "2001:db8::44"} {
		steps = append(steps, resource.TestStep{Config: config(host)}, resource.TestStep{
			ResourceName: name + ".test", ImportState: true, ImportStateVerify: true, ImportStateId: "host=" + host,
			ImportStateVerifyIgnore: []string{"key"},
		})
	}
	testLiveSteps(t, "/ip/ssh/known-hosts", name, steps...)
}
