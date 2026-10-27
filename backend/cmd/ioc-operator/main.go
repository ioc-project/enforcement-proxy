package main

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"

	"github.com/go-logr/logr"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator"
)

func run() error {
	raw, err := os.ReadFile(os.Getenv("RELEASE_BUNDLE_FILE"))
	if err != nil {
		return fmt.Errorf("read release bundle: %w", err)
	}
	var release operator.Release
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&release); err != nil {
		return fmt.Errorf("invalid release bundle: %w", err)
	}
	development, err := strconv.ParseBool(defaultEnv("ALLOW_INSECURE_DEVELOPMENT", "false"))
	if err != nil {
		return err
	}
	namespaces := strings.Split(os.Getenv("WORKLOAD_NAMESPACES"), ",")
	scopes := map[string]cache.Config{}
	for _, namespace := range namespaces {
		namespace = strings.TrimSpace(namespace)
		if namespace == "" {
			return fmt.Errorf("WORKLOAD_NAMESPACES must explicitly select namespaces")
		}
		scopes[namespace] = cache.Config{}
	}
	cfg := operator.Config{Namespace: os.Getenv("OPERATOR_NAMESPACE"), RuntimeConfigMap: os.Getenv("RUNTIME_CONFIG_MAP"), TelemetryProvider: os.Getenv("ISTIO_TELEMETRY_PROVIDER"), Release: release, AllowInsecureDevelopment: development}
	if err := cfg.Validate(); err != nil {
		return err
	}
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		return err
	}
	if err := appsv1.AddToScheme(scheme); err != nil {
		return err
	}
	configMaps := map[string]cache.Config{}
	for namespace, value := range scopes {
		configMaps[namespace] = value
	}
	configMaps[cfg.Namespace] = cache.Config{}
	restConfig := ctrl.GetConfigOrDie()
	manager, err := ctrl.NewManager(restConfig, ctrl.Options{Scheme: scheme, Cache: cache.Options{DefaultNamespaces: scopes, ByObject: map[client.Object]cache.ByObject{&corev1.ConfigMap{}: {Namespaces: configMaps}}}, Metrics: metricsserver.Options{BindAddress: ":8080"}, HealthProbeBindAddress: ":8081", LeaderElection: true, LeaderElectionNamespace: cfg.Namespace, LeaderElectionID: "ioc-operator.ioc.cisco.com"})
	if err != nil {
		return err
	}
	kubeClient, err := kubernetes.NewForConfig(restConfig)
	if err != nil {
		return err
	}
	reconciler := &operator.Reconciler{Client: manager.GetClient(), Config: cfg, Probe: operator.PodProbe{Config: restConfig, Client: kubeClient}, Recorder: manager.GetEventRecorderFor("ioc-operator")}
	if err := reconciler.SetupWithManager(manager); err != nil {
		return err
	}
	if err := manager.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		return err
	}
	if err := manager.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		return err
	}
	return manager.Start(ctrl.SetupSignalHandler())
}
func defaultEnv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
func main() {
	ctrl.SetLogger(logr.FromSlogHandler(slog.NewJSONHandler(os.Stderr, nil)))
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
