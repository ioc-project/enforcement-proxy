// ioc-proxy-controller owns PostgreSQL-backed AuditRecord reads and internal
// gRPC journal appends; its HTTP gateway is read-only.
package main

import (
	"context"
	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditmtls"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/bff"
	bffgrpc "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/bff/grpc"
	pg "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request/postgres"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/db"
	"google.golang.org/grpc"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	database, err := db.NewContextFromEnv()
	if err != nil {
		slog.Error("database configuration", "error", err)
		return
	}
	if err = database.Connect(); err != nil {
		slog.Error("database connection", "error", err)
		return
	}
	defer database.Disconnect()
	if err = database.AutoMigrate(&pg.AuditRecord{}, &pg.AuditInjectedForm{}); err != nil {
		slog.Error("database migration", "error", err)
		return
	}
	address := os.Getenv("BFF_GRPC_ADDRESS")
	if address == "" {
		address = ":8081"
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		slog.Error("BFF listen", "error", err)
		return
	}
	journalTLS, err := auditmtls.ServerConfigFromEnv(os.Getenv)
	if err != nil {
		slog.Error("BFF audit journal transport configuration", "error", err)
		return
	}
	serverOptions := make([]grpc.ServerOption, 0, 2)
	if journalTLS.AllowInsecureLocal {
		slog.Warn("BFF audit journal is using explicit insecure local-development mode")
	} else {
		transportCredentials, err := auditmtls.ServerCredentials(journalTLS.CAFile, journalTLS.CertFile, journalTLS.KeyFile)
		if err != nil {
			slog.Error("BFF audit journal mTLS credentials", "error", err)
			return
		}
		serverOptions = append(serverOptions, grpc.Creds(transportCredentials), grpc.ChainUnaryInterceptor(auditmtls.AuditServiceInterceptor(journalTLS.AllowedWriterIdentities)))
	}
	server := grpc.NewServer(serverOptions...)
	auditRepository := pg.NewRepository(database.Client())
	auditServer := bffgrpc.NewAuditServer(bff.AuditService{Store: auditRepository}, auditRepository)
	metricsServer := bffgrpc.NewMetricsServer(bff.MetricsService{Store: auditRepository})
	auditFlowServer := bffgrpc.NewAuditFlowServer(bff.AuditFlowService{Store: auditRepository})
	api.RegisterAuditServiceServer(server, auditServer)
	api.RegisterMetricsServiceServer(server, metricsServer)
	api.RegisterAuditFlowServiceServer(server, auditFlowServer)
	mux := bffgrpc.NewHTTPGateway()
	if err := api.RegisterAuditServiceHandlerServer(ctx, mux.ServeMux, auditServer); err != nil {
		slog.Error("BFF gateway registration", "error", err)
		return
	}
	if err := api.RegisterMetricsServiceHandlerServer(ctx, mux.ServeMux, metricsServer); err != nil {
		slog.Error("metrics gateway registration", "error", err)
		return
	}
	if err := api.RegisterAuditFlowServiceHandlerServer(ctx, mux.ServeMux, auditFlowServer); err != nil {
		slog.Error("audit flow gateway registration", "error", err)
		return
	}
	httpAddress := os.Getenv("BFF_HTTP_ADDRESS")
	if httpAddress == "" {
		httpAddress = ":8082"
	}
	httpServer := &http.Server{Addr: httpAddress, Handler: corsHandler(mux), ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 120 * time.Second}
	go func() {
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("BFF HTTP server", "error", err)
		}
	}()
	go func() { <-ctx.Done(); server.GracefulStop(); _ = httpServer.Shutdown(context.Background()) }()
	slog.Info("ioc proxy controller BFF started", "address", listener.Addr())
	if err = server.Serve(listener); err != nil {
		slog.Error("BFF server", "error", err)
	}
}

func corsHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Access-Control-Allow-Origin", "*")
		writer.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
		writer.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if request.Method == http.MethodOptions {
			writer.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(writer, request)
	})
}
