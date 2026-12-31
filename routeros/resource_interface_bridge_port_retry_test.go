package routeros

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// ambiguousClient refuses the first writes with the answer of RouterOS 7.25.3 and 7.26rc4.
type ambiguousClient struct {
	wifi7Recorder
	transport TransportType
	refuse    int
	err       error
	writes    []MikrotikItem
}

func (c *ambiguousClient) GetTransport() TransportType { return c.transport }

func (c *ambiguousClient) SendRequest(method crudMethod, u *URL, body MikrotikItem, out interface{}) error {
	if method == crudCreate || method == crudUpdate {
		sent := MikrotikItem{}
		for k, v := range body {
			sent[k] = v
		}
		c.writes = append(c.writes, sent)
		if len(c.writes) <= c.refuse {
			return c.err
		}
	}
	return c.wifi7Recorder.SendRequest(method, u, body, out)
}

func TestBridgePortWaitsForTheInterfaceName(t *testing.T) {
	defer func(limit, interval time.Duration) { bridgePortRetryLimit, bridgePortRetryInterval = limit, interval }(bridgePortRetryLimit, bridgePortRetryInterval)
	bridgePortRetryLimit, bridgePortRetryInterval = 200*time.Millisecond, time.Millisecond

	ambiguous := errors.New("from RouterOS device: invalid value for argument interface:\n    ambiguous value of interface, more than one possible value matches input\n    input does not match any value of interface-list")
	for _, tc := range []struct {
		name   string
		refuse int
		err    error
		writes int // 0: more than one, and an error at the end
		fails  bool
	}{
		{"accepted at once", 0, nil, 1, false},
		{"accepted later", 3, ambiguous, 4, false},
		{"another error", 1, errors.New("from RouterOS device: failure: device already added as bridge port"), 1, true},
		{"never accepted", 1 << 30, ambiguous, 0, true},
	} {
		for _, operation := range []string{"create over API", "create over REST", "update over API", "update over REST"} {
			t.Run(tc.name+"/"+operation, func(t *testing.T) {
				client := &ambiguousClient{transport: TransportREST, refuse: tc.refuse, err: tc.err}
				if strings.HasSuffix(operation, "API") {
					client.transport = TransportAPI
				}
				client.row = MikrotikItem{".id": "*1", "bridge": "bridge", "interface": "mld"}
				r := ResourceInterfaceBridgePort()
				d := schema.TestResourceDataRaw(t, r.Schema, map[string]interface{}{"bridge": "bridge", "interface": "mld"})
				var diags diag.Diagnostics
				if strings.HasPrefix(operation, "create") {
					diags = r.CreateContext(context.Background(), d, client)
				} else {
					d.SetId("*1")
					diags = r.UpdateContext(context.Background(), d, client)
				}
				if diags.HasError() != tc.fails {
					t.Errorf("diagnostics = %v, want an error: %v", diags, tc.fails)
				}
				if n := len(client.writes); tc.writes != 0 && n != tc.writes || tc.writes == 0 && n < 2 {
					t.Errorf("%d writes, want %d", n, tc.writes)
				}
				for _, w := range client.writes {
					if w["interface"] != "mld" || w["bridge"] != "bridge" {
						t.Errorf("sent %v", w)
					}
				}
			})
		}
	}
}

func TestBridgePortStopsWaitingWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := &ambiguousClient{transport: TransportAPI, refuse: 1 << 30, err: errors.New("ambiguous value of interface, more than one possible value matches input")}
	r := ResourceInterfaceBridgePort()
	d := schema.TestResourceDataRaw(t, r.Schema, map[string]interface{}{"bridge": "bridge", "interface": "mld"})
	if diags := r.CreateContext(ctx, d, client); !diags.HasError() || len(client.writes) != 1 {
		t.Errorf("%d writes, diagnostics = %v", len(client.writes), diags)
	}
}
