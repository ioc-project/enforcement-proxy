// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package ingress serves the public question endpoint of a colocated SHADi caller.
package ingress

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"
)

const Port = 18080

const maxRequestBytes = 64 << 10

func Handler(upstream *url.URL, transport http.RoundTripper) http.Handler {
	proxy := &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(upstream)
			r.Out.Host = upstream.Host
			r.Out.Header = make(http.Header)
			for _, key := range []string{"Content-Type", "Traceparent", "Tracestate"} {
				if value := r.In.Header.Get(key); value != "" {
					r.Out.Header.Set(key, value)
				}
			}
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, `{"detail":"SHADi caller unavailable"}`)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ask := r.Method == http.MethodPost && r.URL.Path == "/ask"
		ready := r.Method == http.MethodGet && r.URL.Path == "/ready" && r.ContentLength == 0 && len(r.TransferEncoding) == 0
		if !r.URL.IsAbs() && r.URL.RawPath == "" && r.URL.RawQuery == "" && !r.URL.ForceQuery && (ask || ready) {
			if r.ContentLength > maxRequestBytes {
				http.Error(w, "Request body too large", http.StatusRequestEntityTooLarge)
				return
			}
			if ask {
				defer r.Body.Close()
				body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBytes))
				if err != nil {
					code := http.StatusBadRequest
					var tooLarge *http.MaxBytesError
					if errors.As(err, &tooLarge) {
						code = http.StatusRequestEntityTooLarge
					}
					http.Error(w, http.StatusText(code), code)
					return
				}
				r.Body = io.NopCloser(bytes.NewReader(body))
				r.ContentLength = int64(len(body))
				r.TransferEncoding = nil
			}
			proxy.ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
	})
}

func Run(ctx context.Context, _ func(string) string) error {
	upstream := &url.URL{Scheme: "http", Host: "127.0.0.1:8000"}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.ResponseHeaderTimeout = 190 * time.Second
	defer transport.CloseIdleConnections()
	server := &http.Server{
		Addr: ":18080", Handler: Handler(upstream, transport),
		ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 200 * time.Second, IdleTimeout: 20 * time.Second, MaxHeaderBytes: 16 << 10,
	}
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServe() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdown); err != nil {
		_ = server.Close()
	}
	err := <-done
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
