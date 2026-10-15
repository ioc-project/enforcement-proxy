// demo-fake-ce is the deterministic Cognition Engine of the NOA demo: the identity policy
// first, then the session context it reads from OXP (see oxp_session.go).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	cev1 "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/ce/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
func run() error {
	f, err := os.Open(env("CE_POLICY_FILE", "/demo-config/poc-policy.json"))
	if err != nil {
		return err
	}
	profile := env("CE_EVIDENCE", profileTopology)
	p, err := decodePolicyFor(f, profile)
	f.Close()
	if err != nil {
		return err
	}
	masID := func() (string, error) {
		raw, err := os.ReadFile(env("CE_MAS_FILE", "/demo-state/mas-id"))
		return strings.TrimSpace(string(raw)), err
	}
	// The file is written by the bootstrap, which waits for this CE to register, so it
	// cannot be required at startup; Evaluate reports Unavailable until it exists.
	storeURL := strings.TrimRight(os.Getenv("OXP_API_URL"), "/")
	if storeURL == "" {
		return fmt.Errorf("OXP_API_URL required")
	}
	client := &http.Client{Timeout: time.Second}
	s := &engine{policy: p, masID: masID, store: &storeClient{base: storeURL, client: client}}
	wait, err := time.ParseDuration(env("CE_CONTEXT_WAIT", "1s"))
	if err != nil || wait <= 0 || wait > 25*time.Second {
		return fmt.Errorf("CE_CONTEXT_WAIT must be a duration up to 25s")
	}
	server := newSessionEngine(s, storeURL, wait)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	i := newInbox(env("CE_EVENT_SERVICE", "noa-trip-planner-mas"), 4096)
	server.events = i
	var ready atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if !ready.Load() {
			http.Error(w, "CF registration/heartbeat pending", 503)
			return
		}
		w.WriteHeader(200)
	})
	mux.HandleFunc("POST /events", i.receive)
	mux.HandleFunc("GET /events", i.inspect)
	mux.HandleFunc("GET /info", func(w http.ResponseWriter, r *http.Request) {
		info, _ := server.GetInfo(r.Context(), &cev1.GetInfoRequest{})
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(info)
	})
	httpServer := &http.Server{Addr: env("HTTP_LISTEN_ADDRESS", ":18000"), Handler: mux, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second, IdleTimeout: 30 * time.Second}
	listener, err := net.Listen("tcp", env("GRPC_LISTEN_ADDRESS", ":18001"))
	if err != nil {
		return err
	}
	g := grpc.NewServer(grpc.MaxRecvMsgSize(65536))
	cev1.RegisterCognitionEngineServer(g, server)
	reflection.Register(g)
	failures := make(chan error, 2)
	go func() { failures <- g.Serve(listener) }()
	go func() { failures <- httpServer.ListenAndServe() }()
	done := make(chan struct{})
	go func() {
		defer close(done)
		l := lifecycle{base: strings.TrimRight(env("CFN_URL", "http://ioc-scale-cfn-svc:9002"), "/"), address: env("ADVERTISED_GRPC_ADDRESS", "fake-ce:18001"), name: env("CE_NAME", "noa-demo-ce"), version: env("CE_VERSION", "reference-v1"), client: client}
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		id := ""
		waiting := false
		for {
			var err error
			healthy := l.healthy(ctx)
			switch {
			case !healthy:
				err = errors.New("CFN is not healthy yet")
				if !waiting && ctx.Err() == nil {
					log.Printf("waiting for CFN at %s before registering or sending heartbeats", l.base)
				}
				waiting = true
			case id == "":
				id, err = l.register(ctx)
			default:
				err = l.heartbeat(ctx, id)
			}
			if healthy && waiting {
				log.Printf("CFN reachable again")
				waiting = false
			}
			ready.Store(err == nil)
			if err != nil && healthy && ctx.Err() == nil {
				log.Printf("CE lifecycle unavailable: %v", err)
			}
			select {
			case <-ctx.Done():
				ready.Store(false)
				return
			case <-ticker.C:
			}
		}
	}()
	log.Printf("NOA CE started: identity_rules=%d content_rules=%d evidence=%s context_wait=%s", len(p.Rules), len(p.ContentRules), profile, wait)
	select {
	case <-ctx.Done():
	case err = <-failures:
		stop()
	}
	stop()
	<-done
	shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutdown)
	// Stop bounded RPCs; a stalled peer cannot hold shutdown indefinitely.
	drained := make(chan struct{})
	go func() { g.GracefulStop(); close(drained) }()
	select {
	case <-drained:
	case <-shutdown.Done():
		g.Stop()
	}
	return err
}
func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
