// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package activity publishes proposed (not executed) boundary activities.
package activity

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	collector "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"
)

var (
	ErrInvalidEvidence = errors.New("activity: invalid or rejected evidence")
	ErrUnavailable     = errors.New("activity: collector unavailable")
)

type Reference struct{ TraceID, SpanID string }

// Snapshot is private to the held item. It contains no credential headers.
type Snapshot struct {
	ResponseDelivery                                                          bool
	SessionID                                                                 string
	Body                                                                      []byte
	MASID, Source, Destination, Method, Path, Authority, Cluster, ContentType string
}
type Publisher interface {
	Publish(context.Context, Snapshot, string) (Reference, error)
}
type Config struct {
	Endpoint, ServiceName string
	AllowInsecure         bool
	MaxConcurrent         int
	Headers               map[string]string
}
type Producer struct {
	config    Config
	logClient *http.Client
	provider  *sdk.TracerProvider
	exporter  sdk.SpanExporter
	completed *completedProcessor
	slots     chan struct{}
	mu        sync.Mutex
	closed    bool
	active    sync.WaitGroup
	lifetime  context.Context
	cancel    context.CancelFunc
	closeOnce sync.Once
	closeErr  error
}

func ValidateConfig(cfg Config) error {
	endpoint, err := url.Parse(cfg.Endpoint)
	if err != nil || endpoint.Host == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" || (endpoint.Scheme != "https" && !(cfg.AllowInsecure && endpoint.Scheme == "http")) || strings.TrimSpace(cfg.ServiceName) == "" || cfg.MaxConcurrent <= 0 {
		return fmt.Errorf("%w: endpoint, boundary service and positive concurrency required", ErrInvalidEvidence)
	}
	return nil
}
func New(cfg Config) (*Producer, error) {
	if err := ValidateConfig(cfg); err != nil {
		return nil, err
	}
	client := &http.Client{Transport: guardTransport{http.DefaultTransport}, CheckRedirect: func(*http.Request, []*http.Request) error { return ErrInvalidEvidence }}
	exporter, err := otlptracehttp.New(context.Background(), otlptracehttp.WithEndpointURL(cfg.Endpoint), otlptracehttp.WithHeaders(cfg.Headers), otlptracehttp.WithHTTPClient(client), otlptracehttp.WithTimeout(time.Minute), otlptracehttp.WithRetry(otlptracehttp.RetryConfig{Enabled: false}))
	if err != nil {
		return nil, err
	}
	completed := &completedProcessor{}
	limits := sdk.NewSpanLimits()
	limits.AttributeCountLimit = 64
	limits.AttributeValueLengthLimit = -1 // body is bounded by admission, never truncated by ambient SDK settings
	provider := sdk.NewTracerProvider(sdk.WithSampler(sdk.AlwaysSample()), sdk.WithRawSpanLimits(limits), sdk.WithResource(resource.NewSchemaless(attribute.String("service.name", cfg.ServiceName))), sdk.WithSpanProcessor(completed))
	lifetime, cancel := context.WithCancel(context.Background())
	return &Producer{config: cfg, logClient: client, provider: provider, exporter: exporter, completed: completed, slots: make(chan struct{}, cfg.MaxConcurrent), lifetime: lifetime, cancel: cancel}, nil
}

