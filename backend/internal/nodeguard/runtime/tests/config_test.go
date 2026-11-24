// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package runtime_test

import (
	"encoding/json"
	guardruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard/runtime"
	"os"
	"path/filepath"
	"testing"
)

func TestCNIConfigurationKeepsReservedDNSObject(t *testing.T) {
	var got guardruntime.CNIConfig
	if err := json.Unmarshal([]byte(`{"dns":{"nameservers":["10.96.0.10"]},"dnsIPs":["10.96.0.10"]}`), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.DNS) != 1 || got.DNS[0] != "10.96.0.10" {
		t.Fatalf("guard DNS inputs lost: %#v", got.DNS)
	}
}

func TestCNILifecycleDoesNotRequirePodIdentity(t *testing.T) {
	original := os.Stdin
	defer func() { os.Stdin = original }()
	for _, command := range []string{"STATUS", "GC", "DEL", "VERSION"} {
		t.Run(command, func(t *testing.T) {
			t.Setenv("CNI_COMMAND", command)
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(`{"cniVersion":"1.1.0"}`), 0600); err != nil {
				t.Fatal(err)
			}
			file, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			os.Stdin = file
			if guardruntime.Run() != 0 {
				t.Fatal("lifecycle command failed without Pod identity")
			}
		})
	}
}
