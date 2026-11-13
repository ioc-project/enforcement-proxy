// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package openshell_test

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/native"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// The caller provisions the gateway/client and a running disposable sandbox.
// This exercises the pinned native protocol, not CF decisions or audit delivery.
func TestNativeKubernetesGatewayAndSandbox(t *testing.T) {
	kubeContext := os.Getenv("TEST_OPENSHELL_KUBECONTEXT")
	namespace := os.Getenv("TEST_OPENSHELL_NAMESPACE")
	pod := os.Getenv("TEST_OPENSHELL_CLIENT_POD")
	sandboxName := os.Getenv("TEST_OPENSHELL_SANDBOX")
	if kubeContext == "" || namespace == "" || pod == "" || sandboxName == "" {
		t.Skip("set TEST_OPENSHELL_KUBECONTEXT, TEST_OPENSHELL_NAMESPACE, TEST_OPENSHELL_CLIENT_POD and TEST_OPENSHELL_SANDBOX for native proof")
	}
	cli, gateway := os.Getenv("TEST_OPENSHELL_CLI_PATH"), os.Getenv("TEST_OPENSHELL_GATEWAY")
	if cli == "" {
		cli = "/usr/local/bin/openshell"
	}
	if gateway == "" {
		gateway = "kubernetes"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	run := func(args ...string) []byte {
		t.Helper()
		command := []string{"--context", kubeContext, "-n", namespace, "exec", pod, "--", cli, "-g", gateway}
		command = append(command, args...)
		output, err := exec.CommandContext(ctx, "kubectl", command...).Output()
		if err != nil {
			t.Fatalf("native command %q failed: %v", args[0], err)
		}
		return output
	}
	if err := native.ValidateKubernetesGateway(run("gateway", "info", "--output", "json")); err != nil {
		t.Fatal(err)
	}
	var sandbox native.Sandbox
	if err := native.Decode(run("sandbox", "get", sandboxName, "--output", "json"), &sandbox); err != nil {
		t.Fatal(err)
	}
	if !native.UUID.MatchString(sandbox.ID) || sandbox.Name != sandboxName || sandbox.Phase != "Ready" || sandbox.Annotations["internal.openshell.ai/compute-driver"] != "kubernetes" || sandbox.Admission.State != "accepted" {
		t.Fatal("native sandbox is not a running, admitted Kubernetes workload")
	}
	const marker = "IOC_KUBERNETES_DRIVER_OK"
	output := run("sandbox", "exec", sandboxName, "--timeout", "15", "--no-tty", "--no-login-shell", "--", "/bin/echo", marker)
	if strings.TrimSpace(string(output)) != marker {
		t.Fatal("native exec did not return the expected sandbox result")
	}
	t.Run("physical", func(t *testing.T) {
		gatewayID := os.Getenv("TEST_OPENSHELL_GATEWAY_ID")
		image, supervisorImage := os.Getenv("TEST_OPENSHELL_SANDBOX_IMAGE"), os.Getenv("TEST_OPENSHELL_SUPERVISOR_IMAGE")
		if gatewayID == "" || image == "" || supervisorImage == "" {
			t.Skip("set TEST_OPENSHELL_GATEWAY_ID, TEST_OPENSHELL_SANDBOX_IMAGE and TEST_OPENSHELL_SUPERVISOR_IMAGE for physical proof")
		}
		config, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(clientcmd.NewDefaultClientConfigLoadingRules(), &clientcmd.ConfigOverrides{CurrentContext: kubeContext}).ClientConfig()
		if err != nil {
			t.Fatal(err)
		}
		scheme := runtime.NewScheme()
		if err := corev1.AddToScheme(scheme); err != nil {
			t.Fatal(err)
		}
		if err := networkingv1.AddToScheme(scheme); err != nil {
			t.Fatal(err)
		}
		reader, err := client.New(config, client.Options{Scheme: scheme})
		if err != nil {
			t.Fatal(err)
		}
		proof, err := (&native.Observer{Reader: reader}).Physical(ctx, namespace, gatewayID, native.Binding{ID: sandbox.ID, Name: sandboxName}, sandbox, image, supervisorImage)
		if err != nil || proof == "" {
			t.Fatalf("native Kubernetes physical proof: %v", err)
		}
	})
}
