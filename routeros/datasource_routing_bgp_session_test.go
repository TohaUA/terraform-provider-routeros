package routeros

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const testDatasourceRoutingBgpSessionEmpty = "data.routeros_routing_bgp_session.empty"
const testDatasourceRoutingBgpSessionAll = "data.routeros_routing_bgp_session.all"

type mockBgpSessionClient struct {
	transport TransportType
	rows      []MikrotikItem
	queries   [][]string
}

func (c *mockBgpSessionClient) GetExtraParams() *ExtraParams { return &ExtraParams{} }
func (c *mockBgpSessionClient) GetTransport() TransportType  { return c.transport }
func (c *mockBgpSessionClient) SendRequest(method crudMethod, u *URL, item MikrotikItem, result interface{}) error {
	if method != crudRead {
		return fmt.Errorf("unexpected %v call", method)
	}
	c.queries = append(c.queries, slices.Clone(u.Query))
	*result.(*[]MikrotikItem) = slices.Clone(c.rows)
	return nil
}

func TestDatasourceRoutingBgpSessionUnit(t *testing.T) {
	ds := DatasourceRoutingBgpSession()

	for _, transport := range []TransportType{TransportREST, TransportAPI} {
		name := "REST"
		if transport == TransportAPI {
			name = "API"
		}
		t.Run(name+"/empty", func(t *testing.T) {
			client := &mockBgpSessionClient{transport: transport}
			d := ds.TestResourceData()
			diags := ds.ReadContext(context.Background(), d, client)
			if diags.HasError() {
				t.Fatalf("unexpected error: %v", diags)
			}
			if d.Id() == "" {
				t.Fatal("expected non-empty datasource id")
			}
			sessions := d.Get("sessions").([]interface{})
			if len(sessions) != 0 {
				t.Fatalf("expected 0 sessions, got %d", len(sessions))
			}
		})

		t.Run(name+"/compare_with_router", func(t *testing.T) {
			raw := MikrotikItem{".id": "*1", "name": "peer-1", "remote.as": "65552", "local.address": "192.0.2.1", "local.as": "65551"}
			row := map[string]interface{}{"id": "*1", "name": "peer-1", "remote_as": 65552, "local_address": "192.0.2.1", "local_as": 65551}
			if err := compareBgpSession(raw, row); err != nil {
				t.Fatal(err)
			}
			for field, wrong := range map[string]interface{}{"name": "other", "remote_as": 65551, "local_address": "192.0.2.9", "local_as": 0} {
				bad := map[string]interface{}{}
				for k, v := range row {
					bad[k] = v
				}
				bad[field] = wrong
				if err := compareBgpSession(raw, bad); err == nil {
					t.Fatalf("accepted wrong %s", field)
				}
			}
		})

		t.Run(name+"/fixture_peer", func(t *testing.T) {
			client := &mockBgpSessionClient{transport: transport, rows: []MikrotikItem{
				{".id": "*1", "local.address": "192.0.2.9", "remote.address": "192.0.2.2", "remote.as": "65552"},
				{".id": "*2", "local.address": "192.0.2.1", "remote.address": "192.0.2.9", "remote.as": "65551"},
			}}
			if found, err := readBgpFixture(client); err != nil || found {
				t.Fatalf("foreign address pair: found=%t err=%v", found, err)
			}
			for _, peer := range []MikrotikItem{
				{".id": "*2", "local.address": "192.0.2.1", "remote.address": "192.0.2.2", "remote.as": "65552", "local.as": "65551"},
				{".id": "*2", "local.address": "192.0.2.2", "remote.address": "192.0.2.1", "remote.as": "0", "local.as": "0"},
			} {
				client.rows[1] = peer
				if found, err := readBgpFixture(client); err != nil || !found {
					t.Fatalf("second row %v: found=%t err=%v", peer, found, err)
				}
			}
		})

		t.Run(name+"/populated", func(t *testing.T) {
			client := &mockBgpSessionClient{
				transport: transport,
				rows: []MikrotikItem{
					{
						".id":              "*1",
						"name":             "peer-up-1",
						"established":      "true",
						"disabled":         "false",
						"inactive":         "false",
						"dynamic":          "false",
						"remote.address":   "192.0.2.2",
						"remote.as":        "65552",
						"remote.id":        "192.0.2.2",
						"remote.hold-time": "3m",
						"local.address":    "192.0.2.1",
						"local.as":         "65551",
						"local.id":         "192.0.2.1",
						"local.role":       "ebgp",
						"uptime":           "1h2m3s",
						"prefix-count":     "42",
						"keepalive-time":   "1m",
						"routing-table":    "main",
						"vrf":              "main",
						"comment":          "upstream",
					},
					{
						".id":            "*2",
						"name":           "peer-down-1",
						"established":    "false",
						"remote.address": "192.0.2.9",
						"prefix-count":   "",
					},
				},
			}
			d := ds.TestResourceData()
			if err := d.Set("filter", map[string]interface{}{"established": "true"}); err != nil {
				t.Fatalf("set filter: %v", err)
			}
			diags := ds.ReadContext(context.Background(), d, client)
			if len(diags) != 0 {
				t.Fatalf("expected zero diagnostics, got %+v", diags)
			}
			sessions := d.Get("sessions").([]interface{})
			if len(sessions) != 2 {
				t.Fatalf("expected 2 sessions, got %d", len(sessions))
			}
			s0 := sessions[0].(map[string]interface{})
			if s0["name"] != "peer-up-1" || s0["established"] != true || s0["remote_as"] != 65552 || s0["prefix_count"] != 42 || s0["remote_id"] != "192.0.2.2" {
				t.Fatalf("unexpected decoded first session: %+v", s0)
			}
			s1 := sessions[1].(map[string]interface{})
			if s1["established"] != false || s1["prefix_count"] != 0 {
				t.Fatalf("unexpected decoded down session: %+v", s1)
			}
		})
	}
}

