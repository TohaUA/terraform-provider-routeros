package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
  {
    ".id": "*1",
    "allow": "true",
    "allow-rollover": "false",
    "disabled": "false",
	"hits": 0,
    "ip-addresses": "10.0.0.0/24",
    "read-only": "true",
    "real-filename": "/usb1/file.txt",
    "req-filename": "file.txt"
  }
*/

// ResourceIPTFTP https://manual.mikrotik.com/docs/cli-reference/ip/tftp/
func ResourceIpTFTP() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/ip/tftp"),
		MetaId:           PropId(Id),
		MetaSkipFields:   PropSkipFields("hits"),

		"allow": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "Allow connection.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"allow_overwrite": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "If `true`, overwriting the file is allowed.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"allow_rollover": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "If set, server will allow sequence number to roll over when " +
				"maximum value is reached. This is used to enable large " +
				"downloads using TFTP server.",
		},
		KeyDisabled: PropDisabledRw,
		"ip_addresses": {
			Type: schema.TypeSet,
			Elem: &schema.Schema{
				Type: schema.TypeString,
				ValidateFunc: validation.Any(
					validation.IsCIDR,
					validation.IsIPAddress,
				),
			},
			Optional: true,
			Description: "Range of IP addresses accepted as clients. " +
				"If empty `0.0.0.0/0` will be used.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"read_only": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "If set to `true`, clients can only read files: an upload fails with an error. Set it to `false` to " +
				"accept uploads.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"reading_window_size": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "TFTP Windowsize option value.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"real_filename": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "What the rule serves. If it is empty, the requested file is served. If it is a file, this file is " +
				"served for every matching request. If it is a folder, it is put in front of the requested name. Uploads " +
				"are written to the same place. References to parts of `req_filename`, such as `\\1`, are not supported.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"req_filename": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Requested filename as regular expression (regex) if field " +
				"is left empty it defaults to `.*`.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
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
