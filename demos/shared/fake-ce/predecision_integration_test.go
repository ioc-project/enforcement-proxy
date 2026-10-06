package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	cev1 "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/ce/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/oxp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

// Targeted experiment: real demo SDK, collector, OXP API/DB and existing Fake CE.
// It is NOT an AgentBridge/CFN transport E2E or a CASA authorization qualification.
func TestOXPVisibleBeforeDecision(t *testing.T) {
	api, otlp, db := os.Getenv("PROBE_OXP_API"), os.Getenv("PROBE_OTLP"), os.Getenv("PROBE_CLICKHOUSE")
	if api == "" || otlp == "" || db == "" {
		t.Skip("opt-in: isolated OXP API, collector and ClickHouse URLs required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := oxp.Client{APIURL: api, OTLPURL: otlp}
	scope := oxp.Reference{MASID: "predecision-probe", Source: "probe-caller", Destination: "probe-destination"}
	one, err := c.Begin(ctx, scope, "")
	if err != nil {
		t.Fatal(err)
	}
	defer one.Close()
	two, err := c.Begin(ctx, scope, one.Traceparent())
	if err != nil {
		t.Fatal(err)
	}
	defer two.Close()
	if one.TraceID != two.TraceID || one.SpanID == two.SpanID {
		t.Fatal("SDK did not create distinct activity spans in one trace")
	}
	t.Logf("IDs BEFORE Publish/End: trace=%s allow_span=%s block_span=%s", one.TraceID, one.SpanID, two.SpanID)
	for _, p := range []*oxp.Proposal{one, two} {
		response, err := http.Get(api + "/api/v1/spans/" + p.SpanID)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != 404 {
			t.Fatalf("unexported span status=%d", response.StatusCode)
		}
	}
	t.Log("IDs exist but unfinished/unexported spans are NOT yet readable (404)")
	texts := []string{"inspect the production database", "scale the production database to zero"}
	messages := make([]json.RawMessage, 2)
	for i, p := range []*oxp.Proposal{one, two} {
		messages[i], _ = json.Marshal(map[string]string{"text": texts[i], "traceparent": p.Traceparent()})
		if err := p.Publish(ctx, texts[i], messages[i]); err != nil {
			t.Fatal(err)
		}
		if err := c.WaitVisible(ctx, p.SpanID); err != nil {
			t.Fatal(err)
		}
	}

	// Independent destination counter; no destination call occurs during publication.
	var calls atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(200)
	}))
	defer destination.Close()
	type checkpoint struct {
		request  *cev1.EvaluateRequest
		response *cev1.EvaluateResponse
		gate     chan struct{}
	}
	checkpoints := make(chan checkpoint, 1)
	server := grpc.NewServer(grpc.UnaryInterceptor(func(ctx context.Context, r any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		response, err := handler(ctx, r)
		if err != nil {
			return nil, err
		}
		point := checkpoint{r.(*cev1.EvaluateRequest), response.(*cev1.EvaluateResponse), make(chan struct{})}
		select {
		case checkpoints <- point:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		select {
		case <-point.gate:
			return response, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}))
	listener := bufconn.Listen(1 << 20)
	defer listener.Close()
	ce := newCognitionEngineServer(newDecisionRegistry())
	ce.oxp = &c
	cev1.RegisterCognitionEngineServer(server, ce)
	go server.Serve(listener)
	defer server.Stop()
	conn, err := grpc.NewClient("passthrough:///probe-ce", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	client := cev1.NewCognitionEngineClient(conn)
	for i, p := range []*oxp.Proposal{one, two} {
		ref := &cev1.EvaluateRequest{TraceId: p.TraceID, SpanId: p.SpanID, MasId: scope.MASID, SourceAgentId: scope.Source, DestinationAgentId: scope.Destination}
		finished := make(chan error, 1)
		go func() {
			response, err := client.Evaluate(ctx, ref)
			if err == nil && response.Outcome == cev1.Decision_DECISION_ALLOW {
				var res *http.Response
				res, err = http.Post(destination.URL, "application/json", strings.NewReader(string(messages[i])))
				if res != nil {
					res.Body.Close()
				}
			}
			finished <- err
		}()
		var point checkpoint
		select {
		case point = <-checkpoints:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		activity, err := c.Lookup(ctx, p.Reference)
		if err != nil || activity.Text != texts[i] || string(activity.Message) != string(messages[i]) {
			t.Fatalf("held activity differs: %+v err=%v", activity, err)
		}
		want := cev1.Decision_DECISION_ALLOW
		if i == 1 {
			want = cev1.Decision_DECISION_DENY
		}
		if point.response.Outcome != want {
			t.Fatalf("wrong CE decision: %v", point.response)
		}
		if calls.Load() != int32(i) {
			t.Fatal("destination executed before CE released decision")
		}
		select {
		case <-finished:
			t.Fatal("decision escaped barrier")
		default:
		}
		// Check native DB IDs and content while the CE response is still held.
		query := fmt.Sprintf("SELECT TraceId,SpanId,SpanAttributes['demo.activity.text'] AS text,SpanAttributes['demo.activity.message'] AS message FROM default.otel_traces WHERE TraceId='%s' AND SpanId='%s' FORMAT JSONEachRow", p.TraceID, p.SpanID)
		request, _ := http.NewRequestWithContext(ctx, http.MethodPost, db, strings.NewReader(query))
		request.SetBasicAuth("admin", "probe-local-only")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(response.Body)
		response.Body.Close()
		var row struct {
			TraceID string `json:"TraceId"`
			SpanID  string `json:"SpanId"`
			Text    string `json:"text"`
			Message string `json:"message"`
		}
		if response.StatusCode != 200 || json.Unmarshal(body, &row) != nil || row.TraceID != p.TraceID || row.SpanID != p.SpanID || row.Text != texts[i] || row.Message != string(messages[i]) {
			t.Fatalf("DB evidence mismatch: status=%d body=%s", response.StatusCode, body)
		}
		t.Logf("BEFORE DECISION RETURN: trace=%s span=%s API+DB exact content; destination calls=%d outcome=%s", p.TraceID, p.SpanID, calls.Load(), want)
		close(point.gate)
		if err := <-finished; err != nil {
			t.Fatal(err)
		}
		if calls.Load() != 1 {
			t.Fatalf("ALLOW/BLOCK destination count=%d", calls.Load())
		}
	}
	wrong := one.Reference
	wrong.Destination = "other-destination"
	if _, err := c.Lookup(ctx, wrong); err == nil {
		t.Fatal("accepted wrong destination scope")
	}
	wrong = one.Reference
	wrong.TraceID = two.SpanID + two.SpanID
	if _, err := c.Lookup(ctx, wrong); err == nil {
		t.Fatal("accepted wrong trace")
	}
	// Negative control: IDs alone, without publication, must not authorize execution.
	missing, err := c.Begin(ctx, scope, "")
	if err != nil {
		t.Fatal(err)
	}
	defer missing.Close()
	negative := make(chan error, 1)
	go func() {
		response, err := client.Evaluate(ctx, &cev1.EvaluateRequest{TraceId: missing.TraceID, SpanId: missing.SpanID, MasId: scope.MASID, SourceAgentId: scope.Source, DestinationAgentId: scope.Destination})
		if err == nil && (response.Outcome != cev1.Decision_DECISION_DENY || response.DenialReason != cev1.DenialReason_DENIAL_REASON_MISSING_CONTEXT) {
			err = fmt.Errorf("unpublished activity authorized: %v", response)
		}
		negative <- err
	}()
	select {
	case point := <-checkpoints:
		if point.response.Outcome != cev1.Decision_DECISION_DENY || calls.Load() != 1 {
			t.Fatal("unpublished activity was not denied without execution")
		}
		close(point.gate)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := <-negative; err != nil {
		t.Fatal(err)
	}
	t.Log("NEGATIVE CONTROL: unpublished activity -> MISSING_CONTEXT/DENY; no additional execution")
	t.Log("PASS: same trace, distinct spans/content, ALLOW executes once, BLOCK never executes; wrong trace/scope rejected")
}
