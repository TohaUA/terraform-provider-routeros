package routeros

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// The reboot and the package update have no acceptance test: they would take down the router the whole suite shares. The
// offline tests in actions_test.go cover them against a fake router only.

// testAccActionTrigger runs the actions once, when Terraform creates the resource.
func testAccActionTrigger(actions ...string) string {
	return fmt.Sprintf(`
resource "terraform_data" "trigger" {
  lifecycle {
    action_trigger {
      events  = [after_create]
      actions = [%s]
    }
  }
}
`, strings.Join(actions, ", "))
}

func testAccActionCase(t *testing.T, name string, steps ...resource.TestStep) resource.TestCase {
	return resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testSetTransportEnv(t, name)
		},
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_14_0)},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps:                    steps,
	}
}

func testAccActionClient() (Client, error) {
	client, ok := testAccProvider.Meta().(Client)
	if !ok {
		return nil, errors.New("the provider was not configured")
	}
	return client, nil
}

// testAccRemoveAfter removes what an action left on the router: Terraform does not manage it.
func testAccRemoveAfter(t *testing.T, menu string, names ...string) {
	t.Helper()
	t.Cleanup(func() {
		client, err := testAccActionClient()
		if err != nil {
			return // skipped
		}
		for _, name := range names {
			rows, err := ReadItemsFilteredWithProplist([]string{"name=" + name}, []string{".id", "name"}, menu, client)
			if err != nil {
				t.Errorf("failed to look up %s %q: %v", menu, name, err)
				continue
			}
			for _, row := range *rows {
				if err := DeleteItem(&ItemId{Type: Id, Value: row[".id"]}, menu, client); err != nil {
					t.Errorf("failed to remove %s %q: %v", menu, name, err)
				}
			}
		}
	})
}

// testAccReadFile reads a text file in the way https://manual.mikrotik.com/docs/developer-guides/rest-api/ describes.
func testAccReadFile(name string) (string, error) {
	client, err := testAccActionClient()
	if err != nil {
		return "", err
	}

	var content strings.Builder
	for {
		var rows []MikrotikItem
		err := client.SendRequest(crudExecute, &URL{Path: "/file/read"},
			MikrotikItem{"file": name, "chunk-size": "32768", "offset": strconv.Itoa(content.Len())}, &rows)
		if err != nil {
			return "", fmt.Errorf("%w: %s", err, commandCause(err))
		}
		if len(rows) == 0 || rows[0]["data"] == "" {
			return content.String(), nil
		}
		content.WriteString(rows[0]["data"])
	}
}

func TestAccActionSystemBackupSave(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			testAccRemoveAfter(t, "/file", "tfacc-encrypted.backup", "tfacc-plain.backup")
			resource.Test(t, testAccActionCase(t, name, resource.TestStep{
				Config: providerConfig + `
action "routeros_system_backup_save" "encrypted" {
  config {
    name     = "tfacc-encrypted"
    password = "tfacc-password"
  }
}

action "routeros_system_backup_save" "plain" {
  config {
    name         = "tfacc-plain"
    dont_encrypt = true
  }
}

# Overwrites the file, which succeeds only if RouterOS changes the time of the file.
action "routeros_system_backup_save" "plain_again" {
  config {
    name         = "tfacc-plain"
    dont_encrypt = true
  }
}
` + testAccActionTrigger("action.routeros_system_backup_save.encrypted", "action.routeros_system_backup_save.plain",
					"action.routeros_system_backup_save.plain_again"),
				Check: func(*terraform.State) error {
					client, err := testAccActionClient()
					if err != nil {
						return err
					}
					for _, file := range []string{"tfacc-encrypted.backup", "tfacc-plain.backup"} {
						rows, err := ReadItemsFilteredWithProplist([]string{"name=" + file}, []string{"name", "size", "type"}, "/file", client)
						if err != nil {
							return err
						}
						if len(*rows) != 1 || (*rows)[0]["type"] != "backup" || (*rows)[0]["size"] == "0" {
							return fmt.Errorf("%s: got %v, want one backup file", file, *rows)
						}
					}
					return nil
				},
			}))
		})
	}
}

