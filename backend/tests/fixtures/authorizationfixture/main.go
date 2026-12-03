// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// authorizationfixture is an isolated CF and upstream test double.
// It exercises Envoy authorization, forwarding, and final audit.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	cf "github.com/ioc-project/cognition-fabric/api/enforcement/v1"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

type fixture struct {
	cf.UnimplementedEnforcementServer
	mu       sync.Mutex
	records  []*cf.AuditRecord
	calls    map[string]int
	upstream map[string]string
}

func (f *fixture) GetDisposition(_ context.Context, in *cf.GetDispositionRequest) (*cf.GetDispositionResponse, error) {
	p := in.GetPayload()
	f.mu.Lock()
	defer f.mu.Unlock()
	traceID, traceErr := trace.TraceIDFromHex(p.GetTraceId())
	spanID, spanErr := trace.SpanIDFromHex(p.GetSpanId())
	if traceErr != nil || spanErr != nil || !traceID.IsValid() || !spanID.IsValid() {
		return nil, status.Error(codes.InvalidArgument, "invalid activity reference")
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
func (f *fixture) AppendAuditRecord(_ context.Context, in *cf.AppendAuditRecordRequest) (*cf.AppendAuditRecordResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.records = append(f.records, proto.Clone(in.GetRecord()).(*cf.AuditRecord))
	return &cf.AppendAuditRecordResponse{AuditRecordId: in.GetRecord().GetAuditRecordId()}, nil
}
func main() {
	f := &fixture{calls: map[string]int{}, upstream: map[string]string{}}
	listener, err := net.Listen("tcp", ":50051")
	if err != nil {
		log.Fatal(err)
	}
	server := grpc.NewServer()
	cf.RegisterEnforcementServer(server, f)
	go func() { log.Fatal(server.Serve(listener)) }()
	mux := http.NewServeMux()
	mux.HandleFunc("/evidence", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		records := []json.RawMessage{}
		for _, record := range f.records {
			raw, _ := protojson.Marshal(record)
			records = append(records, raw)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"cf": f.calls, "upstream": f.upstream, "records": records})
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
