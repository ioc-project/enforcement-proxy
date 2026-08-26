// Package filter is the Envoy-facing adapter boundary. Envoy-specific ABI
// bindings call Filter.Process; it deliberately contains no decision logic.
package filter

import (
	"context"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
)

type Request struct{ mediation.Input }
type Result struct {
	Allow    bool
	RecordID string
	decision mediation.Decision
}
type Filter struct {
	Mediation mediation.Service
	Metadata  mediation.MetadataProvider
}

func (f Filter) Process(ctx context.Context, in Request) (Result, error) {
	d, err := f.Mediation.Mediate(ctx, in.Input)
	return Result{Allow: d.Allow, RecordID: d.Record.ID, decision: d}, err
}

// ProcessConfigured is the binding entry point for HTTP-capable transports.
// An unconfigured route is deliberately passed through: only a future L9/tool
// adapter may mark traffic as an in-scope mediated item.
func (f Filter) ProcessConfigured(ctx context.Context, attrs mediation.Attributes, contentType string, body []byte, traceID string) (Result, bool, error) {
	metadata, configured := f.Metadata.Resolve(ctx, attrs)
	if !configured {
		return Result{}, false, nil
	}
	d, err := f.Mediation.Mediate(ctx, mediation.Input{MASID: metadata.MASID, SourceAgentID: metadata.SourceAgentID, DestinationAgentID: metadata.DestinationAgentID, TraceID: traceID, Protocol: attrs.Protocol, Route: attrs.Route, ItemKind: metadata.ItemKind, OperatingModel: metadata.OperatingModel, ContentType: contentType, Body: body})
	return Result{Allow: d.Allow, RecordID: d.Record.ID, decision: d}, true, err
}

// CompleteUpstream updates the audit record after the upstream call completes.
// Callers must invoke this for allowed requests once the upstream responds.
func (f Filter) CompleteUpstream(ctx context.Context, r Result) error {
	return f.Mediation.CompleteUpstream(ctx, r.decision.Record)
}
