package envoy

import (
	"fmt"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

func a2aContextRoutes(t *testing.T) RouteTable {
	t.Helper()
	routes, err := ReadRouteTable(writeSidecarSpec(t, `mediation: {inbound: {routes: [{path: /v1/chat, mas_id: mas, source_agent_id: source, destination_agent_id: destination, protocol: a2a, item_kind: l9_message, operating_model: hosted, upstream_cluster: upstream, allow_insecure_local: true, activity_context: a2a_observe}]}}`), "inbound")
	if err != nil {
		t.Fatal(err)
	}
	return routes
}
func TestA2AObservePayloadControlsCFReference(t *testing.T) {
	const parent = "00-0123456789abcdef0123456789abcdef-1111111111111111-00"
	body := []byte(fmt.Sprintf(`{"message":{"messageId":"synthetic","parts":[{"text":"safe"}],"metadata":{"observe":{"traceparent":%q}}}}`, parent))
	client := captureCF{requests: make(chan cf.Request, 1)}
	cb := callbacks{result: make(chan int, 1)}
	f := NewHTTPFilter(Config{Routes: a2aContextRoutes(t), Mediation: mediation.Service{CF: client, Store: &store{}}, MaxBodyBytes: 65536}, cb)
	defer f.OnDestroy()
	h := headers{":path": "/v1/chat", "traceparent": "00-0123456789abcdef0123456789abcdef-2222222222222222-01", "content-type": "application/json"}
	f.DecodeHeaders(h, false)
	f.DecodeData(body[:25], false)
	f.DecodeData(body[25:], true)
	select {
	case status := <-cb.result:
		if status != 0 {
			t.Fatalf("status %d", status)
		}
	case <-time.After(time.Second):
		t.Fatal("no decision")
	}
	r := <-client.requests
	if r.SpanID != "1111111111111111" || r.TraceID != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("wrong CF reference: %+v", r)
	}
	if h["traceparent"] != "00-0123456789abcdef0123456789abcdef-2222222222222222-01" {
		t.Fatal("HTTP carrier rewritten")
	}
}
func TestA2AInvalidPayloadNeverFallsBackOrFailsOpen(t *testing.T) {
	for _, body := range []string{`{}`, `{"message":{"metadata":{"traceparent":"00-0123456789abcdef0123456789abcdef-1111111111111111-01"}}}`, `{"message":{"metadata":{"observe":{"traceparent":7}}}}`, `{"message":{"metadata":{"observe":{"traceparent":"00-0123456789abcdef0123456789abcdef-0000000000000000-01"}}}}`, `{"message":{"metadata":{"observe":{"traceparent":"bad","traceparent":"00-0123456789abcdef0123456789abcdef-1111111111111111-01"}}}}`, `{"message":null}`, `{"message":{"metadata":{"observe":[]}}}`} {
		t.Run(body, func(t *testing.T) {
			client := captureCF{requests: make(chan cf.Request, 1)}
			cb := callbacks{result: make(chan int, 1)}
			f := NewHTTPFilter(Config{Routes: a2aContextRoutes(t), Mediation: mediation.Service{CF: client, Store: &store{}, FailurePosture: mediation.FailOpen}, MaxBodyBytes: 65536}, cb)
			defer f.OnDestroy()
			f.DecodeHeaders(headers{":path": "/v1/chat", "traceparent": "00-0123456789abcdef0123456789abcdef-2222222222222222-01"}, false)
			f.DecodeData([]byte(body), true)
			if <-cb.result != 403 || len(client.requests) != 0 {
				t.Fatal("invalid payload reached CF or forwarding")
			}
		})
	}
}

func TestA2AObserveSampledRandomFlag(t *testing.T) {
	_, _, err := a2aReference([]byte(`{"message":{"metadata":{"observe":{"traceparent":"00-68b4514f3f3d21f5ea3615099374b0e5-e8175960cbbe4aa5-03"}}}}`), false)
	if err != nil {
		t.Fatal(err)
	}
}

func TestA2AObservePathIsCaseSensitive(t *testing.T) {
	_, _, err := a2aReference([]byte(`{"Message":{"metadata":{"observe":{"traceparent":"00-0123456789abcdef0123456789abcdef-1111111111111111-01"}}}}`), false)
	if err == nil {
		t.Fatal("non-A2A field shape accepted")
	}
}

func TestTruncatedA2AContextNeverReachesCF(t *testing.T) {
	client := captureCF{requests: make(chan cf.Request, 1)}
	cb := callbacks{result: make(chan int, 1)}
	f := NewHTTPFilter(Config{Routes: a2aContextRoutes(t), Mediation: mediation.Service{CF: client, Store: &store{}, FailurePosture: mediation.FailOpen}, MaxBodyBytes: 32}, cb)
	defer f.OnDestroy()
	f.DecodeHeaders(headers{":path": "/v1/chat", "traceparent": "00-0123456789abcdef0123456789abcdef-2222222222222222-01"}, false)
	f.DecodeData([]byte(`{"message":{"metadata":{"observe":{"traceparent":"00-0123456789abcdef0123456789abcdef-1111111111111111-01"}}}}`), true)
	select {
	case status := <-cb.result:
		if status != 403 || len(client.requests) != 0 {
			t.Fatal("truncated reference reached CF or forwarding")
		}
	case <-time.After(time.Second):
		t.Fatal("no rejection")
	}
}

func TestConcurrentA2ACallsKeepTheirOwnPayloadSpan(t *testing.T) {
	routes := a2aContextRoutes(t)
	for _, span := range []string{"1111111111111111", "2222222222222222", "3333333333333333", "4444444444444444"} {
		t.Run(span, func(t *testing.T) {
			t.Parallel()
			client := captureCF{requests: make(chan cf.Request, 1)}
			cb := callbacks{result: make(chan int, 1)}
			f := NewHTTPFilter(Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: &store{}}, MaxBodyBytes: 65536}, cb)
			defer f.OnDestroy()
			f.DecodeHeaders(headers{":path": "/v1/chat", "traceparent": "00-0123456789abcdef0123456789abcdef-aaaaaaaaaaaaaaaa-01"}, false)
			f.DecodeData([]byte(fmt.Sprintf(`{"message":{"metadata":{"observe":{"traceparent":"00-0123456789abcdef0123456789abcdef-%s-01"}}}}`, span)), true)
			select {
			case status := <-cb.result:
				if status != 0 {
					t.Fatalf("status %d", status)
				}
			case <-time.After(time.Second):
				t.Fatal("no decision")
			}
			if request := <-client.requests; request.SpanID != span {
				t.Fatalf("another call's reference: %s", request.SpanID)
			}
		})
	}
}
