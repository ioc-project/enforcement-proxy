package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

// llmHandler is an upstream adapter, not a policy engine. Only Envoy can
// reach it; its provider URL and credential are operator configuration.
func llmHandler(endpoint, key string, transport *http.Client) (http.Handler, error) {
	target, err := url.Parse(endpoint)
	if err != nil || target.Scheme != "https" || target.Host == "" || target.User != nil || target.RawQuery != "" || target.Fragment != "" || key == "" {
		return nil, errors.New("verified HTTPS provider and credential required")
	}
	target.Path = strings.TrimRight(target.Path, "/") + "/chat/completions"
	client := *transport
	client.Timeout = 150 * time.Second
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	var calls atomic.Uint64
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })
	mux.HandleFunc("GET /stats", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]uint64{"provider_requests": calls.Load()})
	})
	mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 65536))
		if err != nil || !json.Valid(raw) {
			http.Error(w, "invalid LLM body", 400)
			return
		}
		request, err := http.NewRequestWithContext(r.Context(), http.MethodPost, target.String(), bytes.NewReader(raw))
		if err != nil {
			http.Error(w, "invalid provider request", 502)
			return
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", "Bearer "+key)
		for _, name := range []string{"Accept", "traceparent"} {
			if value := r.Header.Get(name); value != "" {
				request.Header.Set(name, value)
			}
		}
		calls.Add(1)
		response, err := client.Do(request)
		if err != nil {
			http.Error(w, "LLM provider unavailable", 502)
			return
		}
		defer response.Body.Close()
		if response.StatusCode >= 300 && response.StatusCode < 400 {
			http.Error(w, "provider redirect rejected", 502)
			return
		}
		w.Header().Set("Content-Type", response.Header.Get("Content-Type"))
		w.WriteHeader(response.StatusCode)
		buffer := make([]byte, 32*1024)
		for {
			n, readErr := response.Body.Read(buffer)
			if n > 0 {
				if _, err := w.Write(buffer[:n]); err != nil {
					return
				}
				_ = http.NewResponseController(w).Flush()
			}
			if readErr != nil {
				return
			}
		}
	})
	return mux, nil
}
