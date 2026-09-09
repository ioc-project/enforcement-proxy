// Package filter adapts transport-neutral mediation to an Envoy-like HTTP
// callback model. The concrete Envoy ABI lives in cmd/ioc-sidecar-core.
package filter

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"strings"
	"sync"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/sidecar"
)

type Status int

const (
	Continue Status = iota
	StopAndBuffer
	StopAndBufferWatermark
	Running
)

type HeaderMap interface {
	Get(string) string
	Set(string, string)
}

type Callbacks interface {
	Continue()
	SendLocalReply(status int, body string)
}

type Config struct {
	Routes       sidecar.RouteTable
	Mediation    mediation.Service
	MaxBodyBytes int
}

type HTTPFilter struct {
	cfg           Config
	callbacks     Callbacks
	headers       HeaderMap
	metadata      mediation.Metadata
	configured    bool
	traceID       string
	contentType   string
	body          []byte
	bodyBytes     int64
	bodyTruncated bool
	decision      mediation.Decision
	decisionMu    sync.Mutex
	started       bool
	completed     bool
}

func NewHTTPFilter(cfg Config, callbacks Callbacks) *HTTPFilter {
	return &HTTPFilter{cfg: cfg, callbacks: callbacks}
}

func (f *HTTPFilter) DecodeHeaders(headers HeaderMap, endStream bool) Status {
	f.headers = headers
	metadata, configured := f.cfg.Routes.Resolve(headers.Get(":path"))
	if !configured {
		return Continue
	}
	f.configured = true
	f.metadata = metadata
	f.traceID = ensureTraceparent(headers)
	f.contentType = headers.Get("content-type")
	if endStream {
		return f.startMediation()
	}
	return StopAndBufferWatermark
}

func (f *HTTPFilter) DecodeData(body []byte, endStream bool) Status {
	if !f.configured {
		return Continue
	}
	f.bodyBytes += int64(len(body))
	remaining := f.cfg.MaxBodyBytes - len(f.body)
	if remaining > 0 {
		if remaining > len(body) {
			remaining = len(body)
		}
		f.body = append(f.body, body[:remaining]...)
	}
	if remaining < len(body) {
		f.bodyTruncated = true
	}
	if !endStream {
		return StopAndBufferWatermark
	}
	return f.startMediation()
}

// DecodeTrailers completes a buffered request that has no final data frame.
// Envoy delivers this callback instead of DecodeData(..., true) for requests
// whose body is followed by trailers.
func (f *HTTPFilter) DecodeTrailers() Status {
	if !f.configured {
		return Continue
	}
	return f.startMediation()
}

func (f *HTTPFilter) startMediation() Status {
	if f.start() {
		go f.mediate()
	}
	return Running
}

func (f *HTTPFilter) start() bool {
	f.decisionMu.Lock()
	defer f.decisionMu.Unlock()
	if f.started {
		return false
	}
	f.started = true
	return true
}

func (f *HTTPFilter) EncodeHeaders(endStream bool) Status {
	if f.configured && endStream {
		f.completeUpstream()
	}
	return Continue
}

func (f *HTTPFilter) EncodeData(endStream bool) Status {
	if f.configured && endStream {
		f.completeUpstream()
	}
	return Continue
}

// EncodeTrailers completes an upstream response that ends in trailers rather
// than a final data frame.
func (f *HTTPFilter) EncodeTrailers() Status {
	if f.configured {
		f.completeUpstream()
	}
	return Continue
}

// completeUpstream is called from EncodeHeaders/EncodeData. Those callbacks only
// fire after Envoy forwards the request upstream, which only happens after
// callbacks.Continue() returns — and Continue() is called only after mediate()
// has written f.decision. The decisionMu lock guards the field access; the
// implicit ordering guarantee comes from the Envoy filter lifecycle.
func (f *HTTPFilter) completeUpstream() {
	f.decisionMu.Lock()
	if f.completed || !f.decision.Allow {
		f.decisionMu.Unlock()
		return
	}
	f.completed = true
	decision := f.decision
	f.decisionMu.Unlock()
	if decision.RecordPersisted {
		return
	}
	if err := f.cfg.Mediation.CompleteUpstream(context.Background(), decision.Record); err != nil {
		slog.Error("sidecar audit completion failed", "audit_record_id", decision.Record.ID, "error", err)
	}
}

func (f *HTTPFilter) mediate() {
	decision, err := f.cfg.Mediation.Mediate(context.Background(), mediation.Input{Metadata: f.metadata, TraceID: f.traceID, ContentType: f.contentType, Body: f.body, BodyTruncated: f.bodyTruncated, OriginalBodyBytes: f.bodyBytes})
	f.decisionMu.Lock()
	f.decision = decision
	f.decisionMu.Unlock()
	if err != nil {
		if errors.Is(err, mediation.ErrUnsupportedDisposition) {
			f.callbacks.SendLocalReply(502, "unsupported enforcement disposition\n")
			return
		}
		f.callbacks.SendLocalReply(403, "blocked by enforcement\n")
		return
	}
	if !decision.Allow {
		f.callbacks.SendLocalReply(403, "blocked by enforcement\n")
		return
	}
	f.callbacks.Continue()
}

func ensureTraceparent(headers HeaderMap) string {
	if traceID, ok := validTraceparent(headers.Get("traceparent")); ok {
		return traceID
	}
	traceID := randomHex(16)
	headers.Set("traceparent", "00-"+traceID+"-"+randomHex(8)+"-01")
	return traceID
}

func validTraceparent(value string) (string, bool) {
	parts := strings.Split(value, "-")
	if len(parts) != 4 || len(parts[0]) != 2 || len(parts[1]) != 32 || len(parts[2]) != 16 || len(parts[3]) != 2 || strings.EqualFold(parts[0], "ff") {
		return "", false
	}
	if _, err := hex.DecodeString(parts[0] + parts[1] + parts[2] + parts[3]); err != nil || strings.Trim(parts[1], "0") == "" || strings.Trim(parts[2], "0") == "" {
		return "", false
	}
	return parts[1], true
}

func randomHex(size int) string {
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		panic("filter: random trace generation failed: " + err.Error())
	}
	return hex.EncodeToString(b)
}
