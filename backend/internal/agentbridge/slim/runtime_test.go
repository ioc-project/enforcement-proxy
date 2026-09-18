//go:build slim

package slim

import (
	"context"
	"github.com/a2aproject/a2a-go/v2/a2a"
	a2aslimrpc "github.com/agntcy/slim-a2a-go/a2aslimrpc/v1"
	slim "github.com/agntcy/slim-bindings-go"
	adapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/agentbridge"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimeconfig"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestConnectionConfigUsesPlaintextOnlyWhenExplicit(t *testing.T) {
	insecure := connectionConfig("http://slim:46357", true)
	if insecure.Endpoint != "http://slim:46357" || !insecure.Tls.Insecure {
		t.Fatalf("insecure config=%+v", insecure)
	}
	secure := connectionConfig("http://slim:46357", false)
	if secure.Endpoint != "http://slim:46357" || secure.Tls.Insecure {
		t.Fatalf("secure config=%+v", secure)
	}
}

func TestSecretFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "secret")
	if _, err := readSecret(file); err == nil {
		t.Fatal("missing secret accepted")
	}
	for _, value := range []string{"", " \n", "short"} {
		if err := os.WriteFile(file, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readSecret(file); err == nil {
			t.Fatal("invalid secret accepted")
		}
	}
	want := "01234567890123456789012345678901"
	if err := os.WriteFile(file, []byte(want+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := readSecret(file)
	if err != nil || got != want {
		t.Fatalf("secret read failed: %v", err)
	}
}

// Run in a subprocess because serve owns shutdown of the process-global native
// service. A successful RPC proves the real non-MLS runtime reached Serve.
func TestLocalA2ARuntimeCancellation(t *testing.T) {
	mode := os.Getenv("AGENTBRIDGE_SHUTDOWN_TEST")
	if mode == "" {
		for _, mode := range []string{"after-request", "already-canceled"} {
			t.Run(mode, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestLocalA2ARuntimeCancellation$", "-test.v")
				cmd.Env = append(os.Environ(), "AGENTBRIDGE_SHUTDOWN_TEST="+mode)
				output, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("local A2A runtime failed to shut down: %v\n%s", err, output)
				}
			})
		}
		return
	}

	slim.InitializeWithDefaults()
	service := slim.GetGlobalService()
	defer service.Destroy()
	router, err := slim.CreateService("shutdown-router")
	if err != nil {
		t.Fatal(err)
	}
	defer router.Destroy()
	defer router.Shutdown()
	endpoint := func() string {
		t.Helper()
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		address := "http://" + listener.Addr().String()
		if err := listener.Close(); err != nil {
			t.Fatal(err)
		}
		if err := router.RunServer(slim.NewInsecureServerConfig(listener.Addr().String())); err != nil {
			t.Fatal(err)
		}
		return address
	}
	config := adapter.Config{
		Protocol: "a2a", AllowPlaintext: true, RequireMLS: false,
		Route:           adapter.Route{MASID: "test-mas", Source: "ioc/shutdown/caller", Bridge: "ioc/shutdown/bridge", Destination: "ioc/shutdown/target"},
		IngressEndpoint: endpoint(), EgressEndpoint: endpoint(), RequestTimeout: time.Second,
		Runtime: runtimeconfig.Config{MaxMediatedBodyBytes: 4096},
	}
	const sourceSecret = "source-secret-for-slim-shutdown-test"
	callerName := slim.NewName("ioc", "shutdown", "caller")
	defer callerName.Destroy()
	callerApp, err := service.CreateAppWithSecret(callerName, sourceSecret)
	if err != nil {
		t.Fatal(err)
	}
	defer callerApp.Destroy()
	bridgeName := slim.NewName("ioc", "shutdown", "bridge")
	defer bridgeName.Destroy()
	caller := a2aslimrpc.NewTransport(slim.NewChannel(callerApp, bridgeName))
	defer caller.Destroy()
	client := &transportCF{requests: make(chan cf.Request, 64)}
	client.mode.Store(1) // Block locally; no destination service is required.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if mode == "already-canceled" {
		cancel()
	}
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, config, sourceSecret, "destination-secret-for-slim-shutdown-test", mediation.Service{CF: client, Store: make(transportJournal, 64)})
	}()
	// The binding exposes no ready signal. Retry only transport failures until a
	// complete blocked response proves that the production handler is serving.
	deadline := time.Now().Add(5 * time.Second)
	for mode == "after-request" {
		requestCtx, requestCancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		result, err := caller.SendMessage(requestCtx, nil, &a2a.SendMessageRequest{Message: a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart("shutdown probe")), Config: &a2a.SendMessageConfig{ReturnImmediately: false}})
		requestCancel()
		if err == nil {
			task, ok := result.(*a2a.Task)
			if !ok || task.Status.State != a2a.TaskStateFailed {
				t.Fatalf("expected blocked readiness probe, got %v", result)
			}
			break
		}
		select {
		case err := <-done:
			t.Fatalf("runtime stopped before readiness: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("runtime did not become ready: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("runtime cancellation returned an error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("local A2A runtime ignored context cancellation")
	}
}
