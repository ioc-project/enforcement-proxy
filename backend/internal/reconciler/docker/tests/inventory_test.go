// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
	dockerapi "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker"
)

type inventoryRunnerFunc func(context.Context, ...string) ([]byte, error)

func (f inventoryRunnerFunc) Run(ctx context.Context, args ...string) ([]byte, error) {
	return f(ctx, args...)
}

func dockerInventoryFixture() (declaration.Scope, declaration.IdentityConfig, []map[string]any) {
	scope := declaration.Scope{Installation: "installation-a", Platform: "docker", Owner: "travel-prod"}
	config := declaration.IdentityConfig{MASID: "opaque MAS ID", Workloads: []declaration.WorkloadIdentity{
		{Reference: "compose:travel-prod/service:tools-api", Kind: declaration.MCPResource, MCPServerID: "mcp-canonical"},
		{Reference: "compose:travel-prod/service:planner-api", Kind: declaration.AgentResource, AgentID: "agent-canonical"},
	}}
	containers := []map[string]any{}
	for i, service := range []string{"planner-api", "tools-api", "planner-api", "unused", "planner-api"} {
		containers = append(containers, map[string]any{
			"id": strings.Repeat(fmt.Sprint(i+1), 64), "name": fmt.Sprintf("/travel-prod-%s-%d", service, i+1),
			"state": "running", "health": "healthy", "errored": false,
			"project": "travel-prod", "service": service, "working_dir": "/srv/travel",
			"config_files": "/srv/travel/compose.yaml,/srv/travel/prod.yaml", "oneoff": "False",
			"networks": []map[string]any{{"name": "travel-prod_default", "network_id": strings.Repeat("a", 64),
				"endpoint_id": strings.Repeat(fmt.Sprint(i+1), 64), "ip_address": fmt.Sprintf("172.20.0.%d", i+2),
				"global_ipv6_address": "", "aliases": []string{service, fmt.Sprintf("replica-%d", i+1)}}},
		})
	}
	containers[4]["oneoff"] = "True"
	return scope, config, containers
}

// Only the external Docker command boundary is replaced. Argument checks guard
// against widening scope or accidentally requesting secrets/whole inspect data.
func fixtureDockerRunner(t *testing.T, containers []map[string]any) dockerapi.Runner {
	t.Helper()
	return inventoryRunnerFunc(func(ctx context.Context, args ...string) ([]byte, error) {
		t.Helper()
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 3*time.Second {
			t.Fatal("Docker read has no bounded deadline")
		}
		if len(args) > 1 && args[0] == "container" && args[1] == "ls" {
			want := []string{"container", "ls", "--all", "--no-trunc", "--filter", "label=com.docker.compose.project=travel-prod", "--format", "{{.ID}}"}
			if !reflect.DeepEqual(args, want) {
				t.Fatalf("inventory widened the Docker selector: %q", args)
			}
			var ids []string
			for _, container := range containers {
				ids = append(ids, container["id"].(string))
			}
			return []byte(strings.Join(ids, "\n")), nil
		}
		if len(args) < 5 || !reflect.DeepEqual(args[:3], []string{"container", "inspect", "--format"}) {
			t.Fatalf("unexpected Docker read: %q", args)
		}
		format := args[3]
		for _, forbidden := range []string{".Config.Env", "json .}}", "json .Config}}", "json .State}}", "json .NetworkSettings"} {
			if strings.Contains(format, forbidden) {
				t.Fatalf("inspect requests excessive data: %s", forbidden)
			}
		}
		if len(args[4:]) != len(containers) {
			t.Fatalf("inspect omitted listed containers: %q", args[4:])
		}
		ids := map[string]bool{}
		for _, id := range args[4:] {
			ids[id] = true
		}
		var result strings.Builder
		for _, container := range containers {
			if !ids[container["id"].(string)] {
				t.Fatal("inspect changed a physical container ID")
			}
			raw, err := json.Marshal(container)
			if err != nil {
				t.Fatal(err)
			}
			result.Write(raw)
			result.WriteByte('\n')
		}
		return []byte(result.String()), nil
	})
}

