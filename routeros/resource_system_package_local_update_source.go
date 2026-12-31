package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

/*
  {
    ".id": "*1",
    "address": "192.168.88.1",
    "password": "package-source-secret",
    "user": "package-source"
  }
*/

// A local-update client takes its .npk files from the sources listed in this menu instead of from
// MikroTik's download servers. MikroTik documents the menu as available from 7.17beta3. The transfer runs
// over WinBox rather than HTTP or FTP, so the address has to be one the source router answers WinBox on,
// and the account named here lives on the source router, not on this one.
//
// The password is write-only: it is sent on create and when password_wo_version changes, and it is never
// stored in the plan or the state. An entry whose configuration has neither argument, such as an imported
// one, keeps its credential on the source router, also when its user or address changes.
//
// https://manual.mikrotik.com/docs/cli-reference/system/package/local-update/update-package-source/
func ResourceSystemPackageLocalUpdateSource() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/system/package/local-update/update-package-source"),
		MetaId:           PropId(Id),

		"address": {
			Type:     schema.TypeString,
			Required: true,
			Description: "Address of the router that serves the packages. The client opens a WinBox connection to " +
				"it, so the source router has to answer WinBox on this address and let this client reach it.",
		},
		"password": {
			Type:        schema.TypeString,
			Optional:    true,
			Sensitive:   true,
			WriteOnly:   true,
			Description: "Password of the account the client authenticates to the package source with. This is a write-only attribute (not stored in plan or state); increment `password_wo_version` to update it.",
		},
		"password_wo_version": PropWriteOnlyVersion("password"),
		"user": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Name of the account the client authenticates to the package source with. It is an account on the source " +
				"router. Its group there needs the `read`, `winbox` and `ftp` policies.",
		},
	}

	return &schema.Resource{
		CreateContext: DefaultCreate(resSchema),
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: DefaultUpdate(resSchema),
		DeleteContext: DefaultDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema: resSchema,
	}
}
