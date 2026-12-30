package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
  {
    ".id": "*2",
    "addresses": "::/0",
    "authentication-password": "",
    "authentication-protocol": "MD5",
    "comment": "Comment",
    "default": "false",
    "disabled": "true",
    "encryption-password": "",
    "encryption-protocol": "DES",
    "name": "private",
    "read-access": "true",
    "security": "none",
    "write-access": "false"
  }
*/

// https://manual.mikrotik.com/docs/cli-reference/snmp/community/
func ResourceSNMPCommunity() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/snmp/community"),
		MetaId:           PropId(Id),

		"addresses": {
			Type:        schema.TypeSet,
			Optional:    true,
			Description: "Set of IP (v4 or v6) addresses or CIDR networks from which connections to SNMP server are allowed.",
			Elem: &schema.Schema{
				Type: schema.TypeString,
				ValidateFunc: validation.Any(
					validation.IsIPv4Address,
					validation.IsIPv6Address,
					validation.IsCIDRNetwork(0, 128),
				),
			},
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"authentication_password": {
			Type:        schema.TypeString,
			Optional:    true,
			Sensitive:   true,
			WriteOnly:   true,
			Description: "Password used to authenticate the connection to the server (SNMPv3). This is a write-only attribute (not stored in plan or state); increment `authentication_password_wo_version` to update it.",
		},
		"authentication_password_wo_version": PropWriteOnlyVersion("authentication_password"),
		"authentication_protocol": {
			Type:         schema.TypeString,
			Optional:     true,
			Default:      "MD5",
			Description:  "The protocol used for authentication (SNMPv3). SHA256, SHA384 and SHA512 require RouterOS 7.25.1 or later.",
			ValidateFunc: validation.StringInSlice([]string{"MD5", "SHA1", "SHA256", "SHA384", "SHA512"}, false),
		},
		KeyComment:  PropCommentRw,
		KeyDefault:  PropDefaultRo,
		KeyDisabled: PropDisabledRw,
		"encryption_password": {
			Type:        schema.TypeString,
			Optional:    true,
			Sensitive:   true,
			WriteOnly:   true,
			Description: "The password used for encryption (SNMPv3). This is a write-only attribute (not stored in plan or state); increment `encryption_password_wo_version` to update it.",
		},
		"encryption_password_wo_version": PropWriteOnlyVersion("encryption_password"),
		"encryption_protocol": {
			Type:     schema.TypeString,
			Optional: true,
			Default:  "DES",
			Description: "encryption protocol to be used to encrypt the communication (SNMPv3): " +
				"`DES` or `AES` (see rfc3826).",
			ValidateFunc: validation.StringInSlice([]string{"DES", "AES"}, false),
		},

		"name": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Community Name. For SNMPv1/v2c the name is the shared secret. It is not marked sensitive, " +
				"because it is also the identifier of the community and logs are redacted by attribute name, so it " +
				"appears in plan output, state and debug logs.",
		},
		"read_access": {
			Type:        schema.TypeBool,
			Optional:    true,
			Default:     true,
			Description: "Whether read access is enabled for this community.",
		},
		"security": {
			Type:         schema.TypeString,
			Optional:     true,
			Default:      "none",
			Description:  "Security features.",
			ValidateFunc: validation.StringInSlice([]string{"authorized", "none", "private"}, false),
		},
		"write_access": {
			Type:        schema.TypeBool,
			Optional:    true,
			Description: "Whether write access is enabled for this community.",
		},
	}

	addAPI725Fields(resSchema)
	return &schema.Resource{
		CreateContext: DefaultCreate(resSchema),
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: DefaultUpdate(resSchema),
		DeleteContext: DefaultDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema:        resSchema,
		SchemaVersion: 1,
	}
}