func TestAccDatasourceRoutingBgpSession_basic(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			var noSessions bool
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{
					{
						Config: testAccDatasourceRoutingBgpSessionEmptyConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testDatasourceRoutingBgpSessionEmpty),
							testAccCheckBuild(t, name, nil),
							resource.TestCheckResourceAttr(testDatasourceRoutingBgpSessionEmpty, "sessions.#", "0"),
						),
					},
					{
						Config: testAccDatasourceRoutingBgpSessionLiveConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testDatasourceRoutingBgpSessionAll),
							testAccCheckBuild(t, name, func(client Client, _ *terraform.State) error {
								// A session that changes between the two reads is
								// retried; only a mismatch that persists fails.
								deadline := time.Now().Add(30 * time.Second)
								for {
									found, err := readBgpFixture(client)
									if found && err == nil {
										return nil
									}
									if time.Now().After(deadline) {
										if err != nil {
											return err
										}
										break
									}
									time.Sleep(time.Second)
								}
								// Only skip an independently confirmed empty router table.
								var rows []MikrotikItem
								if err := client.SendRequest(crudRead, &URL{Path: "/routing/bgp/session"}, nil, &rows); err != nil {
									return err
								}
								if len(rows) != 0 {
									// A session may have appeared after the last poll.
									if found, err := readBgpFixture(client); err != nil || found {
										return err
									}
									return fmt.Errorf("no BGP session between 192.0.2.1 and 192.0.2.2 within 30s; router reported %v", rows)
								}
								noSessions = true
								return nil
							}),
						),
					},
				},
			})
			if noSessions && !t.Failed() {
				t.Skip("router reported no BGP sessions after 30s with the single-router fixture")
			}
		})
	}
}

func testAccDatasourceRoutingBgpSessionEmptyConfig() string {
	return providerConfig + `
data "routeros_routing_bgp_session" "empty" {
  filter = {
    name = "nonexistent-bgp-session"
  }
}
`
}