func (p *Producer) Publish(ctx context.Context, s Snapshot, parent string) (Reference, error) {
	if p == nil {
		return Reference{}, context.Canceled
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return Reference{}, context.Canceled
	}
	p.active.Add(1)
	p.mu.Unlock()
	defer p.active.Done()
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(p.lifetime, cancel)
	defer func() { stop(); cancel() }()
	if s.MASID == "" || s.Source == "" || s.Destination == "" {
		return Reference{}, ErrInvalidEvidence
	}
	if err := ctx.Err(); err != nil {
		return Reference{}, err
	}
	// A parent is correlation only. AlwaysSample prevents an untrusted parent
	// sampling flag from suppressing required authorization evidence.
	if parent != "" {
		extracted := propagation.TraceContext{}.Extract(trace.ContextWithSpanContext(ctx, trace.SpanContext{}), propagation.MapCarrier{"traceparent": parent})
		if !trace.SpanContextFromContext(extracted).IsValid() {
			return Reference{}, ErrInvalidEvidence
		}
		ctx = extracted
	}
	if parent == "" {
		if ref, ok := ctx.Value(parentReferenceKey{}).(Reference); ok {
			tid, te := trace.TraceIDFromHex(ref.TraceID)
			sid, se := trace.SpanIDFromHex(ref.SpanID)
			if te != nil || se != nil || !tid.IsValid() || !sid.IsValid() || tid.String() != ref.TraceID || sid.String() != ref.SpanID {
				return Reference{}, ErrInvalidEvidence
			}
			// Correlation only: these IDs do not describe a sampled decision.
			// AlwaysSample above decides evidence sampling independently.
			ctx = trace.ContextWithSpanContext(ctx, trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid}))
		}
	}
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	default:
		return Reference{}, ErrUnavailable
	}
	_, span := p.provider.Tracer("ioc-enforcement-boundary", trace.WithInstrumentationVersion("1")).Start(ctx, "ioc.http.proposed", trace.WithSpanKind(trace.SpanKindInternal))
	sc := span.SpanContext()
	ref := Reference{TraceID: sc.TraceID().String(), SpanID: sc.SpanID().String()}
	captured := make(chan sdk.ReadOnlySpan, 1)
	p.completed.pending.Store(sc.SpanID(), captured)
	body := string(s.Body)
	digest := sha256.Sum256(s.Body)
	// demo.* is the compatibility envelope already understood by the current
	// CF-selected SCOPE CE. ioc.* identifies the boundary schema/producer explicitly;
	// it is not an assertion of authenticated publisher provenance.
	span.SetAttributes(attribute.String("application_id", s.MASID), attribute.String("session.id", sessionID(s, ref)), attribute.String("agent_id", s.Source), attribute.String("demo.trace_id", ref.TraceID), attribute.String("demo.mas_id", s.MASID), attribute.String("demo.source_agent_id", s.Source), attribute.String("demo.destination_agent_id", s.Destination), attribute.String("demo.activity.phase", "proposed"), attribute.String("demo.activity.text", body), attribute.String("demo.activity.message", body), attribute.String("demo.activity.sha256", hex.EncodeToString(digest[:])), attribute.String("ioc.activity.schema", "ioc.proposed_activity.v1"), attribute.String("ioc.activity.producer", "envoy_boundary"), attribute.String("ioc.http.method", s.Method), attribute.String("ioc.http.path", s.Path), attribute.String("ioc.http.authority", s.Authority), attribute.String("ioc.http.content_type", s.ContentType), attribute.String("ioc.upstream_cluster", s.Cluster))
	span.End()
	var completed sdk.ReadOnlySpan
	select {
	case completed = <-captured:
	case <-ctx.Done():
		p.completed.pending.Delete(sc.SpanID())
		return ref, ctx.Err()
	}
	if err := p.exporter.ExportSpans(ctx, []sdk.ReadOnlySpan{completed}); err != nil {
		return ref, err
	}
	if s.ResponseDelivery {
		if err := p.publishDeliveryLog(ctx, s, ref); err != nil {
			return ref, err
		}
	}
	return ref, nil
}

func (p *Producer) Close() error {
	if p == nil {
		return nil
	}
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed = true
		p.cancel()
		p.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		done := make(chan struct{})
		go func() { p.active.Wait(); close(done) }()
		select {
		case <-done:
		case <-ctx.Done():
			p.closeErr = ctx.Err()
		}
		p.closeErr = errors.Join(p.closeErr, p.provider.Shutdown(ctx), p.exporter.Shutdown(ctx))
	})
	return p.closeErr
}

type completedProcessor struct{ pending sync.Map }

func (*completedProcessor) OnStart(context.Context, sdk.ReadWriteSpan) {}
func (p *completedProcessor) OnEnd(s sdk.ReadOnlySpan) {
	if ch, ok := p.pending.LoadAndDelete(s.SpanContext().SpanID()); ok {
		ch.(chan sdk.ReadOnlySpan) <- s
	}
}
func (*completedProcessor) Shutdown(context.Context) error   { return nil }
func (*completedProcessor) ForceFlush(context.Context) error { return nil }

// Validate the actual OTLP response, including partial rejection, before the
// SDK treats an HTTP 2xx as acceptance. Do not expose Collector response bodies.
type guardTransport struct{ base http.RoundTripper }

func (t guardTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	response, err := t.base.RoundTrip(r)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return nil, context.Canceled
		}
		var dns *net.DNSError
		var network net.Error
		availability := errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ETIMEDOUT) || errors.Is(err, syscall.EPIPE) || errors.As(err, &dns) || (errors.As(err, &network) && network.Timeout())
		if availability {
			return nil, errors.Join(ErrUnavailable, err)
		}
		// TLS identity/protocol and unclassified errors are never authority to
		// bypass enforcement under an availability-only fail-open posture.
		return nil, errors.Join(ErrInvalidEvidence, err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		response.Body.Close()
		if response.StatusCode == 429 || response.StatusCode >= 500 {
			return nil, ErrUnavailable
		}
		return nil, ErrInvalidEvidence
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, 65537))
	response.Body.Close()
	if err != nil {
		return nil, errors.Join(ErrUnavailable, err)
	}
	if len(raw) > 65536 {
		return nil, ErrInvalidEvidence
	}
	if len(raw) > 0 {
		result := &collector.ExportTraceServiceResponse{}
		if !strings.HasPrefix(response.Header.Get("Content-Type"), "application/x-protobuf") || proto.Unmarshal(raw, result) != nil {
			return nil, ErrInvalidEvidence
		}
		if partial := result.PartialSuccess; partial != nil && (partial.RejectedSpans != 0 || partial.ErrorMessage != "") {
			return nil, ErrInvalidEvidence
		}
	}
	response.Body = io.NopCloser(strings.NewReader(string(raw)))
	return response, nil
}
