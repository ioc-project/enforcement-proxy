// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package telemetry relays OTLP/HTTP from a protected application over private IPC.
package telemetry

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/provider"
)

const (
	Socket     = "/run/shadi-telemetry/otlp.sock"
	Collector  = "http://otel-collector:4318"
	maxPayload = 4 << 20
)

func Run(ctx context.Context, _ func(string) string) error {
	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 2 * time.Second}).DialContext,
		ResponseHeaderTimeout: 4 * time.Second,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport:     transport,
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return provider.Serve(ctx, Socket, relay(client))
}

func CheckHealth() error {
	connection, err := net.DialTimeout("unix", Socket, time.Second)
	if err != nil {
		return err
	}
	return connection.Close()
}

func relay(client *http.Client) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		case "/v1/traces", "/v1/metrics", "/v1/logs":
		default:
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		encoding := r.Header.Get("Content-Encoding")
		if err != nil || contentType != "application/x-protobuf" || encoding != "" && encoding != "gzip" {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPayload))
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				w.WriteHeader(http.StatusRequestEntityTooLarge)
			} else {
				w.WriteHeader(http.StatusBadRequest)
			}
			return
		}
		upstream, err := http.NewRequestWithContext(r.Context(), http.MethodPost, Collector+r.RequestURI, bytes.NewReader(body))
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		upstream.Header.Set("Content-Type", contentType)
		if encoding != "" {
			upstream.Header.Set("Content-Encoding", encoding)
		}
		response, err := client.Do(upstream)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer response.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(response.Body, maxPayload+1))
		if err != nil || len(raw) > maxPayload || response.StatusCode >= 300 && response.StatusCode < 400 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if value := response.Header.Get("Content-Type"); value != "" {
			w.Header().Set("Content-Type", value)
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(raw)))
		w.WriteHeader(response.StatusCode)
		_, _ = w.Write(raw)
	})
}
