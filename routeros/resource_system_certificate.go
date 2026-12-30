package routeros

import (
	"context"
	"fmt"
	"maps"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/go-uuid"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
  {
    ".id": "*1",
    "akid": "",
    "authority": "true",
    "common-name": "MyRouter",
    "crl": "false",
    "days-valid": "3650",
    "digest-algorithm": "sha256",
    "expires-after": "519w4d15h28m25s",
    "fingerprint": "ad9b324e93dee5135d2f6292480b78a5e00ae7ab44bf082b10cb1947993793c7",
    "invalid-after": "mar/10/2033 17:57:09",
    "invalid-before": "mar/13/2023 17:57:09",
    "key-size": "2048",
    "key-type": "rsa",
    "key-usage": "key-cert-sign,crl-sign",
    "name": "root-cert",
    "private-key": "true",
    "serial-number": "21B9F571B54195D3",
    "skid": "c90ec1a6d381b97bfa6b2c2c5c3ee81cf80ea729",
    "smart-card-key": "false",
    "subject-alt-name": "",
    "trust-store": "all",
    "trusted": "true"
  }
*/

// https://manual.mikrotik.com/docs/cli-reference/certificate/
// https://manual.mikrotik.com/docs/authentication-authorization-accounting/certificates/
func ResourceSystemCertificate() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/certificate"),
		MetaId:           PropId(Id),
		MetaSkipFields:   PropSkipFields("import", "import_wo_version", "sign", "sign_via_scep", "cert_file_content", "key_file_content"),

		"authority": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"akid": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Authority Key Identifier.",
		},
		"ca": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"ca_crl_host": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"ca_fingerprint": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"challenge_password": {
			Type:        schema.TypeString,
			Computed:    true,
			Sensitive:   true,
			Description: "A challenge password for scep client.",
		},
		"common_name": {
			Type:             schema.TypeString,
			Required:         true,
			ForceNew:         true,
			Description:      "Common Name (e.g. server FQDN or YOUR name).",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"copy_from": {
			Type:        schema.TypeString,
			Optional:    true,
			ForceNew:    true,
			Description: "Existing certificate or template from which the values of the properties that are not set are taken.",
		},
		"country": {
			Type:             schema.TypeString,
			Optional:         true,
			ForceNew:         true,
			Description:      "Country Name (2 letter code).",
			ValidateFunc:     validation.StringLenBetween(2, 2),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"crl": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"days_valid": {
			Type:             schema.TypeInt,
			Optional:         true,
			ForceNew:         true,
			Description:      "Certificate lifetime.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"dsa": {
			Type:     schema.TypeBool,
			Computed: true,
		},
		"digest_algorithm": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Digest algorithm of the signature, for example `sha256`.",
		},
		"expired": {
			Type:        schema.TypeBool,
			Computed:    true,
			Description: "Set to true if certificate is expired.",
		},
		"expires_after": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"fingerprint": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"import": {
			Type:          schema.TypeList,
			Optional:      true,
			ForceNew:      true,
			ConflictsWith: []string{"sign", "sign_via_scep"},
			MaxItems:      1,
			Elem: &schema.Resource{
				Schema: map[string]*schema.Schema{
					"cert_file_content": {
						Type:        schema.TypeString,
						Optional:    true,
						ForceNew:    true,
						Description: "Certificate in PEM format.",
					},
					"cert_file_name": {
						Type:        schema.TypeString,
						Optional:    true,
						ForceNew:    true,
						Description: "Certificate file name that will be imported.",
					},
					"key_file_content": {
						Type:        schema.TypeString,
						Sensitive:   true,
						WriteOnly:   true,
						Optional:    true,
						Description: "Key in PEM format. This is a write-only attribute (not stored in plan or state); increment `import_wo_version` to replace and re-import.",
					},
					"key_file_name": {
						Type:        schema.TypeString,
						Optional:    true,
						ForceNew:    true,
						Description: "Key file name that will be imported.",
					},
					"passphrase": {
						Type:        schema.TypeString,
						Optional:    true,
						Sensitive:   true,
						WriteOnly:   true,
						Description: "File passphrase if there is such. This is a write-only attribute (not stored in plan or state); increment `import_wo_version` to replace and re-import.",
					},
				},
			},
		},
		"import_wo_version": PropWriteOnlyVersionForceNew("import"),
		"invalid_after": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "The date after which certificate wil be invalid.",
		},
		"invalid_before": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "The date before which certificate is invalid.",
		},
		"issued": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"issuer": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"key_type": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"key_size": {
			Type:     schema.TypeString,
			Optional: true,
			Computed: true,
			ForceNew: true,
			Description: "RSA key length or elliptic curve name. `secp256r1` is another name for `prime256v1` " +
				"that RouterOS accepts from 7.26; the router always reports `prime256v1`.",
			ValidateFunc: validation.StringInSlice([]string{"1024", "1536", "2048", "4096", "8192",
				"prime256v1", "secp256r1", "secp384r1", "secp521r1"}, false),
			// The router stores secp256r1 as prime256v1; without this the alias
			// would plan a replacement on every run.
			DiffSuppressFunc: func(_, old, new string, _ *schema.ResourceData) bool {
				return certificateCurve(old) == certificateCurve(new)
			},
		},
		"key_usage": {
			Type:        schema.TypeSet,
			Optional:    true,
			ForceNew:    true,
			Description: "Detailed key usage descriptions can be found in RFC 5280.",
			Elem: &schema.Schema{
				Type: schema.TypeString,
				ValidateFunc: validation.StringInSlice(
					[]string{
						"digital-signature",
						"content-commitment",
						"key-encipherment",
						"data-encipherment",
						"key-agreement",
						"key-cert-sign",
						"crl-sign",
						"encipher-only",
						"decipher-only",
						"dvcs",
						"server-gated-crypto",
						"ocsp-sign",
						"timestamp",
						"ipsec-user",
						"ipsec-tunnel",
						"ipsec-end-system",
						"email-protect",
						"code-sign",
						"tls-server",
						"tls-client",
					}, false)},
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"locality": {
			Type:             schema.TypeString,
			Optional:         true,
			ForceNew:         true,
			Description:      "Locality Name (eg, city).",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyName: PropName("Name of the certificate. Name can be edited."),
		"organization": {
			Type:             schema.TypeString,
			Optional:         true,
			ForceNew:         true,
			Description:      "Organization Name (eg, company)",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"private_key": {
			Type:     schema.TypeBool,
			Computed: true,
		},
		"req_fingerprint": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"revoked": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"scep_url": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"serial_number": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"sign": {
			Type:          schema.TypeSet,
			Optional:      true,
			ForceNew:      true,
			ConflictsWith: []string{"sign_via_scep"},
			Elem: &schema.Resource{
				Schema: map[string]*schema.Schema{
					"ca": {
						Type:        schema.TypeString,
						Optional:    true,
						ForceNew:    true,
						Description: "Which CA to use if signing issued certificates.",
					},
					"ca_crl_host": {
						Type:        schema.TypeString,
						Optional:    true,
						ForceNew:    true,
						Description: "CRL host if issuing CA certificate.",
					},
					// "ca_on_smart_card": {
					// 	Type:        schema.TypeString,
					// 	Optional:    true,
					// 	Description: "",
					// },
					// We do not change the name of the certificate after signing so that there is non empty plan.
					// "name": {
					// 	Type:        schema.TypeString,
					// 	Optional:    true,
					// 	Description: "What name to assign to issued certificate.",
					// },
				},
			},
		},
		"sign_via_scep": {
			Type:          schema.TypeSet,
			Optional:      true,
			ForceNew:      true,
			ConflictsWith: []string{"sign"},
			Elem: &schema.Resource{
				Schema: map[string]*schema.Schema{
					"scep_url": {
						Type:         schema.TypeString,
						Required:     true,
						ForceNew:     true,
						ValidateFunc: validation.IsURLWithScheme([]string{"http"}),
						Description:  "HTTP URL to the SCEP server.",
					},
					"challenge_password": {
						Type:        schema.TypeString,
						Optional:    true,
						Sensitive:   true,
						ForceNew:    true,
						Description: "A challenge password.",
					},
					"ca_identity": {
						Type:        schema.TypeString,
						Optional:    true,
						ForceNew:    true,
						Description: "SCEP CA identity.",
					},
					"on_smart_card": {
						Type:        schema.TypeBool,
						Optional:    true,
						ForceNew:    true,
						Description: "Whether to store a private key on smart card if hardware supports it.",
					},
					"refresh": {
						Type:        schema.TypeBool,
						Optional:    true,
						Default:     true,
						ForceNew:    true,
						Description: "Check certificate expiration and refresh it if expired.",
					},
				},
			},
		},
		"skid": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Subject Key Identifier.",
		},
		"smart_card_key": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"state": {
			Type:             schema.TypeString,
			Optional:         true,
			ForceNew:         true,
			Description:      "State or Province Name (full name).",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"status": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Shows current status of scep client.",
		},
		"subject_alt_name": {
			Type:             schema.TypeString,
			Optional:         true,
			ForceNew:         true,
			Description:      "SANs (subject alternative names).",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"trust_store": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Specify the service which can use a specific certificate for certificate verification or " +
				"trust-chain creation (www, sstp); `all` (the default) offers the certificate to every service. " +
				"The accepted service names follow the MikroTik Certificates manual, which documents a single value; " +
				"the provider also accepts a comma separated list for forward compatibility. Reported by RouterOS 7.2x " +
				"alongside `trusted`, which stays the flag that puts the certificate in the trusted chain at all.",
			ValidateDiagFunc: ValidationMultiValInSlice([]string{"all", "api", "capsman", "container", "dns",
				"dot1x", "email", "fetch", "ipsec", "logging", "lora", "mqtt", "netwatch", "openflow", "ovpn",
				"radius", "sstp", "tr069", "userman", "wiliot", "wpa-eap", "www"}, false, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"trusted": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "If set to yes certificate is included 'in trusted certificate chain'.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"unit": {
			Type:             schema.TypeString,
			Optional:         true,
			ForceNew:         true,
			Description:      "Organizational Unit Name (eg, section).",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
	}

	certImport := func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		var certName string

		bl := map[string]interface{}{
			"cert_file_content": "",
			"cert_file_name":    "",
			"key_file_content":  "",
			"key_file_name":     "",
			"passphrase":        "",
		}
		if list, ok := d.Get("import").([]interface{}); ok && len(list) > 0 && list[0] != nil {
			maps.Copy(bl, list[0].(map[string]interface{}))
		}
		if rawImport := rawConfigAttr(d.GetRawConfig(), "import"); !rawImport.IsNull() && rawImport.IsKnown() && rawImport.LengthInt() > 0 {
			rawBlock := rawImport.AsValueSlice()[0]
			for _, field := range []string{"cert_file_content", "cert_file_name", "key_file_content", "key_file_name", "passphrase"} {
				if v := rawConfigAttr(rawBlock, field); !v.IsNull() && v.IsKnown() && v.Type() == cty.String {
					bl[field] = v.AsString()
				}
			}
		}

		var resUrl = &URL{Path: resSchema[MetaResourcePath].Default.(string)}
		if m.(Client).GetTransport() == TransportREST {
			resUrl.Path += "/import"
		}

		if data, _ := bl["cert_file_content"].(string); data != "" {
			// Validation
			if name, _ := bl["cert_file_name"].(string); name != "" {
				return diag.Errorf("%q: conflicts with %s", "cert_file_content", "cert_file_name")
			}

			name, err := uuid.GenerateUUID()
			if err != nil {
				return diag.FromErr(err)
			}

			certFileId, diags := fileCreate(ctx, name, data, m)
			if diags != nil {
				return diags
			}

			ColorizedDebug(ctx, fmt.Sprintf("The certificate has been placed on file '%v'", name))

			bl["cert_file_name"] = name

			defer func() {
				diags = fileDelete(ctx, certFileId, m)
				if diags != nil {
					ColorizedMessage(ctx, ERROR, "Certificate file deletion error", map[string]interface{}{"diags": diags})
				}
			}()
		}

		if data, _ := bl["key_file_content"].(string); data != "" {
			// Validation
			if name, _ := bl["key_file_name"].(string); name != "" {
				return diag.Errorf("%q: conflicts with %s", "key_file_content", "key_file_name")
			}

			name, err := uuid.GenerateUUID()
			if err != nil {
				return diag.FromErr(err)
			}

			bl["key_file_name"] = name

			keyFileId, diags := fileCreate(ctx, name, data, m)
			if diags != nil {
				// The device may have written the key without returning its ID.
				fileDeleteByNameBestEffort(ctx, name, m)
				return diags
			}

			ColorizedDebug(ctx, fmt.Sprintf("The private key has been placed on file '%v'", name))

			// RouterOS deletes the file itself after a successful import, but keeps it when
			// the certificate or the key import fails. Remove it on every path so that the
			// private key is never left on router storage.
			// https://github.com/terraform-routeros/terraform-provider-routeros/issues/660
			defer fileDeleteBestEffort(ctx, keyFileId, m)
		}

		params := MikrotikItem{KeyName: d.Get(KeyName).(string), "file-name": bl["cert_file_name"].(string)}
		if passwd, _ := bl["passphrase"].(string); passwd != "" {
			params["passphrase"] = passwd
		}

		// Import certificate
		err := m.(Client).SendRequest(crudImport, resUrl, params, nil)
		if err != nil {
			return diag.FromErr(err)
		}

		if keyFile, _ := bl["key_file_name"].(string); keyFile != "" {
			params = MikrotikItem{KeyName: d.Get(KeyName).(string), "file-name": keyFile}
			if passwd, _ := bl["passphrase"].(string); passwd != "" {
				params["passphrase"] = passwd
			}

			// Import key
			err := m.(Client).SendRequest(crudImport, resUrl, params, nil)
			if err != nil {
				return diag.FromErr(err)
			}
		}

		res, err := ReadItemsFiltered([]string{"name=" + d.Get(KeyName).(string)},
			resSchema[MetaResourcePath].Default.(string), m.(Client))
		if err != nil {
			return diag.FromErr(err)
		}

		switch len(*res) {
		case 0:
			return diag.Errorf("resource not found: name=%v", certName)
		case 1:
			retId, ok := (*res)[0][Id.String()]
			if !ok {
				return diag.Errorf("attribute %v not found in the response", Id.String())
			}
			d.SetId(retId)
		default:
			return diag.Errorf("more than one resource found: name=%v", certName)
		}

		// The import command only carries the file and its passphrase, so the certificate
		// lands with the device defaults: trust-store=all offers it to every service.
		// Apply the settings the configuration declares before reading it back, otherwise
		// they are only converged by a second apply.
		if item := certImportSettings(resSchema, d); len(item) > 0 {
			if _, err := UpdateItem(&ItemId{Id, d.Id()}, resSchema[MetaResourcePath].Default.(string), item, m.(Client)); err != nil {
				return diag.FromErr(err)
			}
		}

		return ResourceRead(ctx, resSchema, d, m)
	}

	resCreate := func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		var diags diag.Diagnostics
		var cmdBlock any // User config for certificate signing
		var crudMethod crudMethod
		var command string // MikroTik command to sign certificate
		var ok bool

		_, hasImport := d.GetOk("import")
		if !hasImport {
			if rawImport := rawConfigAttr(d.GetRawConfig(), "import"); !rawImport.IsNull() && rawImport.IsKnown() && rawImport.LengthInt() > 0 {
				hasImport = true
			}
		}

		if !hasImport {
			// Run DefaultCreate.
			diags = ResourceCreate(ctx, resSchema, d, m)
			if diags.HasError() {
				return diags
			}
		}

		var params MikrotikItem // Parameters for MikroTik command

		if cmdBlock, ok = d.GetOk("sign"); ok {
			// {"number":"*54", ca: "Test-CA"}
			params = MikrotikItem{"number": d.Id()}
			crudMethod = crudSign
			// https://router/rest/certificate/sign
			command = "/sign"
		} else if cmdBlock, ok = d.GetOk("sign_via_scep"); ok {
			params = MikrotikItem{"template": d.Get("name").(string)}
			crudMethod = crudSignViaScep
			// https://router/rest/certificate/add-scep
			command = "/add-scep"
		} else if hasImport {
			return certImport(ctx, d, m)
		} else {
			return diags
		}

		// []interface{map[string]interface{...}}
		for k, v := range cmdBlock.(*schema.Set).List()[0].(map[string]interface{}) {
			k = SnakeToKebab(k)
			switch v := v.(type) {
			case string:
				if v == "" {
					continue
				}
				params[k] = v
			case bool:
				params[k] = BoolToMikrotikJSON(v)
			default:
				panic("ResourceSystemCertificate resCreate: unhandled type switch")
			}
		}

		var resUrl = &URL{
			Path: resSchema[MetaResourcePath].Default.(string),
		}
		if m.(Client).GetTransport() == TransportREST {
			resUrl.Path += command
		}

		err := m.(Client).SendRequest(crudMethod, resUrl, params, nil)
		if err != nil {
			return diag.FromErr(err)
		}

		return ResourceRead(ctx, resSchema, d, m)
	}

	resDelete := func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		// {"number":"*54"}
		item := MikrotikItem{"numbers": d.Id()}

		var resUrl = &URL{
			Path: resSchema[MetaResourcePath].Default.(string),
		}
		var method crudMethod = crudRemove
		if d.InState("ca") {
			// Not Root CA.
			method = crudRevoke
		}

		if m.(Client).GetTransport() == TransportREST {
			if d.InState("ca") {
				// Not Root CA.
				resUrl.Path += "/issued-revoke"
			} else {
				// Root CA.
				resUrl.Path += "/remove"
			}
		}

		err := m.(Client).SendRequest(method, resUrl, item, nil)
		if err != nil {
			return diag.FromErr(err)
		}

		d.SetId("")
		return nil
	}

	return &schema.Resource{
		CreateContext: resCreate,
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: DefaultUpdate(resSchema),
		DeleteContext: resDelete,

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		CustomizeDiff: certificateCurveCustomizeDiff,

		Schema: resSchema,
	}
}

// certImportSettings builds the request that applies the top-level settings to a certificate
// right after it has been imported. Only the fields an in-place update can change (Optional and
// not ForceNew: trust_store, trusted) are candidates. The ForceNew template fields such as
// common_name describe the certificate the file brought in and cannot be set on it, and name is
// already sent with the import. The serializer drops every candidate the configuration does not
// declare, so an import that declares none of them yields an empty item and nothing is sent.
func certImportSettings(s map[string]*schema.Schema, d *schema.ResourceData) MikrotikItem {
	settable := make(map[string]*schema.Schema)
	for name, field := range s {
		// The metadata fields carry the resource path and id type the serializer needs.
		if reMetadataFields.MatchString(name) || (field.Optional && !field.ForceNew) {
			settable[name] = field
		}
	}

	item, _ := TerraformResourceDataToMikrotik(settable, d)
	return item
}