func TestAccActionExport(t *testing.T) {
	const secret = "tfacc-export-password"

	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			testAccRemoveAfter(t, "/file", "tfacc-hidden.rsc", "tfacc-shown.rsc")
			resource.Test(t, testAccActionCase(t, name, resource.TestStep{
				Config: providerConfig + fmt.Sprintf(`
action "routeros_export" "hidden" {
  config {
    file = "tfacc-hidden"
  }
}

action "routeros_export" "shown" {
  config {
    file           = "tfacc-shown"
    show_sensitive = true
  }
}

resource "routeros_ppp_secret" "test" {
  name                = "tfacc-export"
  password            = %q
  password_wo_version = 1

  lifecycle {
    action_trigger {
      events  = [after_create]
      actions = [action.routeros_export.hidden, action.routeros_export.shown]
    }
  }
}
`, secret),
				Check: func(*terraform.State) error {
					for file, want := range map[string]bool{"tfacc-hidden.rsc": false, "tfacc-shown.rsc": true} {
						content, err := testAccReadFile(file)
						if err != nil {
							return fmt.Errorf("%s: %w", file, err)
						}
						if !strings.Contains(content, "tfacc-export") {
							return fmt.Errorf("%s does not contain the PPP secret, so it proves nothing (%d bytes)", file, len(content))
						}
						if got := strings.Contains(content, secret); got != want {
							return fmt.Errorf("%s contains the password = %v, want %v", file, got, want)
						}
					}
					return nil
				},
			}))
		})
	}
}

func TestAccActionSystemCertificateSign(t *testing.T) {
	const config = `
action "routeros_system_certificate_sign" "root" {
  config {
    certificate = "tfacc-sign-root"
    ca_crl_host = "192.0.2.1"
  }
}

resource "routeros_system_certificate" "root" {
  name        = "tfacc-sign-root"
  common_name = "tfacc-sign-root"
  key_size    = "prime256v1"
  key_usage   = ["key-cert-sign", "crl-sign"]

  lifecycle {
    action_trigger {
      events  = [after_create]
      actions = [action.routeros_system_certificate_sign.root]
    }
  }
}
`
	const renamed = `
action "routeros_system_certificate_sign" "server" {
  config {
    certificate = "tfacc-sign-template"
    ca          = routeros_system_certificate.root.name
    name        = "tfacc-sign-server"
  }
}
`

	checkSigned := func(name, ca string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			client, err := testAccActionClient()
			if err != nil {
				return err
			}
			rows, err := ReadItemsFiltered([]string{"name=" + name}, "/certificate", client)
			if err != nil {
				return err
			}
			if len(*rows) != 1 || (*rows)[0]["fingerprint"] == "" || (*rows)[0]["ca"] != ca {
				return fmt.Errorf("%s: got %v, want one certificate signed by %q", name, *rows, ca)
			}
			return nil
		}
	}

	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			testAccRemoveAfter(t, "/certificate", "tfacc-sign-template", "tfacc-sign-server", "tfacc-sign-root")
			resource.Test(t, testAccActionCase(t, name,
				resource.TestStep{
					Config: providerConfig + config,
					Check:  checkSigned("tfacc-sign-root", ""),
				},
				resource.TestStep{
					// The action renames the certificate, so no resource can manage this template.
					PreConfig: func() {
						client, err := testAccActionClient()
						if err == nil {
							_, err = CreateItem(context.Background(), MikrotikItem{
								"name": "tfacc-sign-template", "common-name": "tfacc-sign-server", "key-size": "prime256v1",
								"key-usage": "digital-signature,tls-server",
							}, "/certificate", client)
						}
						if err != nil {
							t.Fatalf("failed to create the template: %v", err)
						}
					},
					Config: providerConfig + config + renamed + testAccActionTrigger("action.routeros_system_certificate_sign.server"),
					Check:  checkSigned("tfacc-sign-server", "tfacc-sign-root"),
				},
			))
		})
	}
}
