package routeros

import (
	"context"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
{
  "from": "<>",
  "password": "",
  "port": "25",
  "server": "0.0.0.0",
  "tls": "no",
  "user": "",
  "vrf": "main"
}
*/

// https://manual.mikrotik.com/docs/cli-reference/tool/e-mail/
func ResourceToolEmail() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/tool/e-mail"),
		MetaId:           PropId(Id),

		"from": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Name or email address that will be shown as the sender.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"last_status": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"last_address": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"password": {
			Type:        schema.TypeString,
			Optional:    true,
			Sensitive:   true,
			WriteOnly:   true,
			Description: "Password used for authenticating to an SMTP server. This is a write-only attribute (not stored in plan or state); increment `password_wo_version` to update it.",
		},
		"password_wo_version": PropWriteOnlyVersion("password"),
		"port": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "SMTP server's port.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"server": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "SMTP server's IP address, IPv6 address or DNS name.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"tls": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Whether to use TLS encryption:" +
				"\n  * yes - TLS from the start of the connection (implicit TLS, usually port 465)" +
				"\n  * no - no TLS, the router does not send STARTTLS" +
				"\n  * starttls - upgrades the connection with STARTTLS (usually port 587); the send fails if the server " +
				"does not support it",
			ValidateFunc:     validation.StringInSlice([]string{"yes", "no", "starttls"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"tls_version": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "TLS protocol versions to allow, independent of the `tls` policy. " +
				"Requires RouterOS 7.26 or later; the router's default is `min-1.2`.",
			ValidateFunc:     validateTLSVersion(),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"user": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "The username used for authenticating to an SMTP server.",
		},
		"vrf": PropVrfRw,
	}

	// tls-version is unknown to routers older than 7.26 and would fail the
	// whole request there, even when it only lingers in state.
	write := func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		return SystemResourceCreateUpdate(ctx, without726Inputs(resSchema, m, "tls_version"), d, m)
	}

	return &schema.Resource{
		CreateContext: write,
		ReadContext:   DefaultSystemRead(resSchema),
		UpdateContext: write,
		DeleteContext: DefaultSystemDelete(resSchema),
		CustomizeDiff: require726CustomizeDiff("tls_version"),

		Importer: &schema.ResourceImporter{
			StateContext: schema.ImportStatePassthroughContext,
		},

		Schema: resSchema,
	}
}
