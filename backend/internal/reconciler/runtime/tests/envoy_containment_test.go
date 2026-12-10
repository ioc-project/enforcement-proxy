// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"text/template"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
	dockerruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/runtime"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/runtime/observation"
)

func TestEnvoyContainmentRejectsDriftBeforeAnyFenceReleaseAndStopsApps(t *testing.T) {
	for _, mutation := range []string{"extra-network", "external-network", "driver", "ipv6", "ipv6-option-enabled", "ipv6-option-invalid", "ipv4-option-disabled", "gateway-mode", "extra-option", "ownership", "cotenant", "missing-gateway", "wrong-id", "privileged", "cap-add", "missing-cap-drop", "missing-no-new-privileges", "socket-mount", "namespace-cotenant", "ipam-gateway", "kernel-forwarding", "kernel-forwarding-observed"} {
		t.Run(mutation, func(t *testing.T) {
			runtime, plan, drift, stopped := containedReplicaRuntimeFixture(t)
			*drift = mutation
			if err := runtime.StageReplicaFences(context.Background(), plan); err == nil {
				t.Fatal("unsafe physical boundary released application startup")
			}
			if !*stopped {
				t.Fatal("unsafe application was left running after qualification failed")
			}
			for _, fence := range plan.Replicas.Startup {
				if _, err := os.Stat(filepath.Join(fence.ControlDirectory, "ready")); !os.IsNotExist(err) {
					t.Fatal("startup receipt published before containment qualification")
				}
			}
		})
	}
}

