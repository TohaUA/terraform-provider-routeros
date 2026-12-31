package routeros

import (
	"bytes"
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/mdp/qrterminal/v3"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

const testDatasourceWiFiEasyConnect = "data.routeros_wifi_easy_connect.test"

func TestAccDatasourceWiFiEasyConnectTest_basic(t *testing.T) {
	t.Run("QR Code", func(t *testing.T) {
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
			Steps: []resource.TestStep{
				{
					Config: testAccDatasourceWiFiEasyConnectConfig(),
					Check: resource.ComposeTestCheckFunc(
						testResourcePrimaryInstanceId(testDatasourceWiFiEasyConnect),
						resource.TestCheckResourceAttrSet(testDatasourceWiFiEasyConnect, "qr_code"),
					),
				},
			},
		})

	})
}

// easyConnectID reads the data source with raw and returns the ID it sets.
func easyConnectID(t *testing.T, raw map[string]interface{}) string {
	t.Helper()
	d := schema.TestResourceDataRaw(t, DatasourceWiFiEasyConnect().Schema, raw)
	if diags := datasourceQRGenerate(context.Background(), d, nil); diags.HasError() {
		t.Fatalf("datasourceQRGenerate returned %v", diags)
	}
	if d.Id() == "" {
		t.Fatal("datasourceQRGenerate set no ID")
	}
	return d.Id()
}

// The ID lands in the state and plan output unredacted, so it must not be
// derived from the password: a hash of the WIFI: string can be brute-forced
// offline back to the password.
func TestWifiEasyConnectIDDoesNotDependOnPassword(t *testing.T) {
	// sha1("WIFI:T:WPA2;P:password12345;S:test;;"), the ID the data source used to set
	// for the acceptance test configuration below.
	const passwordHash = "7f2303a727c5894033d46f436811373ec7457f62"

	first := easyConnectID(t, map[string]interface{}{"type": "WPA2", "ssid": "test", "password": "password12345"})
	second := easyConnectID(t, map[string]interface{}{"type": "WPA2", "ssid": "test", "password": "another-password"})

	if first != second {
		t.Errorf("the ID changes with the password: %q vs %q", first, second)
	}
	if first == passwordHash {
		t.Errorf("the ID is the SHA-1 of the WIFI: string carrying the password: %q", first)
	}
	if other := easyConnectID(t, map[string]interface{}{"type": "WPA2", "ssid": "other", "password": "password12345"}); other == first {
		t.Errorf("two SSIDs share the ID %q", first)
	}
	if other := easyConnectID(t, map[string]interface{}{"type": "WEP", "ssid": "test", "password": "password12345"}); other == first {
		t.Errorf("two types share the ID %q", first)
	}
}

// The text follows https://github.com/zxing/zxing/wiki/Barcode-Contents#wi-fi-network-config-android-ios-11
func TestWifiEasyConnectText(t *testing.T) {
	for name, tc := range map[string]struct {
		config map[string]any
		want   string
	}{
		"default type": {map[string]any{"ssid": "test", "password": "password12345"}, `WIFI:T:WPA;P:password12345;S:test;;`},
		"WPA2":         {map[string]any{"type": "WPA2", "ssid": "test", "password": "password12345"}, `WIFI:T:WPA2;P:password12345;S:test;;`},
		"hidden":       {map[string]any{"type": "WEP", "ssid": "test", "password": "12345", "hidden": true}, `WIFI:T:WEP;P:12345;S:test;H:true;;`},
		"escaped":      {map[string]any{"ssid": `a;b,c`, "password": `d"e:f\g`}, `WIFI:T:WPA;P:d\"e\:f\\g;S:a\;b\,c;;`},
		"no password":  {map[string]any{"type": "nopass", "ssid": "test", "password": ""}, `WIFI:S:test;;`},
		"nopass leaves the password out": {
			map[string]any{"type": "nopass", "ssid": "test", "password": "password12345"}, `WIFI:S:test;;`,
		},
		"EAP": {
			map[string]any{
				"type": "WPA2-EAP", "ssid": "test", "password": "password12345", "eap_method": "TTLS",
				"eap_identity": "user", "eap_phase2": "MSCHAPV2", "eap_anonymous": true, "hidden": true,
			},
			`WIFI:T:WPA2-EAP;E:TTLS;I:user;PH2:MSCHAPV2;A:anon;P:password12345;S:test;H:true;;`,
		},
		"EAP escaped": {
			map[string]any{
				"type": "WPA2-EAP", "ssid": `a;b`, "password": `p;w\d`, "eap_identity": `corp\user,"x":y`, "eap_phase2": `P;2`,
			},
			`WIFI:T:WPA2-EAP;I:corp\\user\,\"x\"\:y;PH2:P\;2;P:p\;w\\d;S:a\;b;;`,
		},
		"EAP without the optional fields": {
			map[string]any{"type": "WPA2-EAP", "ssid": "test", "password": "password12345"}, `WIFI:T:WPA2-EAP;P:password12345;S:test;;`,
		},
		"EAP without a password": {
			map[string]any{"type": "WPA2-EAP", "ssid": "test", "password": "", "eap_identity": "user"}, `WIFI:T:WPA2-EAP;I:user;S:test;;`,
		},
		"EAP arguments with another type": {
			map[string]any{"type": "WPA2", "ssid": "test", "password": "password12345", "eap_identity": "user", "eap_anonymous": true},
			`WIFI:T:WPA2;P:password12345;S:test;;`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := schema.TestResourceDataRaw(t, DatasourceWiFiEasyConnect().Schema, tc.config)
			if diags := datasourceQRGenerate(context.Background(), d, nil); diags.HasError() {
				t.Fatalf("datasourceQRGenerate returned %v", diags)
			}
			want := bytes.NewBuffer(nil)
			qrterminal.GenerateWithConfig(tc.want, qrterminal.Config{
				Writer: want, Level: qrterminal.L, QuietZone: 1, BlackChar: qrterminal.BLACK, WhiteChar: qrterminal.WHITE,
			})
			if d.Get("qr_code") != want.String() {
				t.Errorf("the QR code does not hold %s", tc.want)
			}
		})
	}
}

func TestWifiEasyConnectEAPIDDoesNotDependOnPassword(t *testing.T) {
	id := func(password string) string {
		return easyConnectID(t, map[string]any{"type": "WPA2-EAP", "ssid": "test", "password": password, "eap_identity": "user"})
	}
	if id("password12345") != id("another-password") {
		t.Error("the ID changes with the password")
	}
}

func TestWifiEasyConnectDefaultTypeIsValid(t *testing.T) {
	s := DatasourceWiFiEasyConnect().Schema["type"]
	def, ok := s.Default.(string)
	if !ok {
		t.Fatalf("type has no string default: %#v", s.Default)
	}
	if s.ValidateFunc == nil {
		t.Fatal("type has no ValidateFunc")
	}
	if _, errs := s.ValidateFunc(def, "type"); len(errs) > 0 {
		t.Errorf("the default type %q fails its own validation: %v", def, errs)
	}
}

func testAccDatasourceWiFiEasyConnectConfig() string {
	return providerConfig + `

data "routeros_wifi_easy_connect" "test" {
  type     = "WPA2"
  ssid     = "test"
  password = "password12345"
}
`
}
