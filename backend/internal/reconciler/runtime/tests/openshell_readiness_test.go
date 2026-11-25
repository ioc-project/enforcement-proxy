// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker"
	native "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker/openshell"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
	dockerruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/runtime"
)

func TestOpenShellReadinessAllowsHealthyProbeAndTransportLatency(t *testing.T) {
	t.Parallel()
	d, plan, receipt := readinessFixture(t, []string{"CMD", "/bin/sh", "-c", "sleep 2.2"})
	d.Executor = func(ctx context.Context, command docker.Command) ([]byte, error) {
		// The remote execution timeout starts after CLI startup, TLS and relay
		// setup. Exercise both budgets without requiring a Docker daemon.
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(1500 * time.Millisecond):
		}
		args := command.Args
		seconds, err := strconv.Atoi(args[slices.Index(args, "--timeout")+1])
		if err != nil {
			return nil, err
		}
		remote, cancel := context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
		defer cancel()
		argv := args[slices.Index(args, "--")+1:]
		return exec.CommandContext(remote, argv[0], argv[1:]...).CombinedOutput()
	}
	if err := d.CheckOpenShellProbeGroup(context.Background(), plan, receipt, []string{"worker-0"}); err != nil {
		t.Fatalf("healthy probe was rejected because transport and execution budgets overlap: %v", err)
	}
}

func TestOpenShellReadinessPreservesCancellationAndRedactsFailure(t *testing.T) {
	for _, canceled := range []bool{false, true} {
		t.Run(strconv.FormatBool(canceled), func(t *testing.T) {
			d, plan, receipt := readinessFixture(t, []string{"CMD", "/bin/false"})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			d.Executor = func(context.Context, docker.Command) ([]byte, error) {
				calls++
				if canceled {
					cancel()
				}
				return nil, errors.New("private application error must not escape")
			}
			err := d.CheckOpenShellProbeGroup(ctx, plan, receipt, []string{"worker-0"})
			if err == nil || calls != 1 || strings.Contains(err.Error(), "private application") {
				t.Fatalf("failed probe was accepted, retried or exposed output: calls=%d error=%v", calls, err)
			}
			if !strings.Contains(err.Error(), "worker-0") || (canceled && !errors.Is(err, context.Canceled)) {
				t.Fatalf("readiness error lost workload or cancellation cause: %v", err)
			}
		})
	}
}

func readinessFixture(t *testing.T, probe []string) (*dockerruntime.DockerRuntime, planmodel.HTTPPlan, native.Receipt) {
	t.Helper()
	ids, model, opts, policy := openShellFixture(t)
	model.Services["worker"].Healthcheck.Test = probe
	plan, err := planmodel.BuildOpenShellPlan(ids, model, opts, policy)
	if err != nil {
		t.Fatal(err)
	}
	receipt := native.Receipt{ClientID: strings.Repeat("b", 64), Gateway: policy,
		Sandboxes: map[string]native.Sandbox{"worker-0": {Name: "worker"}}}
	return &dockerruntime.DockerRuntime{}, plan, receipt
}
