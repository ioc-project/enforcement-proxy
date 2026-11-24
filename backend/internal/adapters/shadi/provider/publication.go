// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/activity"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/protocolcontext"
	collector "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	logs "go.opentelemetry.io/proto/otlp/logs/v1"
	resource "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"
)

type eventPublisher struct{ client *http.Client }

// NewPublisher exports request-owned events to the existing local collector.
// The application never supplies the authorization span or event ID.
func NewPublisher(transport http.RoundTripper) *eventPublisher {
	if transport == nil {
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.Proxy = nil
		t.ForceAttemptHTTP2 = true
		transport = t
	}
	return &eventPublisher{client: &http.Client{Transport: transport, Timeout: time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (p *eventPublisher) Close() error { p.client.CloseIdleConnections(); return nil }

func (p *eventPublisher) Publish(ctx context.Context, s activity.Snapshot, parent string) (activity.Reference, error) {
	trace, ok := protocolcontext.ValidTraceparent(parent)
	if !ok || s.MASID == "" || s.Source == "" || s.Destination == "" || !json.Valid(s.Body) {
		return activity.Reference{}, errors.New("invalid provider activity")
	}
	var model struct {
		Model string `json:"model"`
	}
	if json.Unmarshal(s.Body, &model) != nil || strings.TrimSpace(model.Model) == "" {
		return activity.Reference{}, errors.New("provider model name required")
	}
	traceBytes, err := hex.DecodeString(trace)
	if err != nil {
		return activity.Reference{}, err
	}
	span := make([]byte, 8)
	if _, err = rand.Read(span); err != nil {
		return activity.Reference{}, err
	}
	if bytes.Equal(span, make([]byte, 8)) {
		return activity.Reference{}, errors.New("zero provider span")
	}
	reference := activity.Reference{TraceID: trace, SpanID: hex.EncodeToString(span)}
	now := time.Now().UTC()
	digest := sha256.Sum256(s.Body)
	attrs := map[string]string{
		"event.name": "llm.started", "event.time": now.Format(time.RFC3339Nano),
		"session.id": trace,
		"trace.id":   trace, "span.id": reference.SpanID,
		"application_id": s.MASID, "agent.name": s.Source,
		"llm.name": model.Model, "llm.call.id": reference.SpanID, "llm.input": string(s.Body),
		"operation.name":        "chat",
		"ioc.activity.producer": "shadi_provider", "ioc.activity.sha256": hex.EncodeToString(digest[:]),
		"ioc.activity.transport_traceparent": parent, "ioc.destination.id": s.Destination,
	}
	eventData, err := json.Marshal(attrs)
	if err != nil {
		return reference, err
	}
	eventDigest := sha256.Sum256(eventData)
	attrs["event.id"] = hex.EncodeToString(eventDigest[:])
	record := &logs.LogRecord{TimeUnixNano: uint64(now.UnixNano()), ObservedTimeUnixNano: uint64(now.UnixNano()),
		TraceId: traceBytes, SpanId: span, Flags: 1, SeverityText: "INFO", SeverityNumber: logs.SeverityNumber_SEVERITY_NUMBER_INFO,
		Body: &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: "llm.started"}}}
	for key, value := range attrs {
		record.Attributes = append(record.Attributes, &common.KeyValue{Key: key, Value: &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: value}}})
	}
	record.Attributes = append(record.Attributes, &common.KeyValue{Key: "snapshot.version", Value: &common.AnyValue{Value: &common.AnyValue_IntValue{IntValue: 1}}})
	packet := &collector.ExportLogsServiceRequest{
		ResourceLogs: []*logs.ResourceLogs{{
			Resource: &resource.Resource{Attributes: []*common.KeyValue{
				{Key: "service.name", Value: &common.AnyValue{
					Value: &common.AnyValue_StringValue{StringValue: "ioc-shadi-provider"},
				}},
				{Key: "application_id", Value: &common.AnyValue{
					Value: &common.AnyValue_StringValue{StringValue: s.MASID},
				}},
			}},
			ScopeLogs: []*logs.ScopeLogs{{
				Scope:      &common.InstrumentationScope{Name: "ioa_observe.runtime_events"},
				LogRecords: []*logs.LogRecord{record},
			}},
		}},
	}
	raw, err := proto.Marshal(packet)
	if err != nil {
		return reference, err
	}
	request, err := http.NewRequestWithContext(ctx, "POST", "http://otel-collector:4318/v1/logs", bytes.NewReader(raw))
	if err != nil {
		return reference, err
	}
	request.Header.Set("Content-Type", "application/x-protobuf")
	response, err := p.client.Do(request)
	if err != nil {
		return reference, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return reference, errors.New("provider activity export rejected")
	}
	reply, err := io.ReadAll(io.LimitReader(response.Body, 65537))
	if err != nil {
		return reference, err
	}
	var result collector.ExportLogsServiceResponse
	if len(reply) > 65536 || proto.Unmarshal(reply, &result) != nil || result.GetPartialSuccess().GetRejectedLogRecords() != 0 || strings.TrimSpace(result.GetPartialSuccess().GetErrorMessage()) != "" {
		return reference, errors.New("provider activity export incomplete")
	}
	return reference, nil
}
