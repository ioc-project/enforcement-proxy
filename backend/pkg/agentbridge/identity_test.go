//go:build slim

package agentbridge

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	a2apb "github.com/a2aproject/a2a-go/v2/a2apb/v1"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	a2aslimrpc "github.com/agntcy/slim-a2a-go/a2aslimrpc/v1"
	slim "github.com/agntcy/slim-bindings-go"
	"github.com/agntcy/slim-bindings-go/slimrpc"
	"google.golang.org/protobuf/proto"
)

func TestNativeAuthenticatedIngress(t *testing.T) {
	slim.InitializeWithDefaults()
	service := slim.GetGlobalService()
	defer service.Destroy()
	sourceSecret := "exclusive-source-credential-0123456789"
	destinationSecret := "exclusive-target-credential-0123456789"
	for index, tt := range []struct {
		name, source, secret     string
		mls, requireMLS, allowed bool
	}{
		{"valid", "source", sourceSecret, true, true, true},
		{"wrong secret", "source", "untrusted-source-credential-0123456789", true, true, false},
		{"destination credential", "source", destinationSecret, true, true, false},
		{"wrong physical source", "attacker", sourceSecret, true, true, false},
		{"MLS downgrade", "source", sourceSecret, false, true, false},
		{"local non-MLS compatibility", "source", sourceSecret, false, false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			namespace := fmt.Sprintf("auth-%d", index)
			bridgeName := slim.NewName("ioc", namespace, "bridge")
			defer bridgeName.Destroy()
			sourceName := slim.NewName("ioc", namespace, tt.source)
			defer sourceName.Destroy()
			bridge, err := service.CreateAppWithSecret(bridgeName, sourceSecret)
			if err != nil {
				t.Fatal(err)
			}
			defer bridge.Destroy()
			caller, err := service.CreateAppWithSecret(sourceName, tt.secret)
			if err != nil {
				t.Fatal(err)
			}
			defer caller.Destroy()
			echo := &echoExecutor{metadata: make(chan map[string]string, 8)}
			server := &authenticatedServer{app: bridge, source: "ioc/" + namespace + "/source", handler: a2aslimrpc.NewHandler(a2asrv.NewHandler(echo)), timeout: 2 * time.Second, maxBytes: 4096, requireMLS: tt.requireMLS}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- server.serve(ctx) }()
			defer func() {
				cancel()
				if err := <-done; err != nil {
					t.Error(err)
				}
			}()
			// Native clients have no readiness callback. The app is registered synchronously.
			if !tt.mls {
				timeout := 100 * time.Millisecond
				retries := uint32(1)
				pending, err := caller.CreateSession(slim.SessionConfig{SessionType: slim.SessionTypePointToPoint, EnableMls: false, Interval: &timeout, MaxRetries: &retries, Metadata: map[string]string{}}, bridgeName)
				if err != nil {
					t.Fatal(err)
				}
				defer pending.Session.Destroy()
				defer pending.Completion.Destroy()
				if err := pending.Completion.WaitFor(time.Second); err == nil {
					data, _ := proto.Marshal(&a2apb.SendMessageRequest{Message: &a2apb.Message{MessageId: "downgrade", Role: a2apb.Role_ROLE_USER, Parts: []*a2apb.Part{{Content: &a2apb.Part_Text{Text: "valid downgrade payload"}}}}})
					meta := map[string]string{"rpc-id": "downgrade", "service": "lf.a2a.v1.A2AService", "method": "SendMessage", "slimrpc-dir": "req"}
					handle, err := pending.Session.Publish(data, nil, &meta)
					if err == nil {
						_ = handle.WaitFor(200 * time.Millisecond)
						handle.Destroy()
					}
				}
				time.Sleep(150 * time.Millisecond)
				if got := echo.calls.Load(); (got == 1) != tt.allowed {
					t.Fatalf("non-MLS calls=%d, allowed=%v", got, tt.allowed)
				}
				return
			}
			transport := a2aslimrpc.NewTransport(slim.NewChannel(caller, bridgeName))
			defer transport.Destroy()
			requestCtx, stop := context.WithTimeout(ctx, 1500*time.Millisecond)
			defer stop()
			requestCtx = slimrpc.WithMetadata(requestCtx, map[string]string{"source": server.source, "sub": server.source})
			_, err = transport.SendMessage(requestCtx, nil, &a2a.SendMessageRequest{Message: a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart("authenticated")), Config: &a2a.SendMessageConfig{ReturnImmediately: false}})
			if tt.allowed {
				if err != nil || echo.calls.Load() != 1 {
					t.Fatalf("valid source: err=%v calls=%d", err, echo.calls.Load())
				}
				for i := int32(2); i <= 3; i++ {
					time.Sleep(150 * time.Millisecond)
					_, err := transport.SendMessage(requestCtx, nil, &a2a.SendMessageRequest{Message: a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart("reuse")), Config: &a2a.SendMessageConfig{ReturnImmediately: false}})
					if err != nil || echo.calls.Load() != i {
						t.Fatalf("reused session: err=%v calls=%d", err, echo.calls.Load())
					}
				}
			} else if err == nil || echo.calls.Load() != 0 {
				t.Fatalf("unauthenticated source: err=%v calls=%d", err, echo.calls.Load())
			}
		})
	}
}
