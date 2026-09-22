//go:build slim

package slim

import (
	"context"
	"errors"
	"net"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestJournalMetricsConcurrentScrapes(t *testing.T) {
	m := &journalMetrics{}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				m.Dropped(2)
				m.DeliveryFailure()
				m.QueueDepth(1)
				m.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/metrics", nil))
			}
		}()
	}
	wg.Wait()
	m.QueueDepth(0)
	m.QueueCapacity(256)
	w := httptest.NewRecorder()
	m.ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	for _, sample := range []string{"ioc_agentbridge_audit_journal_dropped_total 400\n", "ioc_agentbridge_audit_journal_delivery_failures_total 200\n", "ioc_agentbridge_audit_journal_queue_depth 0\n", "ioc_agentbridge_audit_journal_queue_capacity 256\n"} {
		if !strings.Contains(w.Body.String(), sample) {
			t.Fatalf("missing %q: %s", sample, w.Body.String())
		}
	}
	if !strings.Contains(w.Header().Get("Content-Type"), "text/plain") {
		t.Fatal("missing exposition content type")
	}
	w = httptest.NewRecorder()
	m.ServeHTTP(w, httptest.NewRequest("GET", "/unknown", nil))
	if w.Code != 404 {
		t.Fatal("unexpected endpoint")
	}
}

func TestMetricsListenerLifecycle(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := withMetrics(context.Background(), address, &journalMetrics{}, func(context.Context) error { t.Fatal("started with unavailable metrics port"); return nil }); err == nil {
		t.Fatal("expected bind failure")
	}
	listener.Close()
	want := errors.New("runtime failed")
	if err := withMetrics(context.Background(), address, &journalMetrics{}, func(context.Context) error { return want }); !errors.Is(err, want) {
		t.Fatalf("lost runtime error: %v", err)
	}
	listener, err = net.Listen("tcp", address)
	if err != nil {
		t.Fatalf("metrics listener leaked: %v", err)
	}
	listener.Close()
}
