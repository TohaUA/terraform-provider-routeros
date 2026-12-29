package routeros

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestRouterOS726BuildIdentity(t *testing.T) {
	for _, tc := range []struct{ raw, numeric string }{
		{"7.26rc4 (testing)", "7.26"},
		{"7.26 (stable)", "7.26"},
		{"7.25.3 (stable)", "7.25.3"},
		{"7.25.3", "7.25.3"},
		{"7.25", "7.25"},
		{"", ""},
		{"not-a-version", ""},
	} {
		for _, transport := range []string{"api", "http"} {
			t.Run(transport+"/"+tc.raw, func(t *testing.T) {
				isolateClientGlobals(t)
				var calls atomic.Int32
				var url string
				if transport == "api" {
					ln, err := net.Listen("tcp", "127.0.0.1:0")
					if err != nil {
						t.Fatal(err)
					}
					done := startVersionAPIServer(ln, tc.raw, &calls)
					defer closeMockAPIServer(ln, done)
					url = "api://" + ln.Addr().String()
				} else {
					srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						if r.URL.Path != "/rest/system/resource" || r.Method != http.MethodGet {
							t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
						}
						calls.Add(1)
						fmt.Fprintf(w, `{"version":%q}`, tc.raw)
					}))
					defer srv.Close()
					url = srv.URL
				}
				data := newClientTestResourceData(t, map[string]interface{}{"hosturl": url})
				m, diags := NewClient(context.Background(), data)
				if calls.Load() != 1 {
					t.Fatalf("system/resource requests = %d, want 1", calls.Load())
				}
				if tc.numeric == "" {
					if !diags.HasError() || m != nil {
						t.Fatal("invalid version accepted")
					}
					return
				}
				if diags.HasError() {
					t.Fatal(diags)
				}
				for _, c := range []Client{m.(Client), wifi7InputClient{Client: m.(Client)}} {
					build, ok := c.(interface {
						GetRouterOSBuild() string
						GetRouterOSVersion() string
					})
					if !ok {
						t.Fatalf("%T loses RouterOS build identity", c)
					}
					if build.GetRouterOSBuild() != tc.raw || build.GetRouterOSVersion() != tc.numeric {
						t.Fatalf("%T returned %q and %q", c, build.GetRouterOSBuild(), build.GetRouterOSVersion())
					}
					if requireAPI725(c).HasError() != (tc.raw == "7.25") {
						t.Errorf("%T failed 7.25.1 minimum version check", c)
					}
				}
				if calls.Load() != 1 {
					t.Fatalf("version access repeated probe: %d", calls.Load())
				}
			})
		}
	}
}
