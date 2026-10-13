package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// Native callbacks are demo evidence, not authorization proposals. Keep their
// complete normalized payload bounded in memory; restart discards this evidence.
type eventInbox struct {
	mu                  sync.Mutex
	events              []json.RawMessage
	receivedAt          []string
	digests             map[[32]byte]bool
	duplicates, evicted int
	service             string
}

func newEventInbox() *eventInbox {
	return &eventInbox{digests: make(map[[32]byte]bool), service: os.Getenv("DEMO_CE_EVENT_SERVICE")}
}
func validEventID(s string, n int) bool {
	_, e := hex.DecodeString(s)
	return len(s) == n && e == nil && s == strings.ToLower(s) && s != strings.Repeat("0", n)
}
func (i *eventInbox) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		i.mu.Lock()
		events := append([]json.RawMessage(nil), i.events...)
		receivedAt := append([]string(nil), i.receivedAt...)
		duplicates, evicted := i.duplicates, i.evicted
		i.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"events": events, "received_at": receivedAt, "duplicates": duplicates, "evicted": evicted, "capacity": 4096, "durable": false})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 65536)
	b, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "event too large", http.StatusRequestEntityTooLarge)
		return
	}
	var envelope struct {
		Type    string `json:"type"`
		Time    string `json:"time"`
		Session struct {
			ID       string `json:"id"`
			Sequence int    `json:"sequence"`
		} `json:"session"`
		Source struct {
			Service string `json:"service_name"`
		} `json:"source"`
		Correlation struct {
			Trace string `json:"trace_id"`
			Span  string `json:"span_id"`
		} `json:"correlation"`
	}
	if json.Unmarshal(b, &envelope) != nil || envelope.Type == "" || envelope.Session.ID == "" || envelope.Session.Sequence < 1 || envelope.Source.Service == "" {
		http.Error(w, "invalid normalized event", 400)
		return
	}
	if _, err = time.Parse(time.RFC3339Nano, envelope.Time); err != nil {
		http.Error(w, "invalid event time", 400)
		return
	}
	if (envelope.Correlation.Trace != "" || envelope.Correlation.Span != "") && (!validEventID(envelope.Correlation.Trace, 32) || !validEventID(envelope.Correlation.Span, 16)) {
		http.Error(w, "invalid event correlation pair", 400)
		return
	}
	if i.service != "" && envelope.Source.Service != i.service {
		http.Error(w, "event service out of scope", 403)
		return
	}
	var canonical any
	if json.Unmarshal(b, &canonical) != nil {
		http.Error(w, "invalid event", 400)
		return
	}
	b, _ = json.Marshal(canonical)
	digest := sha256.Sum256(b)
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.digests[digest] {
		i.duplicates++
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if len(i.events) == 4096 {
		delete(i.digests, sha256.Sum256(i.events[0]))
		i.events = i.events[1:]
		i.receivedAt = i.receivedAt[1:]
		i.evicted++
	}
	i.events = append(i.events, json.RawMessage(b))
	i.receivedAt = append(i.receivedAt, time.Now().UTC().Format(time.RFC3339Nano))
	i.digests[digest] = true
	w.WriteHeader(http.StatusAccepted)
}
