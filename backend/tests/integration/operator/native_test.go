// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	envoyadapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

// TestOperatorKubernetesNativeProbe is read-only opt-in evidence against a
// separately provisioned, actual native Istio/Go/Wasm workload. It does not
// install a mesh, infer ABI qualification or substitute a successful test probe.
func TestOperatorKubernetesNativeProbe(t *testing.T) {
	kubeContext, namespace, releasePath := os.Getenv("TEST_OPERATOR_KUBECONTEXT"), os.Getenv("TEST_OPERATOR_NATIVE_NAMESPACE"), os.Getenv("TEST_OPERATOR_NATIVE_RELEASE")
	if kubeContext == "" || namespace == "" || releasePath == "" {
		t.Skip("set TEST_OPERATOR_KUBECONTEXT, TEST_OPERATOR_NATIVE_NAMESPACE and TEST_OPERATOR_NATIVE_RELEASE for actual native proof")
	}
	raw, err := os.ReadFile(releasePath)
	if err != nil {
		t.Fatal(err)
	}
	release, err := common.ParseRelease(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	config, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(clientcmd.NewDefaultClientConfigLoadingRules(), &clientcmd.ConfigOverrides{CurrentContext: kubeContext}).ClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	kube, err := kubernetes.NewForConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	workload := os.Getenv("TEST_OPERATOR_NATIVE_DEPLOYMENT")
	if workload == "" {
		workload = "source"
	}
	dep, err := kube.AppsV1().Deployments(namespace).Get(ctx, workload, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pods, err := kube.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: labels.SelectorFromSet(dep.Spec.Selector.MatchLabels).String()})
	if err != nil {
		t.Fatal(err)
	}
	if len(pods.Items) == 0 {
		t.Fatal("no native workload Pods")
	}
	checked := 0
	for _, pod := range pods.Items {
		if pod.DeletionTimestamp != nil {
			continue
		}
		checked++
		t.Run(pod.Name, func(t *testing.T) {
			if err := envoyadapter.ValidateLocalPodProtection(pod); err != nil {
				t.Errorf("native isolation: %v", err)
			}
			if err := envoyadapter.ValidateAdmittedLocalArtifacts(pod, dep, release); err != nil {
				t.Errorf("native artifacts: %v", err)
			}
			ready, auditCFN, err := (operator.PodProbe{Config: config, Client: kube}).Check(ctx, pod, release)
			if err != nil || !ready {
				t.Fatalf("actual native filter proof: ready=%v auditCFN=%v error=%v", ready, auditCFN, err)
			}
			if pod.Status.Phase != corev1.PodRunning {
				t.Fatal("native Pod is not running")
			}
			t.Logf("actual native filters qualified; audit_cfn_reachable=%v (separate from admission)", auditCFN)
		})
	}
	if checked == 0 {
		t.Fatal("no live native Pods were qualified")
	}
}
