// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// tracebridgefixture records protocol-fixture evidence for the real Envoy
// trace bridge regression. It has no CF policy, OXP or persistent journal role.
package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	cf "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	"go.opentelemetry.io/otel/trace"
	collector "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

type spanEvidence struct {
	TraceID      string            `json:"traceId"`
	SpanID       string            `json:"spanId"`
	ParentSpanID string            `json:"parentSpanId"`
	Name         string            `json:"name"`
	Flags        uint32            `json:"flags"`
	Attributes   map[string]string `json:"attributes"`
}

type upstreamEvidence struct {
	Path    string      `json:"path"`
	Body    string      `json:"body"`
	Headers http.Header `json:"headers"`
}

type fixture struct {
	api.UnimplementedAuditServiceServer
	collector.UnimplementedTraceServiceServer
	mu         sync.Mutex
	spans      []spanEvidence
	activities map[string]string
	records    []*api.AuditRecord
	calls      []*cf.GetDispositionRequest
	upstream   []upstreamEvidence
}

// Keep the CF and proxy journal servers distinct: their append RPCs use
// different generated message types despite sharing the method name.
type dispositionServer struct {
	cf.UnimplementedEnforcementServer
	fixture *fixture
}

func (s *dispositionServer) GetDisposition(ctx context.Context, in *cf.GetDispositionRequest) (*cf.GetDispositionResponse, error) {
	return s.fixture.GetDisposition(ctx, in)
}

func (f *fixture) GetDisposition(_ context.Context, in *cf.GetDispositionRequest) (*cf.GetDispositionResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, proto.Clone(in).(*cf.GetDispositionRequest))
	p := in.GetPayload()
	tid, te := trace.TraceIDFromHex(p.GetTraceId())
	sid, se := trace.SpanIDFromHex(p.GetSpanId())
	if te != nil || se != nil || !tid.IsValid() || !sid.IsValid() || p.GetMasId() != "test-mas" || p.GetSourceAgentId() != "source" || len(in.GetExtra()) != 2 {
		return nil, status.Error(codes.InvalidArgument, "invalid reference-only fixture request")
	}
	if strings.HasPrefix(p.GetDestinationAgentId(), "boundary") {
		if _, ok := f.activities[p.GetTraceId()+"/"+p.GetSpanId()]; !ok {
			return nil, status.Error(codes.InvalidArgument, "boundary reference not published before CF")
		}
	}
	return &cf.GetDispositionResponse{Action: cf.GetDispositionResponse_ACTION_ALLOW}, nil
}

func (f *fixture) AppendAuditRecord(_ context.Context, in *api.AppendAuditRecordRequest) (*api.AppendAuditRecordResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.records = append(f.records, proto.Clone(in.GetRecord()).(*api.AuditRecord))
	return &api.AppendAuditRecordResponse{AuditRecordId: in.GetRecord().GetAuditRecordId()}, nil
}

func (f *fixture) collect(request *collector.ExportTraceServiceRequest, boundaryOnly bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, resource := range request.ResourceSpans {
		for _, scope := range resource.ScopeSpans {
			for _, span := range scope.Spans {
				attrs := map[string]string{}
				for _, attr := range span.Attributes {
					attrs[attr.Key] = attr.Value.GetStringValue()
				}
				if span.EndTimeUnixNano == 0 {
					return status.Error(codes.InvalidArgument, "unfinished span")
				}
				boundary := attrs["ioc.activity.schema"] == "ioc.proposed_activity.v1"
				if boundaryOnly && (!boundary || attrs["demo.mas_id"] != "test-mas") {
					return status.Error(codes.InvalidArgument, "invalid boundary evidence")
				}
				evidence := spanEvidence{TraceID: hex.EncodeToString(span.TraceId), SpanID: hex.EncodeToString(span.SpanId), ParentSpanID: hex.EncodeToString(span.ParentSpanId), Name: span.Name, Flags: span.Flags, Attributes: attrs}
				f.spans = append(f.spans, evidence)
				if boundary {
					f.activities[evidence.TraceID+"/"+evidence.SpanID] = attrs["demo.activity.message"]
				}
			}
		}
	}
	return nil
}

func (f *fixture) Export(_ context.Context, in *collector.ExportTraceServiceRequest) (*collector.ExportTraceServiceResponse, error) {
	if err := f.collect(in, false); err != nil {
		return nil, err
	}
	return &collector.ExportTraceServiceResponse{}, nil
}

func (f *fixture) collectHTTP(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 2*1024*1024))
	if err != nil {
		http.Error(w, "read", 400)
		return
	}
	in := &collector.ExportTraceServiceRequest{}
	if proto.Unmarshal(raw, in) != nil {
		http.Error(w, "protobuf", 400)
		return
	}
	if err := f.collect(in, true); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	w.Header().Set("Content-Type", "application/x-protobuf")
}

func rawMessages[T proto.Message](values []T) []json.RawMessage {
	result := []json.RawMessage{}
	for _, value := range values {
		raw, _ := protojson.Marshal(value)
		result = append(result, raw)
	}
	return result
}

func main() {
	f := &fixture{activities: map[string]string{}, spans: []spanEvidence{}, upstream: []upstreamEvidence{}}
	listener, err := net.Listen("tcp", ":50051")
	if err != nil {
		log.Fatal(err)
	}
	server := grpc.NewServer()
	cf.RegisterEnforcementServer(server, &dispositionServer{fixture: f})
	api.RegisterAuditServiceServer(server, f)
	collector.RegisterTraceServiceServer(server, f)
	go func() { log.Fatal(server.Serve(listener)) }()
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/traces", f.collectHTTP)
	mux.HandleFunc("/evidence", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"spans": f.spans, "activities": f.activities, "cfRequests": rawMessages(f.calls), "records": rawMessages(f.records), "upstream": f.upstream})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1048576))
		f.mu.Lock()
		f.upstream = append(f.upstream, upstreamEvidence{Path: r.URL.Path, Body: string(body), Headers: r.Header.Clone()})
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"traceparent": r.Header.Get("traceparent"), "tracestate": r.Header.Get("tracestate"), "headers": r.Header})
	})
	log.Fatal((&http.Server{Addr: ":8080", Handler: mux, ReadHeaderTimeout: 5 * time.Second}).ListenAndServe())
}
