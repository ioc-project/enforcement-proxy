// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package host_test

import (
	"encoding/json"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/cmd/ioc-sidecar-core/internal/host"
	"os"
	"path/filepath"
	"testing"
	"time"

	pluginconfig "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/cmd/ioc-sidecar-core/config"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

func TestEnvoyPluginConstructsSharedActivationFromStringValue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "activation.json")
	configJSON, err := json.Marshal(map[string]string{"spec_sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "spec_path": "/spec.yaml", "direction": "outbound", "activation_file": path, "activation_epoch": "epoch", "activation_generation": "generation"})
	if err != nil {
		t.Fatal(err)
	}
	any, err := anypb.New(wrapperspb.String(string(configJSON)))
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := pluginconfig.Parse(any)
	if err != nil {
		t.Fatal(err)
	}
	gate, err := host.ActivationGate(plugin)
	if err != nil || gate == nil {
		t.Fatalf("activation not wired: %v", err)
	}
	if err := gate.Check(); err == nil {
		t.Fatal("missing activation allowed")
	}
	state := runtimegate.State{Epoch: "epoch", Generation: "generation", Revision: 1, ExpiresAt: time.Now().Add(20 * time.Second)}
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := gate.Check(); err != nil {
		t.Fatalf("configured generation not activated: %v", err)
	}
	state.Revision = 2
	state.Revoked = true
	raw, _ = json.Marshal(state)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := gate.Check(); err == nil {
		t.Fatal("shared gate ignored revocation")
	}
}

func TestEnvoyPluginRejectsMissingActivation(t *testing.T) {
	any, _ := anypb.New(wrapperspb.String(`{"spec_sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","spec_path":"/spec.yaml","direction":"inbound"}`))
	if _, err := pluginconfig.Parse(any); err == nil {
		t.Fatal("ungated plugin was accepted")
	}
	if gate, err := host.ActivationGate(envoy.PluginReference{}); err == nil || gate != nil {
		t.Fatal("missing controller activation constructed an ungated runtime")
	}
}
