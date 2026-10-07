package oxp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

type Proposal struct {
	Reference
	Context   context.Context
	span      trace.Span
	provider  *sdktrace.TracerProvider
	exporter  sdktrace.SpanExporter
	completed chan sdktrace.ReadOnlySpan
}

// Begin creates the actual proposed activity span with the OTel SDK's default
// ID generator. A supplied carrier is a parent, never a forced child span ID.
func (c Client) Begin(ctx context.Context, scope Reference, parent string) (*Proposal, error) {
	if scope.MASID == "" || scope.Source == "" || scope.Destination == "" {
		return nil, fmt.Errorf("invalid activity scope")
	}
	if parent != "" {
		if _, err := ParseTraceparent(parent); err != nil {
			return nil, err
		}
		ctx = propagation.TraceContext{}.Extract(ctx, propagation.MapCarrier{"traceparent": parent})
	}
	exporter, err := otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(c.OTLPURL), otlptracehttp.WithTimeout(time.Second), otlptracehttp.WithRetry(otlptracehttp.RetryConfig{Enabled: false}))
	if err != nil {
		return nil, err
	}
	completed := make(chan sdktrace.ReadOnlySpan, 1)
	res, err := resource.Merge(resource.Default(), resource.NewSchemaless(attribute.String("service.name", scope.Source)))
	if err != nil {
		_ = exporter.Shutdown(ctx)
		return nil, err
	}
	provider := sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.AlwaysSample()), sdktrace.WithResource(res), sdktrace.WithSpanProcessor(completedProcessor{completed: completed}))
	spanCtx, span := provider.Tracer("ioc-demo-proposed-activity", trace.WithInstrumentationVersion("1")).Start(ctx, "demo.a2a.proposed", trace.WithSpanKind(trace.SpanKindInternal))
	scope.TraceID = span.SpanContext().TraceID().String()
	scope.SpanID = span.SpanContext().SpanID().String()
	return &Proposal{Reference: scope, Context: spanCtx, span: span, provider: provider, exporter: exporter, completed: completed}, nil
}

func (p *Proposal) Traceparent() string {
	carrier := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(p.Context, carrier)
	return carrier["traceparent"]
}

// Publish ends and exports this real SDK span after attaching the exact message
// that will be submitted. The synchronous exporter returns collector failures;
// callers separately wait for read visibility before submission to the proxy.
func (p *Proposal) Publish(ctx context.Context, text string, message json.RawMessage) error {
	if len(message) == 0 || len(message) > 65536 || !json.Valid(message) || text == "" {
		return fmt.Errorf("invalid or oversized activity content")
	}
	hash := sha256.Sum256(message)
	p.span.SetAttributes(attribute.String("application_id", p.MASID), attribute.String("session.id", p.TraceID), attribute.String("agent_id", p.Source), attribute.String("demo.trace_id", p.TraceID), attribute.String("demo.mas_id", p.MASID), attribute.String("demo.source_agent_id", p.Source), attribute.String("demo.destination_agent_id", p.Destination), attribute.String("demo.activity.phase", "proposed"), attribute.String("demo.activity.text", text), attribute.String("demo.activity.message", string(message)), attribute.String("demo.activity.sha256", hex.EncodeToString(hash[:])))
	p.span.SetStatus(codes.Ok, "proposed activity published")
	p.span.End()
	select {
	case completed := <-p.completed:
		return p.exporter.ExportSpans(ctx, []sdktrace.ReadOnlySpan{completed})
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *Proposal) Close() {
	p.span.End()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = p.provider.Shutdown(ctx)
	_ = p.exporter.Shutdown(ctx)
}

// Capture the SDK's completed ReadOnlySpan without re-creating its IDs or data.
// Export is explicit so its error participates in the publication gate.
type completedProcessor struct{ completed chan sdktrace.ReadOnlySpan }

func (completedProcessor) OnStart(context.Context, sdktrace.ReadWriteSpan) {}
func (p completedProcessor) OnEnd(span sdktrace.ReadOnlySpan) {
	select {
	case p.completed <- span:
	default:
	}
}
func (completedProcessor) Shutdown(context.Context) error   { return nil }
func (completedProcessor) ForceFlush(context.Context) error { return nil }
