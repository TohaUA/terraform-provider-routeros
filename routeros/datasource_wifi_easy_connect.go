package routeros

import (
	"bytes"
	"context"
	"crypto/sha1"
	"fmt"
	"regexp"

	"github.com/mdp/qrterminal/v3"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

func DatasourceWiFiEasyConnect() *schema.Resource {
	return &schema.Resource{
		ReadContext: datasourceQRGenerate,
		Schema: map[string]*schema.Schema{
			"type": {
				Type:         schema.TypeString,
				Optional:     true,
				Description:  "Authentication type: WEP, WPA, WPA2, WPA2-EAP, or nopass for no password. Defaults to WPA.",
				Default:      "WPA",
				ValidateFunc: validation.StringInSlice([]string{"WEP", "WPA", "WPA2", "WPA2-EAP", "nopass"}, false),
			},
			"ssid": {
				Type:     schema.TypeString,
				Required: true,
				Description: "Network SSID, without additional quotes: the provider escapes special characters, so " +
					"double quotes become a part of the name.",
			},
			"password": {
				Type:        schema.TypeString,
				Required:    true,
				Sensitive:   true,
				Description: "Password, without additional quotes. Use an empty string when type is nopass.",
			},
			"hidden": {
				Type:        schema.TypeBool,
				Optional:    true,
				Description: "True if the network SSID is hidden.",
			},
			"eap_method": {
				Type:         schema.TypeString,
				Optional:     true,
				Description:  "(WPA2-EAP only) EAP method, like TTLS or PWD.",
				ValidateFunc: validation.StringInSlice([]string{"TTLS", "PWD"}, false),
			},
			"eap_anonymous": {
				Type:        schema.TypeBool,
				Optional:    true,
				Description: "(WPA2-EAP only) True to use the anonymous identity `anon`.",
			},
			"eap_identity": {
				Type:        schema.TypeString,
				Optional:    true,
				Description: "(WPA2-EAP only) Identity.",
			},
			"eap_phase2": {
				Type:        schema.TypeString,
				Optional:    true,
				Description: "(WPA2-EAP only) Phase 2 method, like `MSCHAPV2`",
			},
			"qr_code": {
				Type:        schema.TypeString,
				Sensitive:   true,
				Computed:    true,
				Description: "QR Code",
			},
		},
	}
}

var mecardEscape = regexp.MustCompile(`([;,":\\])`)

// wifiURI returns the text of the QR code in the format of ZXing:
// https://github.com/zxing/zxing/wiki/Barcode-Contents#wi-fi-network-config-android-ios-11
func wifiURI(d *schema.ResourceData) string {
	text := "WIFI:"
	add := func(field, value string) {
		if value != "" {
			text += field + ":" + mecardEscape.ReplaceAllString(value, "\\$1") + ";"
		}
	}

	if authType := d.Get("type").(string); authType != "nopass" {
		add("T", authType)
		if authType == "WPA2-EAP" {
			add("E", d.Get("eap_method").(string))
			add("I", d.Get("eap_identity").(string))
			add("PH2", d.Get("eap_phase2").(string))
			if d.Get("eap_anonymous").(bool) {
				add("A", "anon")
			}
		}
		add("P", d.Get("password").(string))
	}
	add("S", d.Get("ssid").(string))
	if d.Get("hidden").(bool) {
		add("H", "true")
	}

	return text + ";"
}

func datasourceQRGenerate(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	// The ID is shown unredacted in the plan and the state, so it is derived from the
	// network identity only. A hash of the text in the QR code would carry the password (P:) and could be
	// brute-forced offline.
	id := fmt.Sprintf("T:%v;S:%v;",
		d.Get("type").(string),
		mecardEscape.ReplaceAllString(d.Get("ssid").(string), "\\$1"),
	)
	d.SetId(fmt.Sprintf("%x", sha1.Sum([]byte(id))))

	buf := bytes.NewBuffer(nil)
	qrterminal.GenerateWithConfig(wifiURI(d), qrterminal.Config{
		Writer:    buf,
		Level:     qrterminal.L,
		QuietZone: 1,
		BlackChar: qrterminal.BLACK,
		WhiteChar: qrterminal.WHITE,
	})
	d.Set("qr_code", buf.String())

	return nil
}
