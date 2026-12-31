package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

/*
  {
    ".id": "*1",
    "RSA":"true",
    "bits":"2048",
	"fingerprint": "SHA256:ABCD..."
    "key-owner":"admin",
    "key-type":"rsa",
    "user":"admin"
  }
*/

// https://manual.mikrotik.com/docs/cli-reference/user/ssh-keys/
func ResourceUserSshKeys() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/user/ssh-keys"),
		MetaId:           PropId(Id),
		MetaTransformSet: PropTransformSet("rsa: RSA"),

		"user": {
			Type:        schema.TypeString,
			Required:    true,
			ForceNew:    true, // RouterOS has no command to change a key
			Description: "username to which the SSH key is assigned. A change replaces the key.",
		},
		KeyComment: {
			Type:        schema.TypeString,
			Optional:    true,
			ForceNew:    true,
			Description: "Comment of the key. A change replaces the key.",
		},
		"info": {
			Type:             schema.TypeString,
			Optional:         true,
			ForceNew:         true,
			Description:      "Free-text label for the key.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"key": {
			Type:        schema.TypeString,
			Required:    true,
			ForceNew:    true,
			Sensitive:   true,
			Description: "Public key in the OpenSSH single-line format, for example `ssh-ed25519 AAAA...`. PEM blocks are not accepted.",
		},
		"rsa": {
			Type:        schema.TypeBool,
			Computed:    true,
			Description: "key type is rsa",
		},
		"bits": {
			Type:        schema.TypeInt,
			Computed:    true,
			Description: "key length",
		},
		"key_type": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "key type",
		},
		"key_owner": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "SSH key owner",
		},
		"fingerprint": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "SSH key fingerprint",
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