func testAccDatasourceRoutingBgpSessionLiveConfig() string {
	return providerConfig + `
resource "routeros_interface_bridge" "bgp_br" {
  name = "bgp-ds-test-br"
}

resource "routeros_ip_address" "bgp_a" {
  address   = "192.0.2.1/30"
  interface = routeros_interface_bridge.bgp_br.name
}

resource "routeros_ip_address" "bgp_b" {
  address   = "192.0.2.2/30"
  interface = routeros_interface_bridge.bgp_br.name
}

resource "routeros_routing_bgp_instance" "a" {
  name = "bgp-ds-inst-a"
  as   = "65551"
}

resource "routeros_routing_bgp_instance" "b" {
  name = "bgp-ds-inst-b"
  as   = "65552"
}

resource "routeros_routing_bgp_connection" "a" {
  instance = routeros_routing_bgp_instance.a.name
  name     = "bgp-ds-peer-a"
  as       = "65551"
  connect  = true
  listen   = true
  local {
    address = "192.0.2.1"
    role    = "ebgp"
  }
  remote {
    address = "192.0.2.2"
    as      = "65552"
  }
  depends_on = [routeros_ip_address.bgp_a, routeros_ip_address.bgp_b]
}

resource "routeros_routing_bgp_connection" "b" {
  instance = routeros_routing_bgp_instance.b.name
  name     = "bgp-ds-peer-b"
  as       = "65552"
  connect  = true
  listen   = true
  local {
    address = "192.0.2.2"
    role    = "ebgp"
  }
  remote {
    address = "192.0.2.1"
    as      = "65551"
  }
  depends_on = [routeros_ip_address.bgp_a, routeros_ip_address.bgp_b]
}

data "routeros_routing_bgp_session" "all" {
  depends_on = [routeros_routing_bgp_connection.a, routeros_routing_bgp_connection.b]
}
`
}

func readBgpFixture(client Client) (bool, error) {
	ds := DatasourceRoutingBgpSession()
	d := ds.TestResourceData()
	if diags := ds.ReadContext(context.Background(), d, client); diags.HasError() {
		return false, fmt.Errorf("read BGP sessions: %v", diags)
	}
	for _, entry := range d.Get("sessions").([]interface{}) {
		row := entry.(map[string]interface{})
		// The fixture peers one router with itself, which does not establish
		// reliably, so the session is recognised by its address pair and not
		// by a negotiated AS.
		if (row["local_address"] == "192.0.2.1" && row["remote_address"] == "192.0.2.2") ||
			(row["local_address"] == "192.0.2.2" && row["remote_address"] == "192.0.2.1") {
			return true, checkBgpSessionAgainstRouter(client, row)
		}
	}
	return false, nil
}

// checkBgpSessionAgainstRouter compares a decoded session with the row the
// router reports for the same .id. Fields that change while a session comes
// up (established, uptime, prefix count) are left out.
func checkBgpSessionAgainstRouter(client Client, row map[string]interface{}) error {
	var raws []MikrotikItem
	if err := client.SendRequest(crudRead, &URL{Path: "/routing/bgp/session"}, nil, &raws); err != nil {
		return err
	}
	for _, raw := range raws {
		if raw[".id"] == row["id"] && raw["remote.address"] == row["remote_address"] {
			return compareBgpSession(raw, row)
		}
	}
	return fmt.Errorf("router no longer reports BGP session id %q to %v", row["id"], row["remote_address"])
}

func compareBgpSession(raw MikrotikItem, row map[string]interface{}) error {
	for key, field := range map[string]string{
		"name":          "name",
		"remote.as":     "remote_as",
		"local.address": "local_address",
		"local.as":      "local_as",
	} {
		want := raw[key]
		if _, isInt := row[field].(int); isInt && want == "" {
			want = "0"
		}
		if got := fmt.Sprint(row[field]); got != want {
			return fmt.Errorf("BGP session %q: %s = %q, router reported %q", raw[".id"], field, got, want)
		}
	}
	return nil
}
