package routeros

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6/tf6server"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// testProtocolMessage makes a message of the plugin protocol, whose Go types are internal to terraform-plugin-go.
func testProtocolMessage(t *testing.T, name, content string) proto.Message {
	t.Helper()

	messageType, err := protoregistry.GlobalTypes.FindMessageByName(protoreflect.FullName("tfplugin6." + name))
	if err != nil {
		t.Fatal(err)
	}
	message := messageType.New().Interface()
	if err := protojson.Unmarshal([]byte(content), message); err != nil {
		t.Fatal(err)
	}

	return message
}

// Terraform takes a stream that ends without a result for a success. terraform-plugin-go ends it that way once the
// provider is stopped, so this goes through its gRPC server.
func TestInterruptedActionReportsItsError(t *testing.T) {
	const name = "routeros_system_backup_save"

	testActionTransports(t, func(t *testing.T, transport string) {
		r := newFakeRouter(t)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()

		// Without the wait in StopProvider the result is lost in a race, so once is not enough.
		for range 10 {
			s := newTestActionServer(t, transport, r)

			listener, server := bufconn.Listen(1<<20), grpc.NewServer()
			plugin := &tf6server.GRPCProviderPlugin{GRPCProvider: func() tfprotov6.ProviderServer { return s.ProviderServer }, Name: "routeros"}
			if err := plugin.GRPCServer(nil, server); err != nil {
				t.Fatal(err)
			}
			go func() { _ = server.Serve(listener) }()
			t.Cleanup(server.Stop)
			conn, err := grpc.NewClient("passthrough:///provider", grpc.WithTransportCredentials(insecure.NewCredentials()),
				grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = conn.Close() })

			running := make(chan struct{})
			r.handle("/system/backup/save", func(map[string]string) fakeReply {
				close(running)
				return fakeReply{delay: time.Second, trap: "no space left"}
			})

			stream, err := conn.NewStream(ctx, &grpc.StreamDesc{ServerStreams: true}, "/tfplugin6.Provider/InvokeAction")
			if err != nil {
				t.Fatal(err)
			}
			request := fmt.Sprintf(`{"actionType": %q, "config": {"msgpack": %q}}`, name,
				base64.StdEncoding.EncodeToString(s.config(name, testActionConfigs[name]).MsgPack))
			if err := stream.SendMsg(testProtocolMessage(t, "InvokeAction.Request", request)); err != nil {
				t.Fatal(err)
			}
			if err := stream.CloseSend(); err != nil {
				t.Fatal(err)
			}

			select {
			case <-running:
			case <-ctx.Done():
				t.Fatal("the action did not start")
			}
			if err := conn.Invoke(ctx, "/tfplugin6.Provider/StopProvider", testProtocolMessage(t, "StopProvider.Request", "{}"),
				testProtocolMessage(t, "StopProvider.Response", "{}")); err != nil {
				t.Fatal(err)
			}

			var events strings.Builder
			for {
				event := testProtocolMessage(t, "InvokeAction.Event", "{}")
				err := stream.RecvMsg(event)
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				events.WriteString(protojson.Format(event))
			}
			for _, want := range []string{"The action was cancelled", "may have run"} {
				if !strings.Contains(events.String(), want) {
					t.Fatalf("events = %s, want them to contain %q", events.String(), want)
				}
			}
		}
	})
}

// lateServer is a server that is stopped before it knows how to cancel the action.
type lateServer struct{ fullProviderServer }

func (lateServer) ValidateActionConfig(context.Context, *tfprotov6.ValidateActionConfigRequest) (*tfprotov6.ValidateActionConfigResponse, error) {
	return &tfprotov6.ValidateActionConfigResponse{}, nil
}

func (lateServer) StopProvider(context.Context, *tfprotov6.StopProviderRequest) (*tfprotov6.StopProviderResponse, error) {
	return &tfprotov6.StopProviderResponse{}, nil
}

func (lateServer) InvokeAction(ctx context.Context, _ *tfprotov6.InvokeActionRequest) (*tfprotov6.InvokeActionServerStream, error) {
	return &tfprotov6.InvokeActionServerStream{Events: func(push func(tfprotov6.InvokeActionEvent) bool) {
		select {
		case <-ctx.Done():
		case <-time.After(3 * time.Second):
		}
		push(tfprotov6.InvokeActionEvent{Type: tfprotov6.CompletedInvokeActionEventType{}})
	}}, nil
}

func TestStopProviderCancelsAnActionThatJustStarted(t *testing.T) {
	server := newStoppableServer(lateServer{})
	stream, err := server.InvokeAction(context.Background(), &tfprotov6.InvokeActionRequest{ActionType: "a"})
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		stream.Events(func(tfprotov6.InvokeActionEvent) bool { return true })
	}()

	start := time.Now()
	if _, err := server.StopProvider(context.Background(), &tfprotov6.StopProviderRequest{}); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("the action went on for %s", elapsed)
	}
	<-ended

	// terraform-plugin-go would drop the result of an action that arrives now.
	if _, err := server.InvokeAction(context.Background(), &tfprotov6.InvokeActionRequest{ActionType: "a"}); err == nil {
		t.Error("the stopped provider accepted an action")
	}
}
