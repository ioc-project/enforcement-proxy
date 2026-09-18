//go:build slim

package slim

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	adapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/agentbridge"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

// Run alone: serve owns the process-global native SLIM service. The nodes and
// pinned Python venv must already exist; this test never manages Docker/services.
func TestMCPPythonInterop(t *testing.T) {
	python := os.Getenv("MCP_INTEROP_PYTHON")
	if python == "" {
		t.Skip("opt-in: MCP_INTEROP_PYTHON, MCP_INGRESS_URL, MCP_EGRESS_URL required")
	}
	ingress, egress := os.Getenv("MCP_INGRESS_URL"), os.Getenv("MCP_EGRESS_URL")
	if ingress == "" || egress == "" {
		t.Fatal("both SLIM node endpoints required")
	}
	sourceSecret, targetSecret := os.Getenv("MCP_SOURCE_SECRET"), os.Getenv("MCP_TARGET_SECRET")
	if sourceSecret == "" || targetSecret == "" || sourceSecret == targetSecret {
		t.Fatal("distinct MCP_SOURCE_SECRET and MCP_TARGET_SECRET required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	log := filepath.Join(t.TempDir(), "calls")
	baseEnv := append(os.Environ(), "MCP_CALL_LOG="+log)
	server := exec.CommandContext(ctx, python, "testdata/mcp_interop.py")
	server.Env = append(baseEnv, "MCP_FIXTURE_MODE=server")
	server.Stderr = os.Stderr
	stdout, err := server.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Process.Kill(); _ = server.Wait() }()
	ready := make(chan bool, 1)
	go func() {
		scan := bufio.NewScanner(stdout)
		for scan.Scan() {
			if scan.Text() == "READY" {
				ready <- true
				return
			}
		}
		ready <- false
	}()
	select {
	case ok := <-ready:
		if !ok {
			t.Fatal("Python server failed to start")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	client := &transportCF{requests: make(chan cf.Request, 8)}
	journal := make(transportJournal, 8)
	posture := mediation.FailClosed
	expectations := []string{"allow", "block", "outage"}
	if os.Getenv("MCP_INTEROP_FAIL_OPEN") == "true" {
		posture = mediation.FailOpen
		expectations[2] = "outage-open"
	}
	config := adapter.Config{Protocol: "mcp", Route: adapter.Route{MASID: "interop", Source: "ioc/mcp-interop/source", Bridge: "ioc/mcp-interop/bridge", Destination: "ioc/mcp-interop/target"}, IngressEndpoint: ingress, EgressEndpoint: egress, AllowPlaintext: true, RequireMLS: false, RequestTimeout: 3 * time.Second}
	config.Runtime.MaxMediatedBodyBytes = 65536
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, config, sourceSecret, targetSecret, mediation.Service{CF: client, Store: journal, FailurePosture: posture})
	}()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("runtime shutdown timeout")
		}
	}()
	// Native subscriptions do not expose readiness. This opt-in test uses a
	// bounded startup delay; client failures remain test failures, never retries.
	time.Sleep(300 * time.Millisecond)
	for index, expected := range expectations {
		client.mode.Store(int32(index))
		command := exec.CommandContext(ctx, python, "testdata/mcp_interop.py")
		command.Env = append(baseEnv, "MCP_FIXTURE_MODE=client", "MCP_EXPECT="+expected)
		out, err := command.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "PASS "+expected) {
			t.Fatalf("SDK %s: %v\n%s", expected, err, out)
		}
		t.Logf("SDK %s passed", expected)
		calls, err := os.ReadFile(log)
		wantCalls := "echo\n"
		if expected == "outage-open" {
			wantCalls += "echo\n"
		}
		if err != nil || string(calls) != wantCalls {
			t.Fatalf("independent upstream log=%q err=%v", calls, err)
		}
		select {
		case record := <-journal:
			wantOutcome := []req.Outcome{req.OutcomeAllowed, req.OutcomeBlocked, req.OutcomeDegraded}[index]
			if record.Protocol != "mcp" || record.AppliedOutcome != wantOutcome {
				t.Fatalf("audit=%+v", record)
			}
			wantUpstream := req.UpstreamNotCalled
			if index == 0 || expected == "outage-open" {
				wantUpstream = req.UpstreamCompleted
			}
			if record.UpstreamInvocation != wantUpstream {
				t.Fatal("denial invoked upstream")
			}
		case <-ctx.Done():
			t.Fatal("missing audit")
		}
		select {
		case submission := <-client.requests:
			if submission.Extra[cf.KeyItemKind] != cf.ItemKindToolCall {
				t.Fatalf("CF=%+v", submission)
			}
		case <-ctx.Done():
			t.Fatal("missing CF reference submit")
		}
	}
}
