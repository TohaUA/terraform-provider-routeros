package routeros

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// These menus hold one set of settings without an ID, so the text after the address in terraform import does not matter.
func TestImportSettingsAcceptsAnyID(t *testing.T) {
	tests := []struct {
		typeName, menu, id string
		settings           MikrotikItem
		config             map[string]any
	}{
		{
			typeName: "routeros_interface_wireless_cap", menu: "/interface/wireless/cap", id: "interface.wireless.cap",
			settings: MikrotikItem{
				".about": "", "bridge": "bridge1", "caps-man-addresses": "", "caps-man-certificate-common-names": "",
				"caps-man-names": "", "certificate": "none", "discovery-interfaces": "bridge1", "enabled": "true",
				"interfaces": "wlan1,wlan2", "lock-to-caps-man": "false", "requested-certificate": "", "static-virtual": "false",
			},
			config: map[string]any{
				"bridge": "bridge1", "discovery_interfaces": []tftypes.Value{testStringValue("bridge1")}, "enabled": true,
				"interfaces": []tftypes.Value{testStringValue("wlan1"), testStringValue("wlan2")},
			},
		},
		{
			typeName: "routeros_ip_neighbor_discovery_settings", menu: "/ip/neighbor/discovery-settings", id: "ip.neighbor.discovery-settings",
			settings: MikrotikItem{
				"discover-interface-list": "LAN", "lldp-med-net-policy-vlan": "disabled", "mode": "tx-and-rx", "protocol": "cdp,lldp,mndp",
			},
			config: map[string]any{
				"discover_interface_list": "LAN",
				"protocol":                []tftypes.Value{testStringValue("cdp"), testStringValue("lldp"), testStringValue("mndp")},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.typeName, func(t *testing.T) {
			testTransports(t, func(t *testing.T, transport string) {
				tf := newTestTerraform(t, transport, NewProvider(), map[string][]MikrotikItem{tc.menu: {tc.settings}})

				// "*0" is what the documentation asked for before.
				for _, id := range []string{".", "settings", "name=settings", "*0", "*1"} {
					imported, diags := tf.importState(tc.typeName, id, nil)
					if diags != "" {
						t.Errorf("import with the ID %q: %s", id, diags)
						continue
					}
					read := tf.read(tc.typeName, imported.State, imported.Identity, imported.Private)
					state := testInstance{state: read.NewState, identity: read.NewIdentity, private: read.Private}
					if got := tf.id(tc.typeName, state); got != tc.id {
						t.Errorf("import with the ID %q: id = %q, want %q", id, got, tc.id)
					}

					// Terraform proposes the configuration, plus the prior value of a computed attribute.
					config := testProviderConfigValue(t, tf.schemas.ResourceSchemas[tc.typeName], tc.config)
					prior := tf.attributes(state.state, tf.stateType(tc.typeName))
					var proposed map[string]tftypes.Value
					if err := config.As(&proposed); err != nil {
						t.Fatal(err)
					}
					for _, attribute := range tf.schemas.ResourceSchemas[tc.typeName].Block.Attributes {
						if attribute.Computed && proposed[attribute.Name].IsNull() {
							proposed[attribute.Name] = prior[attribute.Name]
						}
					}
					planned := tf.plan(tc.typeName, state, tf.object(tc.typeName, proposed), tf.encode(config))
					for name, value := range tf.attributes(planned.PlannedState, tf.stateType(tc.typeName)) {
						if !value.Equal(prior[name]) {
							t.Errorf("import with the ID %q: the plan changes %s from %s to %s", id, name, prior[name], value)
						}
					}
				}
			})
		})
	}
}
