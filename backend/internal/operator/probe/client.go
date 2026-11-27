// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
	"sigs.k8s.io/yaml"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard"
	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	envoyadapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/contract"
	native "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/native"
	shadiadapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/shadi"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

type Probe interface {
	Check(context.Context, corev1.Pod, common.Release) (bool, bool, error)
}

// PodProbe runs only fixed read-only pilot-agent admin requests in istio-proxy.
// It never uses workload-supplied commands, URL parameters or identity headers.
type PodProbe struct {
	Config *rest.Config
	Client kubernetes.Interface
}

func (p PodProbe) Check(ctx context.Context, pod corev1.Pod, release common.Release) (bool, bool, error) {
	binding := pod.Labels[kube.OwnerLabel]
	if binding == "" {
		return false, false, fmt.Errorf("missing binding")
	}
	imageOK := false
	for _, c := range pod.Spec.Containers {
		if c.Name == "istio-proxy" && c.Image == release.ProxyImage {
			imageOK = true
		}
	}
	if !imageOK {
		return false, false, fmt.Errorf("unexpected injected proxy artifact")
	}
	if nodeguard.ValidateTransport(pod, release.NodeGuardImage, release.NodeGuardPublicKey) != nil {
		return false, false, fmt.Errorf("kernel guard transport is unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	request := p.Client.CoreV1().RESTClient().Post().Resource("pods").Namespace(pod.Namespace).Name(pod.Name).SubResource("exec").VersionedParams(&corev1.PodExecOptions{Container: nodeguard.HelperName, Command: []string{"/usr/local/bin/ioc-node-guard", "status"}, Stdout: true, Stderr: true}, scheme.ParameterCodec)
	executor, err := remotecommand.NewSPDYExecutor(p.Config, "POST", request.URL())
	if err != nil {
		return false, false, err
	}
	if executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stdout: io.Discard, Stderr: io.Discard}) != nil {
		return false, false, fmt.Errorf("protected proxy session is not released")
	}
	dump, err := p.admin(ctx, pod, "config_dump")
	if err != nil {
		return false, false, err
	}
	profile, err := p.Client.CoreV1().ConfigMaps(pod.Namespace).Get(ctx, binding+"-profile", metav1.GetOptions{})
	if err != nil {
		return false, false, fmt.Errorf("protected profile is unavailable")
	}
	var spec envoy.SidecarSpec
	if yaml.UnmarshalStrict([]byte(profile.Data["sidecar-spec.yaml"]), &spec) != nil || spec.Mediation == nil {
		return false, false, fmt.Errorf("protected profile is invalid")
	}
	if expected := profile.Data["provider-tls.json"]; expected != "" {
		var providers []contract.ProviderTLS
		if json.Unmarshal([]byte(expected), &providers) != nil || len(providers) == 0 || !envoyadapter.ValidProviderTLS(dump, providers) {
			return false, false, fmt.Errorf("verified provider TLS origination is not active")
		}
	}
	if expected := profile.Data["mcp-loopback.json"]; expected != "" {
		var integration envoyadapter.MCPLoopback
		if json.Unmarshal([]byte(expected), &integration) != nil || !envoyadapter.ValidMCPLoopbackDump(dump, integration) {
			return false, false, fmt.Errorf("MCP loopback upstream is not installed")
		}
	}
	if expected := profile.Data["activation-kubernetes.json"]; expected != "" {
		var activation runtimegate.KubernetesConfig
		if json.Unmarshal([]byte(expected), &activation) != nil || !envoyadapter.ValidRuntimeGateDump(dump, activation, common.Hash([]byte(profile.Data["sidecar-spec.yaml"]))) {
			return false, false, fmt.Errorf("active filter generation gate differs from the protected binding")
		}
	}
	responseSetting, err := ProxyResponseSetting(pod)
	if err != nil {
		return false, false, err
	}
	if !envoyadapter.ValidFilterChainsForRuntime(dump, binding, envoyadapter.RequiresInboundTLS(spec), responseSetting) {
		return false, false, fmt.Errorf("required active filter chain is missing, out of order, or forwards informational responses")
	}
	if spec.Mediation.Outbound != nil && spec.Mediation.Outbound.UnmatchedAction == "deny" && !envoyadapter.ValidEgressContainment(dump, binding) {
		return false, false, fmt.Errorf("outbound opaque traffic containment is not installed")
	}
	stats, err := p.admin(ctx, pod, "stats?format=json&filter=ioc.audit_cfn_reachable|wasm")
	if err != nil {
		return false, false, err
	}
	proxy, auditCFN := envoyadapter.RuntimeReadiness(stats, binding)
	return proxy, auditCFN, nil
}

type boundedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *boundedBuffer) Write(raw []byte) (int, error) {
	if len(raw) > b.limit-b.Len() {
		return 0, fmt.Errorf("proxy admin response exceeds limit")
	}
	return b.Buffer.Write(raw)
}

func (p PodProbe) admin(ctx context.Context, pod corev1.Pod, path string) ([]byte, error) {
	request := p.Client.CoreV1().RESTClient().Post().Resource("pods").Namespace(pod.Namespace).Name(pod.Name).SubResource("exec").VersionedParams(&corev1.PodExecOptions{Container: "istio-proxy", Command: []string{"/usr/local/bin/pilot-agent", "request", "GET", path}, Stdout: true, Stderr: true}, scheme.ParameterCodec)
	executor, err := remotecommand.NewSPDYExecutor(p.Config, "POST", request.URL())
	if err != nil {
		return nil, err
	}
	output := &boundedBuffer{limit: 8 * 1024 * 1024}
	err = executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stdout: output, Stderr: io.Discard})
	if err != nil {
		return nil, fmt.Errorf("proxy admin probe failed")
	}
	return output.Bytes(), nil
}

func (p PodProbe) InstallSHADiCredentials(ctx context.Context, pod corev1.Pod, container string, files map[string][]byte) error {
	if p.Config == nil || p.Client == nil || !strings.HasPrefix(container, "ioc-shadi-init-") {
		return fmt.Errorf("trusted credential installer unavailable")
	}
	archive, err := shadiadapter.CredentialArchive(files)
	if err != nil {
		return err
	}
	request := p.Client.CoreV1().RESTClient().Post().Resource("pods").Namespace(pod.Namespace).Name(pod.Name).SubResource("exec").VersionedParams(&corev1.PodExecOptions{Container: container, Command: []string{"python3", "-c", shadiadapter.CredentialInstallScript}, Stdin: true, Stdout: true, Stderr: true}, scheme.ParameterCodec)
	executor, err := remotecommand.NewSPDYExecutor(p.Config, "POST", request.URL())
	if err != nil {
		return fmt.Errorf("credential installer connection unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	output := &boundedBuffer{limit: 32}
	if executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stdin: archive, Stdout: output, Stderr: io.Discard}) != nil || strings.TrimSpace(output.String()) != "ready" {
		return fmt.Errorf("trusted credential installation failed")
	}
	return nil
}

func (p PodProbe) OpenShellCommand(ctx context.Context, pod corev1.Pod, input []byte, args []string) ([]byte, error) {
	return native.Exec(ctx, p.Config, p.Client, pod, input, args)
}
