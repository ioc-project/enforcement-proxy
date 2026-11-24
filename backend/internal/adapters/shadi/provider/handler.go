// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package provider mediates explicitly configured HTTP provider calls over private IPC.
package provider

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/activity"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/provider/configuration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/protocolcontext"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type Handler struct {
	publisher activity.Publisher
	config    configuration.Config
	core      mediation.Service
	gate      runtimegate.Checker
	client    *http.Client
	maxBody   int64
	slots     chan struct{}
}

func New(c configuration.Config, core mediation.Service, gate runtimegate.Checker, transport http.RoundTripper, maxBody int, publisher activity.Publisher) (*Handler, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if publisher == nil || gate == nil || core.CF == nil || core.Store == nil || maxBody < 1 || core.FailurePosture == mediation.FailOpen {
		return nil, errors.New("provider requires fail-closed mediation, activation and body limit")
	}
	if transport == nil {
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.Proxy = nil // A process environment variable cannot redirect trusted provider traffic.
		t.DisableCompression = true
		t.ForceAttemptHTTP2 = true
		t.ResponseHeaderTimeout = 30 * time.Second
		transport = t
	}
	// Copy operator-owned routes so callers cannot mutate active policy.
	c.Routes = append([]configuration.Route(nil), c.Routes...)
	return &Handler{publisher: publisher, config: c, core: core, gate: gate, maxBody: int64(maxBody), slots: make(chan struct{}, 32), client: &http.Client{Transport: transport, Timeout: 120 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	deny := func(code int) { http.Error(w, http.StatusText(code), code) }
	// Origin-form HTTP on the private socket only; CONNECT and proxy targets cannot become tunnels.
	if r.Method != "POST" || r.URL.IsAbs() || r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.RawPath != "" || r.RequestURI != r.URL.Path || r.Host != "provider.local" || len(r.Header.Values("Traceparent")) != 1 || r.Header.Get("Upgrade") != "" || !safeConnection(r.Header.Values("Connection")) || r.Header.Get("Proxy-Connection") != "" {
		deny(403)
		return
	}
	for _, key := range []string{"Content-Type", "Accept", "Authorization"} {
		if len(r.Header.Values(key)) > 1 {
			deny(400)
			return
		}
	}
	var route *configuration.Route
	for i := range h.config.Routes {
		if h.config.Routes[i].Path == r.URL.Path {
			route = &h.config.Routes[i]
			break
		}
	}
	if route == nil {
		deny(403)
		return
	}
	parent := r.Header.Get("Traceparent")
	trace, ok := protocolcontext.ValidTraceparent(parent)
	if !ok || !strings.HasPrefix(parent, "00-") || parent != strings.ToLower(parent) {
		deny(400)
		return
	}
	select {
	case h.slots <- struct{}{}:
		defer func() { <-h.slots }()
	default:
		deny(503)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, h.maxBody))
	if err != nil {
		deny(413)
		return
	}
	admission, err := runtimegate.Begin(h.gate)
	if err != nil {
		deny(503)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	if admission.Deadline().Before(time.Now().Add(4 * time.Second)) {
		cancel()
		ctx, cancel = context.WithDeadline(r.Context(), admission.Deadline())
	}
	in := mediation.Input{Metadata: mediation.Metadata{MASID: h.config.MASID, SourceAgentID: h.config.Source, DestinationAgentID: route.Destination, Protocol: "llm", Route: route.Path, ItemKind: cf.ItemKindL9Message, OperatingModel: "shadi_provider", Transport: cf.TransportHTTP}, TraceID: trace, SpanID: strings.Split(parent, "-")[2], ContentType: r.Header.Get("Content-Type"), Body: body}
	// The application carrier is correlation only. Publish the exact retained bytes
	// with operator-owned identities before requesting a decision on a fresh span.
	exportCtx, cancelExport := context.WithTimeout(ctx, time.Second)
	reference, exportErr := h.publisher.Publish(exportCtx, activity.Snapshot{Body: body,
		MASID: h.config.MASID, Source: h.config.Source, Destination: route.Destination,
		Method: r.Method, Path: route.Path, Authority: r.Host, ContentType: in.ContentType}, parent)
	cancelExport()
	if exportErr != nil || reference.TraceID != trace || reference.SpanID == in.SpanID {
		cancel()
		deny(503)
		return
	}
	in.TraceID, in.SpanID = reference.TraceID, reference.SpanID
	decision, err := h.core.Mediate(ctx, in)
	expired := ctx.Err() != nil
	cancel()
	record := decision.Record
	record.UpstreamInvocation = req.UpstreamNotCalled
	defer func() { _ = h.core.RecordFinal(context.WithoutCancel(r.Context()), record) }()
	if err != nil || !decision.Allow {
		if err == nil {
			deny(403)
		} else {
			deny(503)
		}
		return
	}
	if expired || r.Context().Err() != nil || admission.Check(h.gate) != nil {
		record.AppliedOutcome = req.OutcomeDegraded
		record.DegradationReason = "activation_expired_or_replaced"
		deny(503)
		return
	}
	upstream, err := http.NewRequestWithContext(r.Context(), "POST", route.URL, bytes.NewReader(body))
	if err != nil {
		deny(503)
		return
	}
	// The caller cannot inject forwarding, Host, identity or hop-by-hop headers.
	for _, key := range []string{"Content-Type", "Accept", "Authorization", "Traceparent"} {
		if v := r.Header.Get(key); v != "" {
			upstream.Header.Set(key, v)
		}
	}
	upstream.Header.Set("Traceparent", "00-"+in.TraceID+"-"+in.SpanID+"-01")
	// Sample again immediately before transport; no ALLOW is cached or reusable.
	if admission.Check(h.gate) != nil {
		record.AppliedOutcome = req.OutcomeDegraded
		record.DegradationReason = "activation_expired_or_replaced"
		deny(503)
		return
	}
	record.UpstreamInvocation = req.UpstreamAttempted
	response, err := h.client.Do(upstream)
	if err != nil {
		deny(502)
		return
	}
	defer response.Body.Close()
	if response.StatusCode >= 300 && response.StatusCode < 400 || response.StatusCode == 101 {
		deny(502)
		return
	}
	for _, key := range []string{"Content-Type", "Cache-Control"} {
		if v := response.Header.Get(key); v != "" {
			w.Header().Set(key, v)
		}
	}
	w.WriteHeader(response.StatusCode)
	// Copy without buffering an unbounded streaming response; stream progress flushes to IPC.
	buffer := make([]byte, 32<<10)
	for {
		n, readErr := response.Body.Read(buffer)
		if n > 0 {
			if _, err = w.Write(buffer[:n]); err != nil {
				return
			}
			_ = http.NewResponseController(w).Flush()
		}
		if readErr == io.EOF {
			record.UpstreamInvocation = req.UpstreamCompleted
			return
		}
		if readErr != nil {
			return
		}
	}
}

func safeConnection(values []string) bool {
	return len(values) == 0 || len(values) == 1 && (strings.EqualFold(values[0], "keep-alive") || strings.EqualFold(values[0], "close"))
}

// Close releases idle upstream connections when the private server stops.
func (h *Handler) Close() { h.client.CloseIdleConnections() }