func TestDockerInventoryGroupsReplicasAndPreservesExactDeclaredIDs(t *testing.T) {
	scope, config, containers := dockerInventoryFixture()
	got, err := dockerapi.Inventory(context.Background(), fixtureDockerRunner(t, containers), scope, config)
	if err != nil {
		t.Fatal(err)
	}
	if got.Binding.MASID != "opaque MAS ID" || len(got.Workloads) != 2 || len(got.Binding.Workloads) != 2 {
		t.Fatalf("inventory did not bind only declared services: %#v", got)
	}
	planner := got.Workloads[0]
	if planner.Reference != "compose:travel-prod/service:planner-api" || len(planner.Containers) != 2 || planner.OwnerUID == "" {
		t.Fatalf("replicas did not share one logical owner: %#v", planner)
	}
	if got.Binding.Workloads[0].OwnerUID != planner.OwnerUID || got.Binding.Workloads[0].ID != "agent-canonical" || got.Binding.Workloads[1].ID != "mcp-canonical" {
		t.Fatalf("logical IDs changed: %#v", got.Binding)
	}
	container := planner.Containers[0]
	if container.ID != strings.Repeat("1", 64) || container.State != "running" || container.Health != "healthy" || container.Networks[0].IPAddress != "172.20.0.2" {
		t.Fatalf("lost physical endpoint metadata: %#v", container)
	}
	if got.Fingerprint == "" {
		t.Fatal("missing topology fingerprint")
	}
	containers[0]["state"] = "exited"
	config.Workloads[1].AgentID = "replacement"
	if got.Workloads[0].Containers[0].State != "running" || got.Binding.Workloads[0].Environment["AGENT_ID"] != "agent-canonical" {
		t.Fatal("snapshot aliases caller-owned state")
	}
}