func TestEnvoyContainmentRenewalStopsAppsOnPhysicalNetworkDrift(t *testing.T) {
	runtime, plan, drift, stopped := containedReplicaRuntimeFixture(t)
	if err := runtime.StageReplicaFences(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	if err := runtime.VerifyReplicaFences(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	*drift = "cotenant"
	if err := runtime.VerifyReplicaFences(context.Background(), plan); err == nil {
		t.Fatal("unexpected cotenant renewed a valid physical fence")
	}
	if !*stopped {
		t.Fatal("network drift did not stop contained applications")
	}
}

func containedReplicaRuntimeFixture(t *testing.T) (*dockerruntime.DockerRuntime, planmodel.HTTPPlan, *string, *bool) {
	t.Helper()
	runtime, plan, _ := replicaRuntimeFixture(t)
	boundary := &planmodel.DockerEnvoyContainment{Revision: planmodel.DockerEnvoyContainmentRevision, Installation: "installation", GatewayOwner: "gateway", Applications: map[string]string{}, Networks: map[string]planmodel.ComposeNetworkDefinition{}, IngressPeers: map[string][]string{}}
	idByService := map[string]string{}
	for i, name := range contract.SortedNames(plan.Replicas.Startup) {
		idByService[name] = fmt.Sprintf("%064x", i+1)
	}
	networkIDs := map[string]string{}
	for i, name := range contract.SortedNames(plan.Workloads) {
		key := "private-" + name
		boundary.Applications[name] = key
		boundary.Networks[key] = planmodel.ComposeNetworkDefinition{Name: "project_" + key, Driver: "bridge", Internal: true, DriverOpts: map[string]string{"com.docker.network.bridge.gateway_mode_ipv4": "isolated"}}
		networkIDs[name] = fmt.Sprintf("%064x", i+1000)
	}
	plan.EnvoyContainment = boundary
	original := runtime.Executor
	drift := ""
	stopped := false
	stagedPeers := map[string]bool{}
	peerID := strings.Repeat("e", 64)
	trustedPeers := func() []string {
		peers := []string{}
		for _, names := range boundary.IngressPeers {
			peers = append(peers, names...)
		}
		slices.Sort(peers)
		return slices.Compact(peers)
	}
	peerObservation := func(name string) observation.Inspection {
		yes := true
		peer := observation.Inspection{ID: peerID, Service: name, Project: runtime.Setup.Project, WorkingDir: runtime.Setup.ProjectDirectory, State: "running", Running: &yes, NetworkMode: "project_default"}
		for app, key := range boundary.Applications {
			if slices.Contains(boundary.IngressPeers[key], name) {
				peer.Networks = append(peer.Networks, docker.Network{Name: boundary.Networks[key].Name, NetworkID: networkIDs[app], IPAddress: "10.0.0.4"})
			}
		}
		return peer
	}

	runtime.Executor = func(ctx context.Context, command docker.Command) ([]byte, error) {
		if command.Args[0] == "compose" && slices.Contains(command.Args, "up") {
			for _, peer := range trustedPeers() {
				if slices.Contains(command.Args, peer) {
					stagedPeers[peer] = true
				}
			}
			return nil, nil
		}
		if command.Args[0] == "container" && command.Args[1] == "ls" {
			for _, peer := range trustedPeers() {
				if slices.Contains(command.Args, "label=com.docker.compose.service="+peer) {
					if !stagedPeers[peer] {
						return nil, nil
					}
					return []byte(peerID), nil
				}
			}
		}
		if command.Args[0] == "container" && command.Args[1] == "inspect" && !strings.Contains(command.Args[3], "namespace_mode") && command.Args[len(command.Args)-1] == peerID {
			if !stagedPeers["ui"] {
				return nil, fmt.Errorf("peer has not been staged")
			}
			raw, _ := json.Marshal(peerObservation("ui"))
			return raw, nil
		}
		if command.Args[0] == "exec" && len(command.Args) == 5 && command.Args[4] == dockerruntime.EnvoyGatewayRoutingCommand {
			if drift == "kernel-forwarding-observed" {
				return []byte("routing-enabled"), nil
			}
			return []byte("routing-disabled\n"), nil
		}
		if command.Args[0] == "network" {
			output := bytes.Buffer{}
			for _, name := range contract.SortedNames(boundary.Applications) {
				key := boundary.Applications[name]
				network := dockerruntime.EnvoyNetworkObservation{ID: networkIDs[name], Name: boundary.Networks[key].Name, Driver: "bridge", Internal: true, Options: map[string]string{"com.docker.network.bridge.gateway_mode_ipv4": "isolated", "com.docker.network.enable_ipv4": "true"}, Installation: "installation", Application: name, Project: runtime.Setup.Project, Key: key, Containers: []string{idByService[name], idByService["gateway"]}}
				for _, peer := range boundary.IngressPeers[key] {
					if stagedPeers[peer] {
						network.Containers = append(network.Containers, peerID)
					}
				}
				switch drift {
				case "ipam-gateway":
					network.Gateways = []string{"172.29.0.1"}
				case "external-network":
					network.Internal = false
				case "driver":
					network.Driver = "overlay"
				case "ipv6":
					network.IPv6 = true
				case "ipv6-option-disabled":
					network.Options["com.docker.network.enable_ipv6"] = "false"
				case "ipv6-option-enabled":
					network.Options["com.docker.network.enable_ipv6"] = "true"
				case "ipv6-option-invalid":
					network.Options["com.docker.network.enable_ipv6"] = "0"
				case "ipv4-option-disabled":
					network.Options["com.docker.network.enable_ipv4"] = "false"
				case "gateway-mode":
					network.Options["com.docker.network.bridge.gateway_mode_ipv4"] = "nat"
				case "extra-option":
					network.Options["com.docker.network.bridge.enable_icc"] = "true"
				case "ownership":
					network.Installation = "foreign"
				case "cotenant":
					network.Containers = append(network.Containers, strings.Repeat("f", 64))
				case "missing-gateway":
					network.Containers = network.Containers[:1]
				case "wrong-id":
					network.ID = strings.Repeat("f", 64)
				}
				raw, _ := json.Marshal(network)
				output.Write(raw)
				output.WriteByte('\n')
			}
			return output.Bytes(), nil
		}
		if command.Args[0] == "container" && command.Args[1] == "ls" && slices.Contains(command.Args, "--quiet") {
			ids := []string{}
			for _, name := range contract.SortedNames(plan.Replicas.Startup) {
				ids = append(ids, idByService[name])
			}
			for _, peer := range trustedPeers() {
				if stagedPeers[peer] {
					ids = append(ids, peerID)
				}
			}
			if drift == "namespace-cotenant" {
				ids = append(ids, strings.Repeat("f", 64))
			}
			return []byte(strings.Join(ids, "\n")), nil
		}
		if command.Args[0] == "container" && command.Args[1] == "inspect" && strings.Contains(command.Args[3], "namespace_mode") {
			output := bytes.Buffer{}
			for _, name := range contract.SortedNames(plan.Replicas.Startup) {
				raw, _ := json.Marshal(map[string]string{"id": idByService[name], "name": "/project-" + name, "namespace_mode": "project_default"})
				output.Write(raw)
				output.WriteByte('\n')
			}
			for _, peer := range trustedPeers() {
				if stagedPeers[peer] {
					raw, _ := json.Marshal(map[string]string{"id": peerID, "name": "/project-" + peer, "namespace_mode": "project_default"})
					output.Write(raw)
					output.WriteByte('\n')
				}
			}
			if drift == "namespace-cotenant" {
				raw, _ := json.Marshal(map[string]string{"id": strings.Repeat("f", 64), "name": "/foreign", "namespace_mode": "container:" + idByService["gateway"]})
				output.Write(raw)
			}
			return output.Bytes(), nil
		}
		if command.Args[0] == "container" && command.Args[1] == "ls" {
			output := bytes.Buffer{}
			for _, name := range contract.SortedNames(boundary.Applications) {
				raw, _ := json.Marshal(map[string]string{"id": idByService[name], "service": name, "working_dir": runtime.Setup.ProjectDirectory, "oneoff": "false"})
				output.Write(raw)
				output.WriteByte('\n')
			}
			return output.Bytes(), nil
		}
		if command.Args[0] == "container" && command.Args[1] == "stop" {
			stopped = true
			return nil, nil
		}
		raw, err := original(ctx, command)
		if err != nil || command.Args[0] != "container" {
			return raw, err
		}
		decoder := json.NewDecoder(bytes.NewReader(raw))
		output := bytes.Buffer{}
		for {
			var item observation.Inspection
			err := decoder.Decode(&item)
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			if key, app := boundary.Applications[item.Service]; app {
				no := false
				item.Privileged = &no
				item.CapDrop = []string{"ALL"}
				item.SecurityOpt = []string{"no-new-privileges:true"}
				item.Networks = []docker.Network{{Name: boundary.Networks[key].Name, NetworkID: networkIDs[item.Service], IPAddress: "10.0.0.2"}}
				switch drift {
				case "extra-network":
					item.Networks = append(item.Networks, docker.Network{Name: "bypass", IPAddress: "172.16.0.2"})
				case "privileged":
					yes := true
					item.Privileged = &yes
				case "cap-add":
					item.CapAdd = []string{"NET_ADMIN"}
				case "missing-cap-drop":
					item.CapDrop = nil
				case "missing-no-new-privileges":
					item.SecurityOpt = nil
				case "socket-mount":
					no := false
					item.Mounts = append(item.Mounts, observation.Mount{Type: "bind", Source: "/var/run/docker.sock", Target: "/socket", RW: &no})
				}
			} else if item.Service == "gateway" {
				item.Sysctls = map[string]string{}
				for key, value := range planmodel.DockerEnvoyGatewaySysctls() {
					item.Sysctls[key] = value
				}
				if drift == "kernel-forwarding" {
					item.Sysctls["net.ipv4.ip_forward"] = "1"
				}
				for _, name := range contract.SortedNames(boundary.Applications) {
					key := boundary.Applications[name]
					item.Networks = append(item.Networks, docker.Network{Name: boundary.Networks[key].Name, NetworkID: networkIDs[name], IPAddress: "10.0.0.3"})
				}
			}
			result, _ := json.Marshal(item)
			output.Write(result)
			output.WriteByte('\n')
		}
		return output.Bytes(), nil
	}
	// The old fixture's returned plan is a value; the physical fence paths and
	// immutable generation remain identical while the new containment is attached.
	if !slices.Contains(contract.SortedNames(plan.Replicas.Startup), "gateway") {
		t.Fatal("fixture lacks gateway")
	}
	return runtime, plan, &drift, &stopped
}

func TestEnvoyApplyStagesTrustedIngressBeforeAnyFenceRelease(t *testing.T) {
	runtime, plan, _, _ := containedReplicaRuntimeFixture(t)
	key := plan.EnvoyContainment.Applications[contract.SortedNames(plan.EnvoyContainment.Applications)[0]]
	plan.EnvoyContainment.IngressPeers[key] = []string{"ui"}
	delegate := runtime.Executor
	staged := false
	observedProcess := false
	runtime.Executor = func(ctx context.Context, command docker.Command) ([]byte, error) {
		if command.Args[0] == "compose" && slices.Contains(command.Args, "up") && slices.Contains(command.Args, "ui") {
			if !slices.Contains(command.Args, "--force-recreate") || !slices.Contains(command.Args, "--no-deps") {
				t.Fatal("trusted ingress was not independently recreated")
			}
			for _, fence := range plan.Replicas.Startup {
				if _, err := os.Stat(filepath.Join(fence.ControlDirectory, "ready")); !os.IsNotExist(err) {
					t.Fatal("startup fence released before trusted ingress staging")
				}
			}
			staged = true
		}
		if command.Args[0] == "exec" && command.Args[len(command.Args)-1] == observation.ProcessIdentityCommand {
			if !staged {
				t.Fatal("startup qualification began before trusted ingress was staged")
			}
			observedProcess = true
		}
		return delegate(ctx, command)
	}
	path := filepath.Join(runtime.Setup.OutputDirectory, "generations", plan.Generation, "compose.override.json")
	if err := runtime.Apply(context.Background(), plan, path, nil); err != nil {
		t.Fatal(err)
	}
	if !staged || !observedProcess {
		t.Fatal("Apply did not independently stage the trusted ingress before fence qualification")
	}
	if _, business := plan.Workloads["ui"]; business {
		t.Fatal("trusted ingress became a business workload")
	}
}

func TestEnvoyApplyStopsAppsWhenTrustedIngressStagingFails(t *testing.T) {
	runtime, plan, _, stopped := containedReplicaRuntimeFixture(t)
	key := plan.EnvoyContainment.Applications[contract.SortedNames(plan.EnvoyContainment.Applications)[0]]
	plan.EnvoyContainment.IngressPeers[key] = []string{"ui"}
	delegate := runtime.Executor
	attempted := false
	runtime.Executor = func(ctx context.Context, command docker.Command) ([]byte, error) {
		if command.Args[0] == "compose" && slices.Contains(command.Args, "up") && slices.Contains(command.Args, "ui") {
			attempted = true
			return nil, fmt.Errorf("trusted ingress start failed")
		}
		return delegate(ctx, command)
	}
	path := filepath.Join(runtime.Setup.OutputDirectory, "generations", plan.Generation, "compose.override.json")
	if err := runtime.Apply(context.Background(), plan, path, nil); err == nil {
		t.Fatal("failed trusted ingress staging activated apps")
	}
	if !attempted || !*stopped {
		t.Fatal("failed trusted ingress staging did not stop application processes")
	}
	for _, fence := range plan.Replicas.Startup {
		if _, err := os.Stat(filepath.Join(fence.ControlDirectory, "ready")); !os.IsNotExist(err) {
			t.Fatal("startup receipt survived failed ingress staging")
		}
	}
}

func TestEnvoyDependencyPreparationRecreatesGatewayNamespaceOwnerAndGuard(t *testing.T) {
	plan, setup := buildReplicaFixture(t)
	gateway := plan.Replicas.Model.Services["gateway"]
	gateway.NetworkMode = "service:anchor"
	gateway.DependsOn = map[string]planmodel.ComposeDependency{"guard": {Condition: "service_completed_successfully"}}
	plan.Replicas.Model.Services["gateway"] = gateway
	image := "sha256:" + strings.Repeat("c", 64)
	plan.Replicas.Model.Services["anchor"] = planmodel.ComposeService{ImageID: image, Entrypoint: []string{"/anchor"}}
	plan.Replicas.Model.Services["guard"] = planmodel.ComposeService{ImageID: image, Entrypoint: []string{"/guard"}, NetworkMode: "service:anchor"}
	plan.EnvoyContainment = &planmodel.DockerEnvoyContainment{GatewayOwner: "anchor"}
	runtime := &dockerruntime.DockerRuntime{Setup: setup}
	recreated := []string{}
	selected := []string{}
	ids := map[string]string{"anchor": strings.Repeat("c", 64), "guard": strings.Repeat("d", 64)}
	runtime.Executor = func(_ context.Context, command docker.Command) ([]byte, error) {
		if command.Args[0] == "compose" && slices.Contains(command.Args, "up") {
			name := command.Args[len(command.Args)-1]
			if !slices.Contains(command.Args, "--force-recreate") {
				t.Fatalf("%s could retain stale namespace state after owner recreation", name)
			}
			if name == "guard" && !slices.Equal(recreated, []string{"anchor"}) {
				t.Fatal("namespace guard was recreated before its namespace owner")
			}
			recreated = append(recreated, name)
			return nil, nil
		}
		if command.Args[0] == "compose" {
			if index := slices.Index(command.Args, "ps"); index >= 0 {
				selected = command.Args[index+3:]
				values := []string{}
				for _, name := range selected {
					values = append(values, ids[name])
				}
				return []byte(strings.Join(values, "\n")), nil
			}
		}
		if command.Args[0] == "container" {
			output := bytes.Buffer{}
			for _, name := range selected {
				item := observation.DependencyObservation{ID: ids[name], Service: name, ImageID: image, Path: "/" + name, Project: setup.Project, WorkingDir: setup.ProjectDirectory, Oneoff: "false", State: "running", Running: true, StartedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
				if name == "guard" {
					item.State = "exited"
					item.Running = false
					item.ExitCode = 0
					item.StartedAt = item.StartedAt.Add(time.Second)
					item.NetworkMode = "container:" + ids["anchor"]
				}
				raw, _ := json.Marshal(item)
				output.Write(raw)
				output.WriteByte('\n')
			}
			return output.Bytes(), nil
		}
		return nil, fmt.Errorf("unexpected dependency operation")
	}
	if err := runtime.EnsureReplicaDependencies(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(recreated, []string{"anchor", "guard"}) {
		t.Fatal("namespace owner and its completed guard were not recreated in order")
	}
}

func TestEnvoyGatewayRoutingCommandReadsAndRejectsUnsafeValues(t *testing.T) {
	dir := t.TempDir()
	cmd := dockerruntime.EnvoyGatewayRoutingCommand
	paths := []string{"/proc/sys/net/ipv4/ip_forward", "/proc/sys/net/ipv4/conf/all/accept_source_route", "/proc/sys/net/ipv4/conf/default/accept_source_route", "/proc/sys/net/ipv6/conf/all/forwarding"}
	for i, path := range paths {
		file := filepath.Join(dir, fmt.Sprintf("sysctl-%d", i))
		if err := os.WriteFile(file, []byte("0\n"), 0600); err != nil {
			t.Fatal(err)
		}
		cmd = strings.Replace(cmd, path, file, 1)
	}
	out, err := exec.Command("/bin/sh", "-c", cmd).Output()
	if err != nil || strings.TrimSpace(string(out)) != "routing-disabled" {
		t.Fatalf("safe values rejected: %s, %v", out, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sysctl-2"), []byte("1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("/bin/sh", "-c", cmd).Run(); err == nil {
		t.Fatal("unsafe source routing accepted")
	}
}

func TestEnvoyNetworkProjectionAllowsOmittedGateway(t *testing.T) {
	format, err := template.New("inspect").Option("missingkey=error").Funcs(template.FuncMap{"json": func(value any) string { raw, _ := json.Marshal(value); return string(raw) }}).Parse(dockerruntime.EnvoyNetworkProjection)
	if err != nil {
		t.Fatal(err)
	}
	input := map[string]any{"Id": "id", "Name": "private", "Driver": "bridge", "Internal": true, "EnableIPv6": false, "Options": map[string]string{}, "Labels": map[string]string{}, "IPAM": map[string]any{"Config": []map[string]any{{"Subnet": "10.0.0.0/24"}}}, "Containers": map[string]any{}}
	var output bytes.Buffer
	if err := format.Execute(&output, input); err != nil {
		t.Fatalf("isolated network without Gateway: %v", err)
	}
	var observed dockerruntime.EnvoyNetworkObservation
	if err := json.Unmarshal(output.Bytes(), &observed); err != nil || !slices.Equal(observed.Gateways, []string{""}) {
		t.Fatalf("invalid omitted gateway projection: %s, %v", output.String(), err)
	}
}

func TestEnvoyNamespaceInventoryToleratesOnlyConfirmedUnrelatedRemoval(t *testing.T) {
	for _, scenario := range []string{"unrelated-removed", "protected-removed", "persistent-error", "new-cotenant"} {
		t.Run(scenario, func(t *testing.T) {
			runtime, plan, drift, stopped := containedReplicaRuntimeFixture(t)
			base := runtime.Executor
			failed := false
			runtime.Executor = func(ctx context.Context, command docker.Command) ([]byte, error) {
				global := command.Args[0] == "container" && command.Args[1] == "ls" && slices.Contains(command.Args, "--quiet") && len(command.Args) == 4
				inspect := command.Args[0] == "container" && command.Args[1] == "inspect" && strings.Contains(command.Args[3], "namespace_mode")
				if global {
					raw, err := base(ctx, command)
					if !failed {
						return append(raw, []byte("\n"+strings.Repeat("e", 64))...), err
					}
					if scenario == "protected-removed" {
						fields := strings.Fields(string(raw))
						return []byte(strings.Join(fields[1:], "\n")), err
					}
					if scenario == "new-cotenant" {
						*drift = "namespace-cotenant"
						return base(ctx, command)
					}
					return raw, err
				}
				if inspect && (!failed || scenario == "persistent-error") {
					failed = true
					return nil, fmt.Errorf("removed fixture")
				}
				return base(ctx, command)
			}
			err := runtime.StageReplicaFences(context.Background(), plan)
			if scenario == "unrelated-removed" {
				if err != nil {
					t.Fatal(err)
				}
				if *stopped {
					t.Fatal("unrelated removal stopped applications")
				}
			} else if err == nil || !*stopped {
				t.Fatalf("unsafe/incomplete inventory did not fail closed: %v", err)
			}
		})
	}
}

func TestEnvoyContainmentAcceptsExplicitlyDisabledIPv6(t *testing.T) {
	runtime, plan, drift, stopped := containedReplicaRuntimeFixture(t)
	*drift = "ipv6-option-disabled"
	if err := runtime.StageReplicaFences(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	if err := runtime.VerifyReplicaFences(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	if *stopped {
		t.Fatal("safe network stopped applications")
	}
}
