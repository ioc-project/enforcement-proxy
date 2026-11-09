// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// boundaryfixture is an isolated Collector/CF/journal/upstream test double.
// It demonstrates adapter ordering, not production CE/OXP qualification.
package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	cf "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	collector "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

type fixture struct {
	api.UnimplementedAuditServiceServer
	mu         sync.Mutex
	activities map[string]string
	records    []*api.AuditRecord
	calls      map[string]int
	upstream   map[string]string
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
	p := in.GetPayload()
	f.mu.Lock()
	defer f.mu.Unlock()
	key := p.GetTraceId() + "/" + p.GetSpanId()
	if _, ok := f.activities[key]; !ok {
		return nil, status.Error(codes.InvalidArgument, "CF received a reference before publication")
	}
	if p.GetMasId() != "test-mas" || p.GetSourceAgentId() != "source" || len(in.GetExtra()) != 2 {
		return nil, status.Error(codes.InvalidArgument, "wrong reference-only scope")
	}
	f.calls[p.GetDestinationAgentId()]++
	action := cf.GetDispositionResponse_ACTION_ALLOW
	if p.GetDestinationAgentId() == "block" {
		action = cf.GetDispositionResponse_ACTION_BLOCK
	}
	return &cf.GetDispositionResponse{Action: action}, nil
}
func (f *fixture) AppendAuditRecord(_ context.Context, in *api.AppendAuditRecordRequest) (*api.AppendAuditRecordResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.records = append(f.records, proto.Clone(in.GetRecord()).(*api.AuditRecord))
	return &api.AppendAuditRecordResponse{AuditRecordId: in.GetRecord().GetAuditRecordId()}, nil
}
func (f *fixture) collector(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 2*1024*1024))
	if err != nil {
		http.Error(w, "read", 400)
		return
	}
	request := &collector.ExportTraceServiceRequest{}
	if proto.Unmarshal(raw, request) != nil {
		http.Error(w, "protobuf", 400)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, resource := range request.ResourceSpans {
		for _, scope := range resource.ScopeSpans {
			for _, span := range scope.Spans {
				attrs := map[string]string{}
				for _, attr := range span.Attributes {
					attrs[attr.Key] = attr.Value.GetStringValue()
				}
				if span.EndTimeUnixNano == 0 || attrs["ioc.activity.schema"] != "ioc.proposed_activity.v1" || attrs["demo.mas_id"] != "test-mas" {
					http.Error(w, "invalid evidence", 400)
					return
				}
				f.activities[hex.EncodeToString(span.TraceId)+"/"+hex.EncodeToString(span.SpanId)] = attrs["demo.activity.message"]
			}
		}
	}
	w.Header().Set("Content-Type", "application/x-protobuf")
}
func main() {
	f := &fixture{activities: map[string]string{}, calls: map[string]int{}, upstream: map[string]string{}}
	listener, err := net.Listen("tcp", ":50051")
	if err != nil {
		log.Fatal(err)
	}
	server := grpc.NewServer()
	cf.RegisterEnforcementServer(server, &dispositionServer{fixture: f})
	api.RegisterAuditServiceServer(server, f)
	go func() { log.Fatal(server.Serve(listener)) }()
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/traces", f.collector)
	mux.HandleFunc("/evidence", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		records := []json.RawMessage{}
		for _, record := range f.records {
			raw, _ := protojson.Marshal(record)
			records = append(records, raw)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"activities": f.activities, "cf": f.calls, "upstream": f.upstream, "records": records})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1048576))
		f.mu.Lock()
		f.upstream[r.URL.Path] = string(body)
		f.mu.Unlock()
		_, _ = fmt.Fprintln(w, "forwarded")
	})
	log.Fatal((&http.Server{Addr: ":8080", Handler: mux, ReadHeaderTimeout: 5 * time.Second}).ListenAndServe())
}
