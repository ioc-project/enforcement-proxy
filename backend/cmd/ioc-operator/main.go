// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/sha256"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/go-logr/logr"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/pythongateway"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
)

func run() error {
	platform := flag.String("platform", "kubernetes", "deployment platform: kubernetes, docker or kubernetes-python (offline strategic patch)")
	setup := flag.String("setup", "", "private launcher-generated Docker enrollment receipt")
	retire := flag.Bool("retire-setup", false, "retire controller-owned Docker installations without deleting application data")
	flag.Parse()
	if *retire && *platform != "docker" {
		return fmt.Errorf("--retire-setup requires --platform=docker")
	}
	if *platform == "kubernetes-python" && *setup == "" {
		return pythongateway.Render(os.Stdin, os.Stdout)
	}
	if *platform == "docker" {
		if *setup == "" {
			return fmt.Errorf("--setup is required for Docker")
		}
		runner := reconciler.RunDockerSetupFile
		if *retire {
			runner = reconciler.RetireDockerSetupFile
		}
		return runner(ctrl.SetupSignalHandler(), *setup, func(phase string, err error) {
			if err != nil {
				slog.Error("Docker setup suspended", "phase", phase, "error", err)
				return
			}
			slog.Info("Docker setup reconciled", "phase", phase)
		})
	}
	if *platform != "kubernetes" {
		return fmt.Errorf("unsupported deployment platform")
	}
	if *setup != "" {
		return fmt.Errorf("--setup applies only to Docker")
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
	selectedNamespaces := make([]string, 0, len(scopes))
	for namespace := range scopes {
		selectedNamespaces = append(selectedNamespaces, namespace)
	}
	sort.Strings(selectedNamespaces)
	cfg := operator.Config{Installation: os.Getenv("INSTALLATION_ID"), WorkloadNamespaces: selectedNamespaces, Namespace: os.Getenv("OPERATOR_NAMESPACE"), RuntimeConfigMap: os.Getenv("RUNTIME_CONFIG_MAP"), TelemetryProvider: os.Getenv("ISTIO_TELEMETRY_PROVIDER"), ReleaseBundleConfigMap: os.Getenv("RELEASE_BUNDLE_CONFIG_MAP"), AllowInsecureDevelopment: development}
	if cfg.Namespace == "" || cfg.RuntimeConfigMap == "" || cfg.Installation == "" {
		return fmt.Errorf("operator namespace, runtime ConfigMap and INSTALLATION_ID required")
	}
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		return err
	}
	if err := appsv1.AddToScheme(scheme); err != nil {
		return err
	}
	if err := discoveryv1.AddToScheme(scheme); err != nil {
		return err
	}
	if err := rbacv1.AddToScheme(scheme); err != nil {
		return err
	}
	if err := networkingv1.AddToScheme(scheme); err != nil {
		return err
	}
	configMaps := map[string]cache.Config{}
	for namespace, value := range scopes {
		configMaps[namespace] = value
	}
	configMaps[cfg.Namespace] = cache.Config{}
	restConfig := ctrl.GetConfigOrDie()
	manager, err := ctrl.NewManager(restConfig, ctrl.Options{Scheme: scheme, Cache: cache.Options{DefaultNamespaces: scopes, ByObject: map[client.Object]cache.ByObject{&corev1.ConfigMap{}: {Namespaces: configMaps}}}, Metrics: metricsserver.Options{BindAddress: ":8080"}, HealthProbeBindAddress: ":8081", LeaderElection: true, LeaderElectionNamespace: cfg.Namespace, LeaderElectionID: leaderElectionID(cfg.Installation)})
	if err != nil {
		return err
	}
	kubeClient, err := kubernetes.NewForConfig(restConfig)
	if err != nil {
		return err
	}
	ctx := ctrl.SetupSignalHandler()
	if err := waitForNodeGuard(ctx, kubeClient.AppsV1().DaemonSets(cfg.Namespace), os.Getenv("NODE_GUARD_DAEMONSET"), os.Getenv("NODE_GUARD_REVISION")); err != nil {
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
	return manager.Start(ctx)
}

func leaderElectionID(installation string) string {
	digest := sha256.Sum256([]byte(installation))
	return fmt.Sprintf("ioc-operator-%x.ioc.cisco.com", digest[:16])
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
