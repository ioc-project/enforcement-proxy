// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker"
)

func TestDockerFailureDiagnosticsRemainUsefulWithoutExposingCommandOutput(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.Symlink(executable, filepath.Join(bin, "docker")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("IOC_DOCKER_DIAGNOSTIC_PROCESS", "1")
	for _, test := range []struct{ name, stderr, want string }{
		{"network", `network secret-network was found but has incorrect label com.docker.compose.network set to "" (expected: "default")`, "network ownership"},
		{"bind", `Error response from daemon: invalid mount config for type "bind": bind source path does not exist: /secret/ce-config.json`, "daemon cannot access a bind source"},
		{"overlap", `Error response from daemon: invalid pool request: Pool overlaps with other one on this address space secret-network`, "subnet overlaps"},
		{"exhausted", `Error response from daemon: all predefined address pools have been fully subnetted secret-network`, "address pools are exhausted"},
		{"port", `driver failed programming external connectivity: Bind for secret-host:18000 failed: port is already allocated`, "port is already allocated"},
		{"address", `Error starting userland proxy: listen tcp secret-host:18000: bind: address already in use`, "address or port is occupied"},
		{"unknown", `private-secret password=secret-password`, "Docker prepare scoped infrastructure dependency failed"},
		{"warning only", "network secret-network exists but was not created by compose.\nSet external: true to use an existing network\nprivate-secret unrelated failure", "Docker prepare scoped infrastructure dependency failed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			out, failure := docker.Execute(context.Background(), docker.Command{Environment: os.Environ(), Args: []string{"-test.run=^TestDockerDiagnosticProcess$", "--", "error", test.stderr}})
			if failure == nil || len(out) != 0 {
				t.Fatalf("failed command returned %q, %v", out, failure)
			}
			runtime, _, _ := runtimeFixture(t)
			runtime.Executor = func(context.Context, docker.Command) ([]byte, error) { return nil, failure }
			_, err := runtime.Execute(context.Background(), "prepare scoped infrastructure dependency", time.Second, "compose", "up")
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("lost useful diagnostic: %v", err)
			}
			if strings.Contains(failure.Error(), "secret") || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "external: true") {
				t.Fatalf("command output or unsafe adoption advice escaped: %v / %v", failure, err)
			}
		})
	}
	runtime, _, _ := runtimeFixture(t)
	runtime.Executor = func(context.Context, docker.Command) ([]byte, error) {
		return nil, errors.New("private-secret runner error")
	}
	if _, err := runtime.Execute(context.Background(), "test", time.Second, "info"); err == nil || strings.Contains(err.Error(), "private-secret") {
		t.Fatalf("untrusted runner error escaped: %v", err)
	}
	for _, mode := range []string{"oversized-stderr", "oversized-stdout"} {
		out, err := docker.Execute(context.Background(), docker.Command{Environment: os.Environ(), Args: []string{"-test.run=^TestDockerDiagnosticProcess$", "--", mode}})
		if err == nil || len(out) != 0 || !strings.Contains(err.Error(), "output exceeds limit") {
			t.Fatalf("unbounded %s: %d, %v", mode, len(out), err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	out, err := docker.Execute(ctx, docker.Command{Environment: os.Environ(), Args: []string{"-test.run=^TestDockerDiagnosticProcess$", "--", "block"}})
	if !errors.Is(err, context.DeadlineExceeded) || len(out) != 0 {
		t.Fatalf("lost cancellation or exposed partial output: %q, %v", out, err)
	}
}

// The temporary docker executable is this test binary; no daemon is contacted.
func TestDockerDiagnosticProcess(t *testing.T) {
	if os.Getenv("IOC_DOCKER_DIAGNOSTIC_PROCESS") != "1" {
		return
	}
	for i, arg := range os.Args {
		if arg != "--" {
			continue
		}
		switch os.Args[i+1] {
		case "error":
			fmt.Fprint(os.Stderr, os.Args[i+2])
			fmt.Fprint(os.Stdout, "private-secret stdout")
			os.Exit(7)
		case "oversized-stderr":
			fmt.Fprint(os.Stderr, strings.Repeat("private-secret", docker.MaxOutput))
		case "oversized-stdout":
			fmt.Fprint(os.Stdout, strings.Repeat("private-secret", docker.MaxOutput))
		case "block":
			fmt.Fprint(os.Stdout, "private-secret partial output")
			fmt.Fprint(os.Stderr, "private-secret partial error")
			time.Sleep(time.Minute)
		}
		os.Exit(0)
	}
	os.Exit(8)
}
