package shadihooks

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditjournal"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditmtls"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimeconfig"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

const hookDeadline = 4 * time.Second

// Run keeps CF connections and the journal alive across all hook evaluations.
func Run(ctx context.Context, getenv func(string) string) error {
	runtime, err := runtimeconfig.FromEnv(getenv)
	if err != nil {
		return err
	}
	if runtime.FailurePosture != mediation.FailClosed || runtime.CF.Timeout >= hookDeadline {
		return fmt.Errorf("hooks require fail_closed and CF_ENFORCEMENT_TIMEOUT below 4s")
	}
	file, err := os.Open(getenv("SHADI_HOOK_CONFIG"))
	if err != nil {
		return err
	}
	config, err := ReadConfig(file)
	_ = file.Close()
	if err != nil {
		return err
	}
	tlsConfig, err := auditmtls.ServerTLSConfig(getenv("SHADI_HOOK_TLS_CA_FILE"), getenv("SHADI_HOOK_TLS_CERT_FILE"), getenv("SHADI_HOOK_TLS_KEY_FILE"))
	if err != nil {
		return err
	}
	journalCtx, stopJournal := context.WithCancel(context.Background())
	defer stopJournal()
	journal, err := auditjournal.DialAuditJournal(journalCtx, runtime.AuditJournalAddress, runtime.AuditJournalQueueCapacity, runtime.AuditJournalRPCTimeout, logJournalMetrics{}, runtime.AuditJournalTLS, runtime.AuditJournalAllowInsecureLocal)
	if err != nil {
		return err
	}
	defer journal.Close()
	client := cf.NewRetryingClient(runtime.CF)
	defer client.Close()
	core := mediation.Service{CF: client, Store: journal, Capture: runtime.Capture, FailurePosture: runtime.FailurePosture}
	handler, err := NewHandler(config, core, runtime.MaxMediatedBodyBytes, hookDeadline)
	if err != nil {
		return err
	}
	address := getenv("SHADI_HOOK_ADDRESS")
	if address == "" {
		address = ":8443"
	}
	server := &http.Server{Addr: address, TLSConfig: tlsConfig, Handler: handler, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 4 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServeTLS("", "") }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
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
}

type logJournalMetrics struct{}

func (logJournalMetrics) Dropped(n int64)  { slog.Warn("hook audit records dropped", "count", n) }
func (logJournalMetrics) DeliveryFailure() { slog.Warn("hook audit delivery failed") }
func (logJournalMetrics) QueueCapacity(n int64) {
	slog.Info("hook audit queue configured", "capacity", n)
}
func (logJournalMetrics) QueueDepth(int64) {}
