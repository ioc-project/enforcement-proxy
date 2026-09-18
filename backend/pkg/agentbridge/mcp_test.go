//go:build slim

package agentbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	slim "github.com/agntcy/slim-bindings-go"
	"github.com/agntcy/slim-bindings-go/slimrpc"
	adapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/agentbridge"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

// Native MCP JSON-RPC framing over actual SLIM sessions. CF and journal are
// fixtures; this is not a network, Python SDK, or MLS interoperability proof.
func TestNativeMCPRelay(t *testing.T) {
	for _, mls := range []bool{false, true} {
		name := "non-MLS"
		if mls {
			name = "MLS"
		}
		t.Run(name, func(t *testing.T) { testNativeMCPRelay(t, mls) })
	}
}

func testNativeMCPRelay(t *testing.T, mls bool) {
	slim.InitializeWithDefaults()
	service := slim.GetGlobalService()
	defer service.Destroy()
	newApp := func(name, secret string) (*slim.Name, *slim.App) {
		n := slim.NewName("ioc", "mcp-test", name)
		a, err := service.CreateAppWithSecret(n, secret)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { a.Destroy(); n.Destroy() })
		return n, a
	}
	sourceSecret := "mcp-source-exclusive-01234567890123456789"
	targetSecret := "mcp-target-exclusive-01234567890123456789"
	bridgeName, bridge := newApp("bridge", sourceSecret)
	_, caller := newApp("source", sourceSecret)
	_, egress := newApp("bridge-egress", targetSecret)
	targetName, target := newApp("target", targetSecret)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var calls atomic.Int32
	initializedSessions := make(chan uint32, 4)
	upstreamMetadata := make(chan map[string]string, 4)
	targetServer := &authenticatedServer{app: target, source: "ioc/mcp-test/bridge-egress", timeout: 2 * time.Second, maxBytes: 4096, requireMLS: mls}
	targetServer.handleSession = func(c context.Context, session *slim.Session) {
		poll := 50 * time.Millisecond
		for c.Err() == nil {
			message, err := session.GetMessage(&poll)
			if err != nil {
				if nativeTimeout(err) {
					continue
				}
				return
			}
			var r struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			if json.Unmarshal(message.Payload, &r) != nil {
				message.Destroy()
				return
			}
			if r.Method == "notifications/initialized" {
				message.Destroy()
				continue
			}
			result := `{"tools":[]}`
			if r.Method == "initialize" {
				id, err := session.SessionId()
				if err != nil {
					message.Destroy()
					return
				}
				initializedSessions <- id
				result = `{"protocolVersion":"2025-11-25","capabilities":{"tools":{}},"serverInfo":{"name":"native","version":"1"}}`
			}
			if r.Method == "tools/call" {
				calls.Add(1)
				upstreamMetadata <- message.Context.Metadata
				result = `{"content":[{"type":"text","text":"ok"}]}`
			}
			response := []byte(`{"jsonrpc":"2.0","id":` + string(r.ID) + `,"result":` + result + `}`)
			handle, err := session.Publish(response, nil, nil)
			message.Destroy()
			if err != nil {
				return
			}
			_ = handle.WaitFor(time.Second)
			handle.Destroy()
		}
	}
	start := func(server *authenticatedServer) {
		done := make(chan error, 1)
		go func() { done <- server.serve(ctx) }()
		t.Cleanup(func() {
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(3 * time.Second):
				t.Error("MCP shutdown timeout")
			}
		})
	}
	start(targetServer)
	client := &transportCF{requests: make(chan cf.Request, 8)}
	journal := make(transportJournal, 8)
	config := adapter.Config{Protocol: "mcp", Route: adapter.Route{MASID: "mcp-test", Source: "ioc/mcp-test/source", Bridge: "ioc/mcp-test/bridge", Destination: "ioc/mcp-test/target"}, RequestTimeout: time.Second}
	config.Runtime.MaxMediatedBodyBytes = 4096
	config.RequireMLS = mls
	server := newMCPServer(bridge, egress, targetName, config, mediation.Service{CF: client, Store: journal})
	start(server)
	peer := &nativeMCPPeer{app: caller, destination: bridgeName, maxBytes: 4096, requireMLS: mls}
	defer peer.Close()
	request := func(body string, reply bool) []byte {
		t.Helper()
		c, stop := context.WithTimeout(ctx, 2*time.Second)
		defer stop()
		c = slimrpc.WithMetadata(c, map[string]string{"traceparent": "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01", "source": "forged"})
		b, err := peer.Exchange(c, []byte(body), reply)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	response := request(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"native","version":"1"}}}`, true)
	if bytes.Contains(response, []byte(`"error"`)) {
		t.Fatalf("init=%s", response)
	}
	request(`{"jsonrpc":"2.0","method":"notifications/initialized"}`, false)
	request(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, true)
	// A second live session cannot inherit the first session's initialization.
	second := &nativeMCPPeer{app: caller, destination: bridgeName, maxBytes: 4096, requireMLS: mls}
	defer second.Close()
	secondCtx, secondCancel := context.WithTimeout(ctx, time.Second)
	beforeInit, err := second.Exchange(secondCtx, []byte(`{"jsonrpc":"2.0","id":99,"method":"tools/call","params":{"name":"echo"}}`), true)
	secondCancel()
	if err != nil || !bytes.Contains(beforeInit, []byte("session is not initialized")) || calls.Load() != 0 || len(client.requests) != 0 {
		t.Fatalf("session isolation: reply=%s err=%v calls=%d", beforeInit, err, calls.Load())
	}
	secondCtx, secondCancel = context.WithTimeout(ctx, time.Second)
	secondInit, err := second.Exchange(secondCtx, []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"second","version":"1"}}}`), true)
	secondCancel()
	if err != nil || bytes.Contains(secondInit, []byte(`"error"`)) {
		t.Fatalf("second init=%s err=%v", secondInit, err)
	}
	firstID, secondID := <-initializedSessions, <-initializedSessions
	if firstID == secondID {
		t.Fatal("two ingress sessions shared an upstream session")
	}
	for _, mode := range []int32{0, 1, 2} {
		client.mode.Store(mode)
		response = request(`{"jsonrpc":"2.0","id":"call","method":"tools/call","params":{"name":"echo","arguments":{}}}`, true)
		if mode == 0 && !bytes.Contains(response, []byte(`"text":"ok"`)) || mode == 1 && !bytes.Contains(response, []byte(`"isError":true`)) || mode == 2 && !bytes.Contains(response, []byte("enforcement unavailable")) {
			t.Fatalf("mode=%d response=%s", mode, response)
		}
		if calls.Load() != 1 {
			t.Fatalf("independent target calls=%d", calls.Load())
		}
		if mode == 0 {
			metadata := <-upstreamMetadata
			if metadata["traceparent"] != "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01" || metadata["source"] != "" {
				t.Fatalf("upstream metadata=%v", metadata)
			}
		}
		select {
		case record := <-journal:
			if record.Protocol != "mcp" || len(record.TraceID) != 32 {
				t.Fatalf("audit=%+v", record)
			}
			if mode != 0 && record.UpstreamInvocation != req.UpstreamNotCalled {
				t.Fatal("wrong upstream state")
			}
		case <-time.After(time.Second):
			t.Fatal("missing audit")
		}
		select {
		case submission := <-client.requests:
			if submission.Extra[cf.KeyItemKind] != cf.ItemKindToolCall || submission.Extra[cf.KeySLIMSessionID] == "" {
				t.Fatalf("CF=%+v", submission)
			}
		case <-time.After(time.Second):
			t.Fatal("missing CF request")
		}
	}
}
