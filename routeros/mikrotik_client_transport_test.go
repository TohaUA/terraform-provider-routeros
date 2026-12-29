package routeros

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"
)

func newApiClient(ctx context.Context, hostUrl, user, pass string, useTLS bool) (*ApiClient, error) {
	pool := newAPIPool(apiDial(hostUrl, user, pass, useTLS, &tls.Config{InsecureSkipVerify: true}), time.Minute, 1)

	// Dial now, so an unreachable router fails here rather than on the first request.
	session, err := pool.acquire()
	if err != nil {
		return nil, err
	}
	pool.release(session, true)

	return &ApiClient{
		ctx:       ctx,
		HostURL:   hostUrl,
		Username:  user,
		Password:  pass,
		Transport: TransportAPI,
		pool:      pool,
	}, nil
}

func newRestClient(ctx context.Context, hostUrl, user, pass string) *RestClient {
	return &RestClient{
		ctx:       ctx,
		HostURL:   hostUrl,
		Username:  user,
		Password:  pass,
		Transport: TransportREST,
		Client: &http.Client{
			Timeout: time.Minute,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{
					InsecureSkipVerify: true,
				},
			},
		},
	}
}

func TestClientTransport_SendRequest(t *testing.T) {
	testAccPreCheck(t)
	ctx := context.Background()
	host := reHost.FindStringSubmatch(os.Getenv("ROS_HOSTURL"))[1]
	user := os.Getenv("ROS_USERNAME")
	pass := os.Getenv("ROS_PASSWORD")
	api, err := newApiClient(ctx, host+":8728", user, pass, false)
	if err != nil {
		t.Fatal(err)
	}
	apis, err := newApiClient(ctx, host+":8729", user, pass, true)
	if err != nil {
		t.Fatal(err)
	}
	rest := newRestClient(ctx, "https://"+host+":443", user, pass)

	type fields struct {
		Transport TransportType
		Client    interface{}
	}
	type args struct {
		method crudMethod
		url    *URL
		item   MikrotikItem
		result interface{}
	}
	tests := []struct {
		name    string
		fields  fields
		args    args
		wantErr bool
	}{
		{
			name:    "Test API connection",
			fields:  fields{TransportAPI, api},
			args:    args{crudRead, &URL{Path: "/system/resource"}, nil, &[]MikrotikItem{}},
			wantErr: false,
		},
		{
			name:    "Test APIs connection",
			fields:  fields{TransportAPI, apis},
			args:    args{crudRead, &URL{Path: "/system/resource"}, nil, &[]MikrotikItem{}},
			wantErr: false,
		},
		{
			name:    "Test REST connection",
			fields:  fields{TransportREST, rest},
			args:    args{crudRead, &URL{Path: "/system/resource"}, nil, &MikrotikItem{}},
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := tt.fields.Client.(Client)
			if err := c.SendRequest(tt.args.method, tt.args.url, tt.args.item, tt.args.result); (err != nil) != tt.wantErr {
				t.Fatalf("SendRequest() error = %v, wantErr %v", err, tt.wantErr)
			}
			var info MikrotikItem
			if tt.fields.Transport == TransportAPI {
				if len(*tt.args.result.(*[]MikrotikItem)) == 0 {
					t.Fatalf("Response is empty.")
				}
				info = (*tt.args.result.(*[]MikrotikItem))[0]
			} else {
				info = *tt.args.result.(*MikrotikItem)
			}
			if info["version"] == "" {
				t.Fatalf("no version in the /system/resource reply: %v", info)
			}
			fmt.Printf("\t\t::: %v %v, RouterOS: %v at %v :::\n", info["platform"], info["board-name"], info["version"], info["build-time"])
		})
	}
}
