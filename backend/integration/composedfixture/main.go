// Command composedfixture is a test double of the published CF contract, not CF.
// Its separate upstream handler counts actual forwarded requests independently
// of the proxy's audit assertions. Never deploy this as a policy service.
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

	cfpb "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type fixture struct {
	cfpb.UnimplementedEnforcementServer
	mu       sync.Mutex
	upstream map[string]int
	cf       map[string]int
}

func (f *fixture) GetDisposition(_ context.Context, in *cfpb.GetDispositionRequest) (*cfpb.GetDispositionResponse, error) {
	p := in.GetPayload()
	if p.GetMasId() != "fixture-mas" || p.GetSourceAgentId() != "fixture-source" || p.GetTraceId() == "" {
		return nil, status.Error(codes.InvalidArgument, "unexpected fixture references")
	}
	if in.GetExtra()["ioc.adapter"] == "shadi_verifier" && in.GetExtra()["ioc.observe.precall_event_id"] != "native-"+p.GetTraceId() {
		return nil, status.Error(codes.InvalidArgument, "missing SHADi pre-call reference")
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

func main() {
	f := &fixture{upstream: map[string]int{}, cf: map[string]int{}}
	listener, err := net.Listen("tcp", ":50051")
	if err != nil {
		log.Fatal(err)
	}
	server := grpc.NewServer()
	cfpb.RegisterEnforcementServer(server, f)
	go func() { log.Fatal(server.Serve(listener)) }()
	mux := http.NewServeMux()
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
			// The handler ran, proving connection establishment, but sends no headers.
			<-r.Context().Done()
			return
		case "/upstream-503":
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_, _ = fmt.Fprintln(w, r.Header.Get("traceparent"))
	})
	log.Print("TEST FIXTURE ONLY: published CF allow/block/Unavailable contract and counted upstream")
	log.Fatal((&http.Server{Addr: ":8080", Handler: mux, ReadHeaderTimeout: 5 * time.Second}).ListenAndServe())
}
