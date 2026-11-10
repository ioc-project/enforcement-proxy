// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package routing_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	routing "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy/routing"
)

func TestPluginActivationIsRequiredCompleteAndAbsolute(t *testing.T) {
	for _, tc := range []struct {
		name, extra string
		valid       bool
	}{
		{"missing activation", "", false},
		{"complete", `,"activation_file":"/control/state.json","activation_epoch":"epoch","activation_generation":"generation"`, true},
		{"relative file", `,"activation_file":"state.json","activation_epoch":"epoch","activation_generation":"generation"`, false},
		{"file only", `,"activation_file":"/control/state.json"`, false},
		{"epoch only", `,"activation_epoch":"epoch"`, false},
		{"generation only", `,"activation_generation":"generation"`, false},
		{"missing generation", `,"activation_file":"/control/state.json","activation_epoch":"epoch"`, false},
		{"missing epoch", `,"activation_file":"/control/state.json","activation_generation":"generation"`, false},
		{"missing file", `,"activation_epoch":"epoch","activation_generation":"generation"`, false},
		{"empty", `,"activation_file":"","activation_epoch":"","activation_generation":""`, false},
		{"null", `,"activation_file":null`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := routing.ParsePluginReference([]byte(`{"spec_sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","spec_path":"/spec.yaml","direction":"outbound"` + tc.extra + `}`))
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v err=%v", tc.valid, err)
			}
			if tc.name == "complete" && (cfg.ActivationFile != "/control/state.json" || cfg.ActivationEpoch != "epoch" || cfg.ActivationGeneration != "generation") {
				t.Fatal("activation config lost")
			}
		})
	}
}

func TestBoundRouteTableRejectsProjectionFromDifferentGeneration(t *testing.T) {
	raw := []byte(`{"mediation":{"inbound":{"routes":[]},"outbound":{"routes":[]}}}`)
	path := filepath.Join(t.TempDir(), "profile.yaml")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	if _, err := routing.ReadBoundRouteTable(path, "outbound", digest); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(raw, ' '), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := routing.ReadBoundRouteTable(path, "outbound", digest); err == nil {
		t.Fatal("different projected bytes loaded under current generation")
	}
}
