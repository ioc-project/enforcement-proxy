package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// correlate resolves a received native event for Phase 1 evidence. It never
// authorizes an action or substitutes this span's content for a held A2A message.
func (i *eventInbox) correlate(w http.ResponseWriter, r *http.Request) {
	var ref struct {
		Trace   string `json:"trace_id"`
		Span    string `json:"span_id"`
		Message string `json:"message_id"`
		Session string `json:"native_session_id"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&ref) != nil || !validEventID(ref.Trace, 32) || !validEventID(ref.Span, 16) {
		http.Error(w, "invalid correlation pair", 400)
		return
	}
	if (ref.Message == "") != (ref.Session == "") {
		http.Error(w, "message correlation requires native session", 400)
		return
	}
	session, service := "", ""
	eventSpan := ""
	i.mu.Lock()
	for _, body := range i.events {
		var e struct {
			Type    string `json:"type"`
			Session struct {
				ID string `json:"id"`
			} `json:"session"`
			Source struct {
				Service string `json:"service_name"`
			} `json:"source"`
			Correlation struct {
				Trace   string `json:"trace_id"`
				Span    string `json:"span_id"`
				Message string `json:"message_id"`
			} `json:"correlation"`
		}
		_ = json.Unmarshal(body, &e)
		matched := e.Correlation.Trace == ref.Trace && e.Correlation.Span == ref.Span
		if ref.Message != "" {
			matched = e.Type == "a2a.message.sent" && e.Correlation.Trace == ref.Trace && e.Correlation.Message == ref.Message && e.Session.ID == ref.Session
		}
		if !matched {
			continue
		}
		if session != "" && (session != e.Session.ID || service != e.Source.Service || eventSpan != e.Correlation.Span) {
			i.mu.Unlock()
			http.Error(w, "ambiguous received event scope", 409)
			return
		}
		session, service = e.Session.ID, e.Source.Service
		eventSpan = e.Correlation.Span
	}
	i.mu.Unlock()
	if session == "" {
		http.Error(w, "event pair not received", 404)
		return
	}
	api := os.Getenv("DEMO_CE_EVENT_OXP_URL")
	if api == "" {
		http.Error(w, "event Analytics lookup not configured", 503)
		return
	}
	normalized := strings.TrimPrefix(session, service+"_")
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	started := time.Now()
	var span json.RawMessage
	var err error
	for n := 0; n < 20; n++ {
		span, err = lookupNativeEventSpan(ctx, api, normalized, session, ref.Trace, ref.Span)
		if err == nil {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"trace_id": ref.Trace, "span_id": ref.Span, "event_trace_id": ref.Trace, "event_span_id": eventSpan, "same_event_span": ref.Span == eventSpan, "message_id": ref.Message, "native_session_id": session, "oxp_session_id": normalized, "span": span, "attempts": n + 1, "elapsed_ms": time.Since(started).Milliseconds(), "binding": "received native scope; independently verify stored payload reference pair"})
			return
		}
		if ctx.Err() != nil {
			break
		}
		timer := time.NewTimer(100 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	http.Error(w, "correlated span not available within bounded lookup", http.StatusServiceUnavailable)
}
func lookupNativeEventSpan(ctx context.Context, api, normalized, session, trace, span string) (json.RawMessage, error) {
	request, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(api, "/")+"/api/v1/sessions/"+url.PathEscape(normalized)+"/spans?limit=500", nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Cache-Control", "no-cache")
	response, err := (&http.Client{Timeout: time.Second}).Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return nil, fmt.Errorf("Analytics status %d", response.StatusCode)
	}
	var page struct {
		Spans []json.RawMessage `json:"spans"`
	}
	if err = json.NewDecoder(http.MaxBytesReader(nil, response.Body, 2<<20)).Decode(&page); err != nil {
		return nil, err
	}
	var matches []json.RawMessage
	for _, b := range page.Spans {
		var row struct {
			Span    string            `json:"span_id"`
			Session string            `json:"session_id"`
			Attrs   map[string]string `json:"span_attributes"`
		}
		if json.Unmarshal(b, &row) != nil {
			return nil, fmt.Errorf("invalid Analytics row")
		}
		if row.Span == span {
			if row.Session != normalized || row.Attrs["session.id"] != session || row.Attrs["ioa_observe.agent.trace_id"] != trace {
				return nil, fmt.Errorf("native scope mismatch")
			}
			matches = append(matches, b)
		}
	}
	if len(matches) != 1 {
		return nil, fmt.Errorf("missing or ambiguous span")
	}
	return matches[0], nil
}