func TestDockerInventoryFingerprintIsStableButTracksPhysicalChurn(t *testing.T) {
	scope, config, containers := dockerInventoryFixture()
	read := func() dockerapi.Snapshot {
		t.Helper()
		got, err := dockerapi.Inventory(context.Background(), fixtureDockerRunner(t, containers), scope, config)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	initial := read()
	containers[0], containers[2] = containers[2], containers[0]
	containers[0]["networks"].([]map[string]any)[0]["aliases"] = []string{"replica-3", "planner-api"}
	if reordered := read(); !reflect.DeepEqual(initial, reordered) {
		t.Fatal("engine response or alias order changed deterministic snapshot")
	}
	containers[0]["id"] = strings.Repeat("6", 64)
	containers[0]["networks"].([]map[string]any)[0]["ip_address"] = "172.20.0.99"
	replaced := read()
	if replaced.Fingerprint == initial.Fingerprint || replaced.Binding.Fingerprint != initial.Binding.Fingerprint || replaced.Workloads[0].OwnerUID != initial.Workloads[0].OwnerUID {
		t.Fatal("replica replacement must change topology without replacing logical identity")
	}
	containers = containers[1:]
	if scaled := read(); scaled.Fingerprint == replaced.Fingerprint || scaled.Binding.Fingerprint != replaced.Binding.Fingerprint {
		t.Fatal("replica removal must change only topology")
	}
}

func TestDockerInventoryRejectsInvalidOrPartialObservation(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*declaration.Scope, *declaration.IdentityConfig, *[]map[string]any)
	}{
		{"missing installation", func(s *declaration.Scope, _ *declaration.IdentityConfig, _ *[]map[string]any) { s.Installation = "" }},
		{"wrong platform", func(s *declaration.Scope, _ *declaration.IdentityConfig, _ *[]map[string]any) {
			s.Platform = "kubernetes"
		}},
		{"invalid owner selector", func(s *declaration.Scope, _ *declaration.IdentityConfig, _ *[]map[string]any) {
			s.Owner = "travel-prod*"
		}},
		{"outside declaration", func(_ *declaration.Scope, c *declaration.IdentityConfig, _ *[]map[string]any) {
			c.Workloads[0].Reference = "compose:another/service:tools-api"
		}},
		{"missing service", func(_ *declaration.Scope, _ *declaration.IdentityConfig, c *[]map[string]any) {
			*c = append((*c)[:1], (*c)[2:]...)
		}},
		{"only oneoff service", func(_ *declaration.Scope, _ *declaration.IdentityConfig, c *[]map[string]any) {
			(*c)[1]["oneoff"] = "True"
		}},
		{"unrelated project", func(_ *declaration.Scope, _ *declaration.IdentityConfig, c *[]map[string]any) {
			(*c)[0]["project"] = "travel-prod-other"
		}},
		{"ambiguous replica working directory", func(_ *declaration.Scope, _ *declaration.IdentityConfig, c *[]map[string]any) {
			(*c)[0]["working_dir"] = "/srv/another"
		}},
		{"ambiguous config files", func(_ *declaration.Scope, _ *declaration.IdentityConfig, c *[]map[string]any) {
			(*c)[0]["config_files"] = "/srv/other.yaml"
		}},
		{"missing working directory", func(_ *declaration.Scope, _ *declaration.IdentityConfig, c *[]map[string]any) {
			delete((*c)[0], "working_dir")
		}},
		{"missing config files", func(_ *declaration.Scope, _ *declaration.IdentityConfig, c *[]map[string]any) {
			delete((*c)[0], "config_files")
		}},
		{"missing oneoff status", func(_ *declaration.Scope, _ *declaration.IdentityConfig, c *[]map[string]any) {
			delete((*c)[0], "oneoff")
		}},
		{"missing state", func(_ *declaration.Scope, _ *declaration.IdentityConfig, c *[]map[string]any) {
			delete((*c)[0], "state")
		}},
		{"container error", func(_ *declaration.Scope, _ *declaration.IdentityConfig, c *[]map[string]any) {
			(*c)[0]["errored"] = true
		}},
		{"duplicate physical ID", func(_ *declaration.Scope, _ *declaration.IdentityConfig, c *[]map[string]any) {
			(*c)[1]["id"] = (*c)[0]["id"]
		}},
		{"partial physical ID", func(_ *declaration.Scope, _ *declaration.IdentityConfig, c *[]map[string]any) {
			(*c)[0]["id"] = "123abc"
		}},
		{"malformed endpoint", func(_ *declaration.Scope, _ *declaration.IdentityConfig, c *[]map[string]any) {
			(*c)[0]["networks"].([]map[string]any)[0]["ip_address"] = "not-an-address"
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			scope, config, containers := dockerInventoryFixture()
			tc.mutate(&scope, &config, &containers)
			got, err := dockerapi.Inventory(context.Background(), fixtureDockerRunner(t, containers), scope, config)
			if err == nil || !reflect.DeepEqual(got, dockerapi.Snapshot{}) {
				t.Fatalf("invalid observation produced usable partial snapshot: %#v, %v", got, err)
			}
		})
	}
}

func TestDockerInventoryAcceptsDifferentServiceGenerationProvenance(t *testing.T) {
	scope, config, containers := dockerInventoryFixture()
	containers[1]["config_files"] = "/srv/travel/compose.yaml,/srv/travel/tools-generation.yaml"
	containers[3]["working_dir"] = "/srv/platform"
	containers[3]["config_files"] = "/srv/platform/compose.yaml"
	containers[4]["config_files"] = "/srv/travel/compose.yaml,/srv/travel/job.yaml"
	got, err := dockerapi.Inventory(context.Background(), fixtureDockerRunner(t, containers), scope, config)
	if err != nil || len(got.Workloads) != 2 || len(got.Workloads[0].Containers) != 2 {
		t.Fatalf("different unrelated service or generation provenance prevented scoped adoption: %#v, %v", got, err)
	}
}

func TestDockerInventoryPreservesCancellationAndRedactsRunnerFailures(t *testing.T) {
	scope, config, _ := dockerInventoryFixture()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := dockerapi.Inventory(ctx, inventoryRunnerFunc(func(context.Context, ...string) ([]byte, error) {
		t.Fatal("canceled inventory invoked Docker")
		return nil, nil
	}), scope, config)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("lost cancellation: %v", err)
	}
	_, err = dockerapi.Inventory(context.Background(), inventoryRunnerFunc(func(context.Context, ...string) ([]byte, error) {
		return []byte("secret-output"), errors.New("secret-error")
	}), scope, config)
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("runner failure was absent or leaked raw diagnostics: %v", err)
	}
}

