// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package activity

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	collector "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	logs "go.opentelemetry.io/proto/otlp/logs/v1"
	resource "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"
)

func sessionID(s Snapshot, ref Reference) string {
	if s.SessionID != "" {
		return s.SessionID
	}
	return ref.TraceID
}

// The held response is input to a proposed delivery operation. It is not an
// assertion that the remote agent emitted an Observe event or delivery occurred.
// SCOPE's existing event exporter normalizes this OTLP log for the current CE.
func (p *Producer) publishDeliveryLog(ctx context.Context, s Snapshot, ref Reference) error {
	str := func(k, v string) *common.KeyValue {
		return &common.KeyValue{Key: k, Value: &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: v}}}
	}
	tid, _ := hex.DecodeString(ref.TraceID)
	sid, _ := hex.DecodeString(ref.SpanID)
	now := time.Now()
	digest := sha256.Sum256(append([]byte(ref.TraceID+ref.SpanID), s.Body...))
	attrs := []*common.KeyValue{str("event.name", "tool.started"), str("event.time", now.UTC().Format(time.RFC3339Nano)), str("event.id", hex.EncodeToString(digest[:])), str("session.id", sessionID(s, ref)), str("application_id", s.MASID), str("tool.name", "ioc.a2a.deliver_response"), str("tool.input", string(s.Body)), str("tool.call.id", ref.SpanID), str("tool.execution.kind", "client"), str("ioc.activity.producer", "envoy_boundary"), str("ioc.activity.phase", "response_delivery"), str("source.agent", s.Source), str("target.agent", s.Destination), {Key: "snapshot.version", Value: &common.AnyValue{Value: &common.AnyValue_IntValue{IntValue: 1}}}}
	request := &collector.ExportLogsServiceRequest{ResourceLogs: []*logs.ResourceLogs{{Resource: &resource.Resource{Attributes: []*common.KeyValue{str("service.name", p.config.ServiceName)}}, ScopeLogs: []*logs.ScopeLogs{{Scope: &common.InstrumentationScope{Name: "ioc-enforcement-boundary", Version: "1"}, LogRecords: []*logs.LogRecord{{TimeUnixNano: uint64(now.UnixNano()), ObservedTimeUnixNano: uint64(now.UnixNano()), TraceId: tid, SpanId: sid, SeverityNumber: logs.SeverityNumber_SEVERITY_NUMBER_INFO, SeverityText: "INFO", Body: &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: "tool.started"}}, Attributes: attrs}}}}}}}
	raw, err := proto.Marshal(request)
	if err != nil {
		return ErrInvalidEvidence
	}
	endpoint, _ := url.Parse(p.config.Endpoint)
	endpoint.Path = strings.TrimSuffix(endpoint.Path, "/v1/traces") + "/v1/logs"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(raw))
	if err != nil {
		return ErrInvalidEvidence
	}
	req.Header.Set("Content-Type", "application/x-protobuf")
	for k, v := range p.config.Headers {
		req.Header.Set(k, v)
	}
	response, err := p.logClient.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	raw, err = io.ReadAll(io.LimitReader(response.Body, 65537))
	if err != nil {
		return fmt.Errorf("%w: response log export", ErrUnavailable)
	}
	var result collector.ExportLogsServiceResponse
	if len(raw) > 65536 || proto.Unmarshal(raw, &result) != nil || result.GetPartialSuccess().GetRejectedLogRecords() != 0 {
		return ErrInvalidEvidence
	}
	return nil
}
