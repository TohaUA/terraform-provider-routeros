// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package routeros

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/macboot"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

func TestDatasourceMNDPNeighborsSchemaAndRead(t *testing.T) {
	if err := providerOnSDK(Provider()).InternalValidate(); err != nil {
		t.Fatalf("Provider().InternalValidate() failed: %v", err)
	}

	ds := DatasourceMNDPNeighbors()
	if _, ok := Provider().DataSourcesMap["routeros_mndp_neighbors"]; !ok {
		t.Fatalf("routeros_mndp_neighbors not registered in DataSourcesMap")
	}

	origDiscover := discoverMNDPFunc
	defer func() { discoverMNDPFunc = origDiscover }()

	discoverMNDPFunc = func(_ context.Context, opts macboot.DiscoverOptions) ([]macboot.MNDPNeighbor, error) {
		if opts.Interface != "eth1" {
			t.Fatalf("expected interface eth1, got %q", opts.Interface)
		}
		if opts.Timeout != 3*time.Second {
			t.Fatalf("expected timeout 3s, got %s", opts.Timeout)
		}
		return []macboot.MNDPNeighbor{
			{
				MACAddress:    "54:05:AB:01:02:03",
				Identity:      "MikroTik",
				Version:       "7.25.2 (stable)",
				Platform:      "MikroTik",
				UptimeSeconds: 42,
				SoftwareID:    "SOFT-1234",
				Board:         "CHR",
				Unpack:        1,
				IPv6Address:   "fe80::1",
				InterfaceName: "ether2",
				IPv4Address:   "",
				SourceIP:      "0.0.0.0",
			},
		}, nil
	}

	d := schema.TestResourceDataRaw(t, ds.Schema, map[string]interface{}{
		"interface": "eth1",
		"timeout":   "3s",
	})
	diags := ds.ReadContext(context.Background(), d, &unconfiguredClient{})
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %+v", diags)
	}
	if d.Id() != "mndp:eth1" {
		t.Fatalf("Id = %q, want mndp:eth1", d.Id())
	}

	neighbors := d.Get("neighbors").([]interface{})
	if len(neighbors) != 1 {
		t.Fatalf("expected 1 neighbor, got %d", len(neighbors))
	}
	first := neighbors[0].(map[string]interface{})
	if first["mac_address"] != "54:05:AB:01:02:03" || first["board"] != "CHR" || first["uptime_seconds"] != 42 {
		t.Fatalf("unexpected neighbor map: %+v", first)
	}
}

func TestDatasourceMNDPNeighborsValidation(t *testing.T) {
	ds := DatasourceMNDPNeighbors()
	vf := ds.Schema["timeout"].ValidateFunc
	if _, errs := vf("not-a-duration", "timeout"); len(errs) == 0 {
		t.Fatalf("expected validation error for invalid timeout")
	}
	if _, errs := vf("-1s", "timeout"); len(errs) == 0 {
		t.Fatalf("expected validation error for negative timeout")
	}
	if _, errs := vf("5s", "timeout"); len(errs) != 0 {
		t.Fatalf("unexpected validation error for valid timeout: %+v", errs)
	}
}

func TestDatasourceMNDPNeighborsWithoutHostURL(t *testing.T) {
	testClearProviderEnv(t)
	origDiscover := discoverMNDPFunc
	defer func() { discoverMNDPFunc = origDiscover }()
	var interfaces []string
	discoverMNDPFunc = func(_ context.Context, opts macboot.DiscoverOptions) ([]macboot.MNDPNeighbor, error) {
		interfaces = append(interfaces, opts.Interface)
		return nil, nil
	}

	server := testMuxServer(t, NewProvider())
	if diags := testConfigureServer(t, server, nil); len(diags) != 0 {
		t.Fatalf("ConfigureProvider() returned diagnostics: %+v", diags[0])
	}
	config, _ := testDynamicObject(t, testProviderSchema(t, server).DataSourceSchemas["routeros_mndp_neighbors"], map[string]any{"interface": "eth1"})
	resp, err := server.ReadDataSource(context.Background(), &tfprotov6.ReadDataSourceRequest{TypeName: "routeros_mndp_neighbors", Config: &config})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Diagnostics) != 0 || len(interfaces) != 1 || interfaces[0] != "eth1" {
		t.Errorf("diagnostics = %s, discoveries on %v, want one on eth1", testDiagnosticText(resp.Diagnostics), interfaces)
	}
}

func TestAccDatasourceMNDPNeighbors(t *testing.T) {
	iface := testAccL2PreCheck(t)
	mac := testAccL2Env(t, "ROS_L2_MAC")
	testClearProviderEnv(t)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: fmt.Sprintf(`
provider "routeros" {}

data "routeros_mndp_neighbors" "test" {
  interface = %q
}
`, iface),
			Check: resource.TestCheckTypeSetElemNestedAttrs("data.routeros_mndp_neighbors.test", "neighbors.*", map[string]string{
				"mac_address": mac,
			}),
		}},
	})
}
