package routeros

import (
	"context"
	"net/http"
	"testing"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// RouterOS reports a blackhole route with an empty presence marker. The
// data source must read that as true, as the resource does.
func TestDatasourceIPRoutesBlackhole(t *testing.T) {
	client := newMockRESTClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/rest/ip/route" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte(`[
			{".id":"*1","dst-address":"198.51.100.0/24","blackhole":""},
			{".id":"*2","dst-address":"203.0.113.0/24","blackhole":"true"},
			{".id":"*3","dst-address":"192.0.2.0/24","gateway":"192.0.2.1"}
		]`))
	})
	d := schema.TestResourceDataRaw(t, DatasourceIPRoutes().Schema, map[string]interface{}{})
	if diags := datasourceIPRoutesRead(context.Background(), d, client); diags.HasError() {
		t.Fatal(diags)
	}
	got := map[string]bool{}
	for _, row := range d.Get("routes").([]interface{}) {
		route := row.(map[string]interface{})
		got[route["dst_address"].(string)] = route["blackhole"].(bool)
	}
	want := map[string]bool{"198.51.100.0/24": true, "203.0.113.0/24": true, "192.0.2.0/24": false}
	for dst, blackhole := range want {
		if value, ok := got[dst]; !ok || value != blackhole {
			t.Errorf("%s: blackhole = %v (present %v), want %v", dst, value, ok, blackhole)
		}
	}
}
