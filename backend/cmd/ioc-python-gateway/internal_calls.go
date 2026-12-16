// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditdelivery"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimeconfig"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type pendingCall struct {
	record req.Record
	timer  *time.Timer
}

// Only explicitly selected in-process handoffs enter this listener. It never
// receives application arguments and never forwards a model or tool request.
type handoffs struct {
	service         mediation.Service
	mas             string
	agents, callers map[string]string
	mu              sync.Mutex
	pending         map[string]pendingCall
	active          runtimegate.Checker
	slots           chan struct{}
}

func (h *handoffs) finish(id, caller, outcome string) bool {
	h.mu.Lock()
	pending, ok := h.pending[id]
	if !ok || pending.record.SourceAgentID != caller {
		h.mu.Unlock()
		return false
	}
	pending.timer.Stop()
	record := pending.record
	delete(h.pending, id)
	h.mu.Unlock()
	<-h.slots
	switch outcome {
	case "completed":
		record.UpstreamInvocation = req.UpstreamCompleted
	case "canceled":
		record.UpstreamInvocation = req.UpstreamNotCalled
		record.AppliedOutcome = req.OutcomeDegraded
		record.DegradationReason = "canceled_before_upstream"
	}
	record.BoundaryEvidence = map[string]string{"python_handoff": outcome}
	h.audit(record)
	return true
}

func (h *handoffs) audit(record req.Record) {
	if err := h.service.RecordFinal(context.Background(), record); err != nil {
		log.Print("internal handoff audit enqueue failed")
	}
}

func (h *handoffs) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" || r.ContentLength != 0 || r.URL.RawQuery != "" || r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.VerifiedChains[0][0].URIs) != 1 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	source := h.callers[r.TLS.VerifiedChains[0][0].URIs[0].String()]
	if source == "" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if id, ok := strings.CutPrefix(r.URL.Path, "/finish/"); ok {
		outcome := r.Header.Get("Ioc-Outcome")
		if (outcome != "completed" && outcome != "attempted" && outcome != "canceled") || !h.finish(id, source, outcome) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	target, ok := strings.CutPrefix(r.URL.Path, "/authorize/")
	dest := h.agents[target]
	if !ok || dest == "" || dest == source || len(r.Header.Values("Traceparent")) != 1 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	tid, sid, err := mediation.ActivityReference(r.Context(), map[string]any{"traceparent": r.Header.Get("Traceparent")})
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if h.active.Check() != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	select {
	case h.slots <- struct{}{}:
	default:
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	meta := mediation.Metadata{MASID: h.mas, SourceAgentID: source, DestinationAgentID: dest, Transport: cf.TransportHTTP,
		Protocol: "python", Route: "/internal/" + target, ItemKind: cf.ItemKindL9Message, OperatingModel: "white-box"}
	d, err := h.service.Mediate(r.Context(), mediation.Input{Metadata: meta, TraceID: tid, SpanID: sid})
	if d.Allow && (h.active.Check() != nil || r.Context().Err() != nil) {
		d.Allow = false
		d.Record.UpstreamInvocation = req.UpstreamNotCalled
		d.Record.AppliedOutcome = req.OutcomeDegraded
		d.Record.DegradationReason = "canceled_before_upstream"
		err = runtimegate.ErrInactive
	}
	if err != nil || !d.Allow {
		<-h.slots
		h.audit(d.Record)
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
		} else {
			w.WriteHeader(http.StatusForbidden)
		}
		return
	}
	// Finalization is single-use, scoped to the same client certificate, and
	// never performs a second evaluation. Missing receipts cannot prove completion.
	id := d.Record.ID
	h.mu.Lock()
	timer := time.AfterFunc(5*time.Minute, func() { h.finish(id, source, "unconfirmed") })
	h.pending[id] = pendingCall{record: d.Record, timer: timer}
	h.mu.Unlock()
	w.Header().Set("Ioc-Receipt", id)
	w.WriteHeader(http.StatusNoContent)
}

type handoffMetrics struct{}

func (handoffMetrics) Dropped(n int64)     { log.Printf("internal audit dropped: %d", n) }
func (handoffMetrics) DeliveryFailure()    { log.Print("internal audit delivery failed") }
func (handoffMetrics) QueueDepth(int64)    {}
func (handoffMetrics) QueueCapacity(int64) {}

func serveHandoffs(in input, root string, sans map[string]string, state runtimegate.State, done chan<- error) (func(), error) {
	gate, err := runtimegate.NewFile("/tmp/control/control.json", state.Epoch, state.Generation)
	if err != nil {
		return nil, err
	}
	cfg, err := runtimeconfig.ConnectionFromEnv(os.Getenv)
	if err != nil {
		return nil, err
	}
	cert, err := tls.LoadX509KeyPair(root+"/envoy/server.crt", root+"/envoy/server.key")
	if err != nil {
		return nil, err
	}
	ca, err := os.ReadFile(root + "/envoy/ca.crt")
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, errors.New("missing handoff CA")
	}
	callers := map[string]string{}
	for key, id := range in.Agents {
		san := sans["client-"+key]
		if san == "" {
			return nil, errors.New("missing caller SAN")
		}
		callers[san] = id
	}
	listener, err := net.Listen("tcp", fmt.Sprintf(":%d", in.InternalPort))
	if err != nil {
		return nil, err
	}
	client := cf.NewRetryingClient(cfg.CF)
	queue, err := auditdelivery.New(context.Background(), client, cfg.AuditQueueCapacity, cfg.AuditRPCTimeout, handoffMetrics{})
	if err != nil {
		listener.Close()
		client.Close()
		return nil, err
	}
	h := &handoffs{service: mediation.Service{CF: client, Store: queue, FailurePosture: mediation.FailClosed},
		mas: in.MAS, agents: in.Agents, callers: callers, pending: map[string]pendingCall{}, active: gate, slots: make(chan struct{}, cfg.AuditQueueCapacity)}
	server := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 4096}
	secure := tls.NewListener(listener, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool})
	go func() { done <- server.Serve(secure) }()
	return func() { server.Close(); queue.Close(); client.Close() }, nil
}
