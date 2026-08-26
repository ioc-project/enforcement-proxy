package main

import (
	"context"
	"fmt"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	pg "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request/postgres"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/standalone"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/db"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type standaloneRuntimeConfig struct {
	CF                   cf.Config
	Upstream             *url.URL
	Metadata             standalone.StaticRouteMetadata
	MaxBodyBytes         int64
	AuditCaptureMaxBytes int
	FailurePosture       mediation.FailurePosture
	ListenAddress        string
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	config, err := standaloneConfigFrom(os.Getenv)
	if err != nil {
		slog.Error("standalone configuration", "error", err)
		return
	}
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
	if err = database.AutoMigrate(&pg.AuditRecord{}); err != nil {
		slog.Error("database migration", "error", err)
		return
	}
	client, err := cf.Dial(ctx, config.CF)
	if err != nil {
		slog.Error("CF connection", "error", err)
		return
	}
	defer client.Close()
	proxy, err := standalone.New(standalone.Config{Upstream: config.Upstream, MaxBodyBytes: config.MaxBodyBytes, Metadata: config.Metadata}, mediation.Service{CF: client, Store: pg.NewRepository(database.Client()), Capture: req.CapturePolicy{MaxBytes: config.AuditCaptureMaxBytes}, FailurePosture: config.FailurePosture})
	if err != nil {
		slog.Error("standalone setup", "error", err)
		return
	}
	server := &http.Server{Addr: config.ListenAddress, Handler: proxy, ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 120 * time.Second}
	go func() { <-ctx.Done(); _ = server.Shutdown(context.Background()) }()
	slog.Info("ioc proxy standalone started", "address", server.Addr)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		slog.Error("server", "error", err)
	}
}

func standaloneConfigFrom(getenv func(string) string) (standaloneRuntimeConfig, error) {
	required := func(key string) (string, error) {
		value := strings.TrimSpace(getenv(key))
		if value == "" {
			return "", fmt.Errorf("%s is required", key)
		}
		return value, nil
	}
	optional := func(key, fallback string) string {
		if value := strings.TrimSpace(getenv(key)); value != "" {
			return value
		}
		return fallback
	}

	cfAddress, err := required("CF_ENFORCEMENT_ADDRESS")
	if err != nil {
		return standaloneRuntimeConfig{}, err
	}
	upstreamRaw, err := required("UPSTREAM_URL")
	if err != nil {
		return standaloneRuntimeConfig{}, err
	}
	upstream, err := url.Parse(upstreamRaw)
	if err != nil || upstream.Scheme == "" || upstream.Host == "" {
		return standaloneRuntimeConfig{}, fmt.Errorf("UPSTREAM_URL must be an absolute URL")
	}
	masID, err := required("MAS_ID")
	if err != nil {
		return standaloneRuntimeConfig{}, err
	}
	sourceAgentID, err := required("SOURCE_AGENT_ID")
	if err != nil {
		return standaloneRuntimeConfig{}, err
	}
	destinationAgentID, err := required("DESTINATION_AGENT_ID")
	if err != nil {
		return standaloneRuntimeConfig{}, err
	}
	paths, err := required("MEDIATED_HTTP_PATHS")
	if err != nil {
		return standaloneRuntimeConfig{}, err
	}
	itemKind, err := required("MEDIATION_ITEM_KIND")
	if err != nil {
		return standaloneRuntimeConfig{}, err
	}

	allowPlaintext, err := strconv.ParseBool(optional("CF_ENFORCEMENT_ALLOW_PLAINTEXT", "false"))
	if err != nil {
		return standaloneRuntimeConfig{}, fmt.Errorf("CF_ENFORCEMENT_ALLOW_PLAINTEXT must be a boolean: %w", err)
	}
	timeout, err := time.ParseDuration(optional("CF_ENFORCEMENT_TIMEOUT", "2s"))
	if err != nil || timeout <= 0 {
		return standaloneRuntimeConfig{}, fmt.Errorf("CF_ENFORCEMENT_TIMEOUT must be a positive duration")
	}
	maxBodyBytes, err := positiveInt64("MAX_MEDIATED_BODY_BYTES", optional("MAX_MEDIATED_BODY_BYTES", "10485760"))
	if err != nil {
		return standaloneRuntimeConfig{}, err
	}
	auditCaptureMaxBytes, err := positiveInt64("AUDIT_CAPTURE_MAX_BYTES", optional("AUDIT_CAPTURE_MAX_BYTES", "65536"))
	if err != nil {
		return standaloneRuntimeConfig{}, err
	}

	operatingModel := optional("OPERATING_MODEL", "black-box")
	if operatingModel != "black-box" && operatingModel != "white-box" {
		return standaloneRuntimeConfig{}, fmt.Errorf("OPERATING_MODEL must be black-box or white-box")
	}
	failurePosture, err := parseFailurePosture(optional("ENFORCEMENT_FAILURE_POSTURE", "fail-closed"))
	if err != nil {
		return standaloneRuntimeConfig{}, err
	}
	metadata := standalone.StaticRouteMetadata{Routes: map[string]mediation.Metadata{}}
	for _, path := range strings.Split(paths, ",") {
		path = strings.TrimSpace(path)
		if path == "" || !strings.HasPrefix(path, "/") {
			return standaloneRuntimeConfig{}, fmt.Errorf("MEDIATED_HTTP_PATHS must contain absolute paths")
		}
		metadata.Routes[path] = mediation.Metadata{MASID: masID, SourceAgentID: sourceAgentID, DestinationAgentID: destinationAgentID, OperatingModel: operatingModel, ItemKind: itemKind}
	}

	return standaloneRuntimeConfig{
		CF:                   cf.Config{Address: cfAddress, AllowPlaintext: allowPlaintext, Timeout: timeout},
		Upstream:             upstream,
		Metadata:             metadata,
		MaxBodyBytes:         maxBodyBytes,
		AuditCaptureMaxBytes: int(auditCaptureMaxBytes),
		FailurePosture:       failurePosture,
		ListenAddress:        optional("STANDALONE_LISTEN_ADDRESS", ":8080"),
	}, nil
}

func positiveInt64(key, value string) (int64, error) {
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer", key)
	}
	return parsed, nil
}

func parseFailurePosture(value string) (mediation.FailurePosture, error) {
	switch value {
	case "fail-open":
		return mediation.FailurePostureOpen, nil
	case "fail-closed":
		return mediation.FailurePostureClosed, nil
	default:
		return "", fmt.Errorf("ENFORCEMENT_FAILURE_POSTURE must be fail-open or fail-closed")
	}
}
