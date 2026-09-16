// demo-fake-ce is a deterministic CASA-compatible substitute for the local demo.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

func newHandler() http.Handler {
	return newHandlerWithRegistration(nil)
}

func newHandlerWithRegistration(registered *atomic.Bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("GET /registration", func(w http.ResponseWriter, _ *http.Request) {
		if registered == nil || registered.Load() {
			w.WriteHeader(http.StatusOK)
			return
		}
		http.Error(w, "registration pending", http.StatusServiceUnavailable)
	})
	mux.HandleFunc("POST /authorize", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Payload struct {
				DestinationAgentID string `json:"destination_agent_id"`
			} `json:"payload"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			http.Error(w, "invalid authorization request", http.StatusBadRequest)
			return
		}
		action := "allow"
		if request.Payload.DestinationAgentID == "beneficiary-agent" {
			action = "block"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"action": action})
	})
	return mux
}

func register(ctx context.Context, cfnURL, baseURL string) error {
	body, _ := json.Marshal(map[string]any{"ce_type": "CASA", "base_url": strings.TrimRight(baseURL, "/"), "endpoint": "/authorize", "mas_auto_associate": true})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(cfnURL, "/")+"/api/cognition-engine", bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(response.Body, 1024))
		return fmt.Errorf("CFN registration returned %d: %s", response.StatusCode, strings.TrimSpace(string(data)))
	}
	return nil
}

func main() {
	cfnURL, baseURL := os.Getenv("CFN_URL"), os.Getenv("ADVERTISED_BASE_URL")
	if cfnURL == "" {
		cfnURL = "http://ioc-scale-cfn-svc:9002"
	}
	if baseURL == "" {
		baseURL = "http://demo-fake-ce:18000"
	}
	var registered atomic.Bool
	go func() {
		for {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err := register(ctx, cfnURL, baseURL)
			cancel()
			if err == nil {
				registered.Store(true)
				log.Printf("registered Fake CE at %s", baseURL)
				return
			}
			log.Printf("Fake CE registration pending: %v", err)
			time.Sleep(2 * time.Second)
		}
	}()
	log.Fatal(http.ListenAndServe(":18000", newHandlerWithRegistration(&registered)))
}
