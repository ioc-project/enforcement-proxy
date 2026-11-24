// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Command composedfixture is a test double of the published CF contract, not CF.
// Its separate upstream Handler counts actual forwarded requests independently
// of the proxy's audit assertions. Never deploy this as a policy service.
package application

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	cfpb "github.com/ioc-project/cognition-fabric/api/enforcement/v1"
	cfaudit "github.com/ioc-project/cognition-fabric/cfn/pkg/audit"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

type fixture struct {
	cfpb.UnimplementedEnforcementServer
	mu               sync.Mutex
	upstream         map[string]int
	cf               map[string]int
	verdicts         map[string]controlledVerdict
	requests         []referenceObservation
	auditRecords     []*cfpb.AuditRecord
	auditUnavailable bool
}

func (f *fixture) GetDisposition(_ context.Context, in *cfpb.GetDispositionRequest) (*cfpb.GetDispositionResponse, error) {
	p := in.GetPayload()
	if reply, handled, err := f.controlledDisposition(in); handled {
		return reply, err
	}
	if p.GetMasId() != "fixture-mas" || p.GetSourceAgentId() != "fixture-source" || p.GetTraceId() == "" {
		return nil, status.Error(codes.InvalidArgument, "unexpected fixture references")
	}
	if in.GetExtra()["ioc.adapter"] == "shadi_verifier" && in.GetExtra()["ioc.observe.event_id"] != "event-"+p.GetTraceId() {
		return nil, status.Error(codes.InvalidArgument, "missing SHADi event reference")
	}
	f.mu.Lock()
	f.cf[p.GetDestinationAgentId()]++
	f.mu.Unlock()
	switch p.GetDestinationAgentId() {
	case "inbound-allow", "outbound-allow", "upstream-reset", "upstream-timeout", "upstream-503":
		return &cfpb.GetDispositionResponse{Action: cfpb.GetDispositionResponse_ACTION_ALLOW}, nil
	case "block":
		return &cfpb.GetDispositionResponse{Action: cfpb.GetDispositionResponse_ACTION_BLOCK}, nil
	case "outage":
		return nil, status.Error(codes.Unavailable, "controlled CF contract fixture outage")
	default:
		return nil, status.Error(codes.InvalidArgument, "unknown fixture destination")
	}
}

// AppendAuditRecord is a TEST-ONLY in-memory CFN receiver on the enforcement endpoint.
func (f *fixture) AppendAuditRecord(_ context.Context, in *cfpb.AppendAuditRecordRequest) (*cfpb.AppendAuditRecordResponse, error) {
	if err := cfaudit.ValidateProxyRecord(in.GetRecord()); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.auditUnavailable {
		return nil, status.Error(codes.Unavailable, "controlled CFN audit append outage")
	}
	f.auditRecords = append(f.auditRecords, proto.Clone(in.Record).(*cfpb.AuditRecord))
	return &cfpb.AppendAuditRecordResponse{AuditRecordId: in.Record.AuditRecordId}, nil
}

func (f *fixture) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/audit-records", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		records := []json.RawMessage{}
		for _, record := range f.auditRecords {
			raw, _ := protojson.Marshal(record)
			records = append(records, raw)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"records": records})
	})
	mux.HandleFunc("/test/audit-availability", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var control struct {
			Available *bool `json:"available"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&control); err != nil || control.Available == nil {
			http.Error(w, "available boolean is required", http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.auditUnavailable = !*control.Available
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(control)
	})
	f.registerMCP(mux)
	f.registerControls(mux)
	mux.HandleFunc("/counts", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"upstream": f.upstream, "cf": f.cf})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.upstream[r.URL.Path]++
		f.mu.Unlock()
		switch r.URL.Path {
		case "/agent-execute":
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 65536))
			if err != nil {
				http.Error(w, "invalid fixture body", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"response": string(body)})
			return
		case "/upstream-reset":
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		case "/upstream-timeout":
			// The Handler ran, proving connection establishment, but sends no headers.
			<-r.Context().Done()
			return
		case "/upstream-503":
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_, _ = fmt.Fprintln(w, r.Header.Get("traceparent"))
	})

	return mux
}

func Main() {
	if len(os.Args) == 3 && os.Args[1] == "--mcp-call" {
		response, err := RunMCPCall([]byte(os.Args[2]))
		if err != nil {
			log.Fatal(err)
		}
		if err = json.NewEncoder(os.Stdout).Encode(response); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) == 2 && (os.Args[1] == "--healthcheck" || os.Args[1] == "--counts") {
		client := &http.Client{Timeout: 2 * time.Second}
		response, err := client.Get("http://127.0.0.1:8080/counts")
		if err != nil {
			os.Exit(1)
		}
		defer response.Body.Close()
		if os.Args[1] == "--counts" {
			if _, err := io.Copy(os.Stdout, io.LimitReader(response.Body, 1024*1024)); err != nil {
				log.Fatal(err)
			}
		}
		if response.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		return
	}
	f := NewFixture()
	listener, err := net.Listen("tcp", ":50051")
	if err != nil {
		log.Fatal(err)
	}
	server := grpc.NewServer()
	cfpb.RegisterEnforcementServer(server, f)
	go func() { log.Fatal(server.Serve(listener)) }()
	log.Print("TEST FIXTURE ONLY: published CF allow/block/Unavailable contract and counted upstream")
	log.Fatal((&http.Server{Addr: ":8080", Handler: f.Handler(), ReadHeaderTimeout: 5 * time.Second}).ListenAndServe())
}

func NewFixture() *fixture {
	return &fixture{upstream: map[string]int{}, cf: map[string]int{}, verdicts: map[string]controlledVerdict{}}
}
