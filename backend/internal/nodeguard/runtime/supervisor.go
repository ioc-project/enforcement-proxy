// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	nativeenvoy "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/qualification"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	"sigs.k8s.io/yaml"
)

func protectedProxyReady(ctx context.Context) bool {
	binding := os.Getenv("IOC_NODE_GUARD_BINDING")
	if binding == "" {
		return false
	}
	profile, err := os.ReadFile("/etc/sidecar/profile/sidecar-spec.yaml")
	if err != nil {
		return false
	}
	var spec envoy.SidecarSpec
	if yaml.UnmarshalStrict(profile, &spec) != nil || spec.Mediation == nil || spec.Mediation.Outbound == nil || spec.Mediation.Outbound.UnmatchedAction != "deny" {
		return false
	}
	gate, err := os.ReadFile("/etc/sidecar/profile/activation-kubernetes.json")
	if err != nil {
		return false
	}
	var expected runtimegate.KubernetesConfig
	generation, genErr := os.ReadFile("/etc/sidecar/pod/hash")
	namespace, nsErr := os.ReadFile("/etc/sidecar/pod/namespace")
	if json.Unmarshal(gate, &expected) != nil || genErr != nil || nsErr != nil || expected.Generation != string(generation) || expected.Namespace != string(namespace) || expected.Binding != binding || expected.BindingUID == "" || expected.Epoch == "" {
		return false
	}
	dump, err := ReadProxyConfiguration(ctx, "http://127.0.0.1:15000/config_dump")
	// This supervisor starts pilot-agent/Envoy directly with its inherited
	// environment. After the profile/generation checks above, this setting is
	// the governed child's runtime, not an unrelated controller process value.
	return err == nil && qualification.ValidFilterChainsForRuntime(dump, binding, nativeenvoy.RequiresInboundTLS(spec), os.Getenv("A2A_RESPONSE_ENABLED"), os.Getenv("MCP_RESPONSE_ENABLED")) && qualification.ValidEgressContainment(dump, binding) && qualification.ValidRuntimeGateDump(dump, expected, common.Hash(profile))
}

const proxyConfigurationTimeout = time.Second

func ReadProxyConfiguration(ctx context.Context, endpoint string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	// Keep the admin exchange persistent until its complete body is read.
	// The reserved-port owner fence can drop queued output after socket close.
	transport := &http.Transport{Proxy: nil}
	defer transport.CloseIdleConnections()
	client := &http.Client{Timeout: proxyConfigurationTimeout, Transport: transport}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	dump, err := io.ReadAll(io.LimitReader(response.Body, 8*1024*1024+1))
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK || len(dump) > 8*1024*1024 {
		return nil, fmt.Errorf("invalid proxy configuration response")
	}
	return dump, nil
}

func supervise(args []string) error {
	if len(args) == 0 || args[0] != "/usr/local/bin/pilot-agent" && args[0] != "/usr/local/bin/envoy" {
		return fmt.Errorf("qualified proxy executable required")
	}
	generation, err := os.ReadFile("/etc/sidecar/pod/hash")
	if err != nil {
		return err
	}
	conn, err := net.DialTimeout("unix", controlSocket, 5*time.Second)
	if err != nil {
		return fmt.Errorf("kernel guard unavailable")
	}
	defer conn.Close()
	decoder, encoder := json.NewDecoder(conn), json.NewEncoder(conn)
	send := func(action string) error {
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		if err := encoder.Encode(ControlMessage{Action: action, Generation: string(generation)}); err != nil {
			return err
		}
		var ack struct {
			OK bool `json:"ok"`
		}
		if err := decoder.Decode(&ack); err != nil || !ack.OK {
			return fmt.Errorf("kernel guard did not acknowledge %s", action)
		}
		_ = conn.SetDeadline(time.Time{})
		return nil
	}
	if err := send("block"); err != nil {
		return err
	}
	// No child may bind a listener before the prior proxy's network grant is gone.
	child := exec.Command(args[0], args[1:]...)
	child.Stdin = os.Stdin
	child.Stdout = os.Stdout
	child.Stderr = os.Stderr
	if err := child.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(signals)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	timeout := time.NewTimer(90 * time.Second)
	defer timeout.Stop()
	opened := false
	lost := make(chan struct{})
	for {
		select {
		case err := <-done:
			return err
		case sig := <-signals:
			_ = child.Process.Signal(sig)
			return <-done
		case <-timeout.C:
			_ = child.Process.Kill()
			<-done
			return fmt.Errorf("protected proxy qualification timed out")
		case <-lost:
			_ = child.Process.Kill()
			<-done
			return fmt.Errorf("kernel guard connection lost")
		case <-ticker.C:
			if opened {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), proxyConfigurationTimeout)
			ready := protectedProxyReady(ctx)
			cancel()
			if ready {
				if err := send("open"); err != nil {
					_ = child.Process.Kill()
					<-done
					return err
				}
				opened = true
				timeout.Stop()
				go func() { var b [1]byte; _, _ = conn.Read(b[:]); close(lost) }()
			}
		}
	}
}