func TestDockerInventoryRejectsTruncatedDuplicateAndOversizedInspect(t *testing.T) {
	scope, config, containers := dockerInventoryFixture()
	cases := []struct {
		name   string
		mutate func([]byte) []byte
	}{
		{"truncated JSON", func(raw []byte) []byte { return raw[:len(raw)-4] }},
		{"missing record", func(raw []byte) []byte { return raw[strings.IndexByte(string(raw), '\n')+1:] }},
		{"duplicate record", func(raw []byte) []byte { return append(raw, raw[:strings.IndexByte(string(raw), '\n')+1]...) }},
		{"unexpected record", func(raw []byte) []byte {
			return []byte(strings.Replace(string(raw), strings.Repeat("1", 64), strings.Repeat("9", 64), 1))
		}},
		{"oversized output", func([]byte) []byte { return []byte(strings.Repeat("x", dockerapi.MaxOutput+1)) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixture := fixtureDockerRunner(t, containers)
			runner := inventoryRunnerFunc(func(ctx context.Context, args ...string) ([]byte, error) {
				out, err := fixture.Run(ctx, args...)
				if args[1] == "inspect" {
					out = tc.mutate(out)
				}
				return out, err
			})
			got, err := dockerapi.Inventory(context.Background(), runner, scope, config)
			if err == nil || !reflect.DeepEqual(got, dockerapi.Snapshot{}) {
				t.Fatalf("partial inspect produced a snapshot: %#v, %v", got, err)
			}
		})
	}
}

func TestDockerInventoryAcceptsAuthoritativeEmptyConfiguration(t *testing.T) {
	scope, config, _ := dockerInventoryFixture()
	config.Workloads = []declaration.WorkloadIdentity{}
	got, err := dockerapi.Inventory(context.Background(), fixtureDockerRunner(t, nil), scope, config)
	if err != nil || got.Fingerprint == "" || len(got.Workloads) != 0 || len(got.Binding.Workloads) != 0 {
		t.Fatalf("explicit removal did not produce complete empty snapshot: %#v, %v", got, err)
	}
}

func TestCommandDockerRunnerBoundsExecutionAndRedactsErrors(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	if err := os.Symlink(executable, filepath.Join(binDir, "docker")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	t.Setenv("IOC_DOCKER_RUNNER_TEST_PROCESS", "1")
	runner := dockerapi.CommandRunner{}
	args := []string{"-test.run=^TestDockerCommandProcess$", "--", "success", "literal $(echo secret)"}
	out, err := runner.Run(context.Background(), args...)
	if err != nil || string(out) != "literal $(echo secret)" {
		t.Fatalf("command did not preserve literal arguments: %q, %v", out, err)
	}
	for _, mode := range []string{"error", "oversized"} {
		out, err := runner.Run(context.Background(), "-test.run=^TestDockerCommandProcess$", "--", mode)
		if err == nil || len(out) != 0 || strings.Contains(err.Error(), "secret") {
			t.Fatalf("%s returned %d output bytes and error %v", mode, len(out), err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	_, err = runner.Run(ctx, "-test.run=^TestDockerCommandProcess$", "--", "block")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("lost command deadline: %v", err)
	}
}

// The temporary docker executable is this test binary, never an engine or shell.
func TestDockerCommandProcess(t *testing.T) {
	if os.Getenv("IOC_DOCKER_RUNNER_TEST_PROCESS") != "1" {
		return
	}
	for i, arg := range os.Args {
		if arg != "--" {
			continue
		}
		switch os.Args[i+1] {
		case "success":
			fmt.Print(os.Args[i+2])
			os.Exit(0)
		case "error":
			fmt.Fprint(os.Stdout, "secret-stdout")
			fmt.Fprint(os.Stderr, "secret-stderr")
			os.Exit(7)
		case "oversized":
			fmt.Print(strings.Repeat("x", dockerapi.MaxOutput+1))
			os.Exit(0)
		case "block":
			time.Sleep(time.Minute)
			os.Exit(0)
		}
	}
	os.Exit(8)
}
