// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package application

import (
	"context"
	"encoding/json"
	"fmt"
	"google.golang.org/grpc"
	"log"
	"net"
	"net/http"
	"os"
	"sync"

	cf "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
)

type fixture struct {
	cf.UnimplementedEnforcementServer
	mu         sync.Mutex
	References []map[string]string `json:"references"`
	Calls      map[string]int      `json:"cf"`
	Upstream   map[string]int      `json:"upstream"`
}

func (f *fixture) save() { b, _ := json.Marshal(f); _ = os.WriteFile("/tmp/counts.json", b, 0600) }
func (f *fixture) GetDisposition(_ context.Context, r *cf.GetDispositionRequest) (*cf.GetDispositionResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := r.GetPayload()
	d := p.GetDestinationAgentId()
	f.References = append(f.References, map[string]string{"mas": p.GetMasId(), "source": p.GetSourceAgentId(), "destination": d, "trace": p.GetTraceId(), "span": p.GetSpanId()})
	f.Calls[d]++
	f.save()
	a := cf.GetDispositionResponse_ACTION_ALLOW
	if _, e := os.Stat("/tmp/block"); e == nil {
		a = cf.GetDispositionResponse_ACTION_BLOCK
	}
	return &cf.GetDispositionResponse{Action: a}, nil
}
func (f *fixture) AppendAuditRecord(_ context.Context, r *cf.AppendAuditRecordRequest) (*cf.AppendAuditRecordResponse, error) {
	return &cf.AppendAuditRecordResponse{AuditRecordId: r.GetRecord().GetAuditRecordId()}, nil
}
func Main() {
	f := &fixture{Calls: map[string]int{}, Upstream: map[string]int{}}
	f.save()
	if os.Getenv("ROLE") == "cf" {
		s := grpc.NewServer()
		cf.RegisterEnforcementServer(s, f)
		l, e := net.Listen("tcp", ":50051")
		if e != nil {
			log.Fatal(e)
		}
		log.Fatal(s.Serve(l))
	}
	go func() {
		a, _ := net.ResolveUDPAddr("udp", ":18080")
		s, e := net.ListenUDP("udp", a)
		if e != nil {
			log.Fatal(e)
		}
		b := make([]byte, 65536)
		for {
			_, _, e = s.ReadFromUDP(b)
			if e != nil {
				return
			}
			f.mu.Lock()
			f.Upstream["UDP18080"]++
			f.save()
			f.mu.Unlock()
		}
	}()
	fmt.Println("synthetic receiver started")
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.Upstream[r.Method+" "+r.URL.Path]++
		f.save()
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"jsonrpc":"2.0","id":"1","result":{"ok":true}}`))
	})
	log.Fatal(http.ListenAndServe(":8080", nil))
}
