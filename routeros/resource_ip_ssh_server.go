package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
{
  "allow-none-crypto": "false",
  "always-allow-password-login": "false",
  "forwarding-enabled": "no",
  "host-key-size": "2048",
  "strong-crypto": "false"
}

RouterOS 7.24 drops `always-allow-password-login` and `allow-none-crypto` and reports instead:
{
  "ciphers": "auto",
  "forwarding-enabled": "no",
  "host-key-size": "2048",
  "host-key-type": "rsa",
  "password-authentication": "yes-if-no-key",
  "publickey-authentication-options": "none",
  "strong-crypto": "true"
}
*/

// https://manual.mikrotik.com/docs/cli-reference/ip/ssh/
func ResourceIpSSHServer() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/ip/ssh"),
		MetaId:           PropId(Id),

		"ciphers": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Allow to configure SSH ciphers.",
			ValidateFunc:     validation.StringInSlice([]string{"3des-cbc", "aes-cbc", "aes-ctr", "aes-gcm", "auto"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"forwarding_enabled": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Allows to control which SSH forwarding method to allow:" +
				"\n  * no - SSH forwarding is disabled;" +
				"\n  * local - Allow SSH clients to originate connections from the server(router), this setting controls also dynamic forwarding;" +
				"\n  * remote - Allow SSH clients to listen on the server(router) and forward incoming connections;" +
				"\n  * both - Allow both local and remote forwarding methods.",
			ValidateFunc:     validation.StringInSlice([]string{"both", "local", "no", "remote"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"host_key_size": {
			Type:             schema.TypeInt,
			Optional:         true,
			Description:      "RSA key size when host key is being regenerated.",
			ValidateFunc:     validation.IntInSlice([]int{1024, 1536, 2048, 4096, 8192}),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"host_key_type": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Select host key type.",
			ValidateFunc:     validation.StringInSlice([]string{"rsa", "ed25519"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"password_authentication": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Whether a password login is accepted at all:" +
				"\n  * no - password login is refused, only public key authentication is left;" +
				"\n  * yes - a password login is always accepted;" +
				"\n  * yes-if-no-key - a password login is accepted only for users that have no public key " +
				"configured (the default).",
			ValidateFunc:     validation.StringInSlice([]string{"no", "yes", "yes-if-no-key"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"publickey_authentication_options": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Sets public key authentication options." +
				"\nThe touch-required option causes public key authentication using a FIDO authenticator " +
				"algorithm to always require the signature to attest that a physically present user explicitly " +
				"confirmed the authentication (usually by touching the authenticator)." +
				"\nThe verify-required option requires a FIDO key signature attest that the user was verified, e.g. via a PIN.",
			ValidateFunc:     validation.StringInSlice([]string{"none", "touch-required", "verify-required"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"strong_crypto": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "Use stronger encryption.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
	}

	addAPI725Fields(resSchema)
	resSchema["host_key_fingerprint"] = computedWhen(resSchema["host_key_fingerprint"], "host_key_size", "host_key_type")
	return &schema.Resource{
		CreateContext: DefaultSystemCreate(resSchema),
		ReadContext:   DefaultSystemRead(resSchema),
		UpdateContext: DefaultSystemUpdate(resSchema),
		DeleteContext: DefaultSystemDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: schema.ImportStatePassthroughContext,
		},

		Schema: resSchema,
	}
}
