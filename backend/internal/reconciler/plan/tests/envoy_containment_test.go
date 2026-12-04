// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	planapi "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
)

func TestEnvoyContainmentReplacesEveryApplicationNetworkIncludingSingleton(t *testing.T) {
	ids, base, options := replicaModelFixture(t)
	options.EnvoyContainment = true
	options.GatewayHost = "envoy"
	one := 1
	caller := base.Services["caller"]
	caller.Scale = &one
	caller.ContainerName = "ioc-caller"
	caller.Networks = map[string]planapi.ComposeNetwork{"old-a": {}, "old-b": {}}
	base.Services["caller"] = caller
	base.Networks = map[string]planapi.ComposeNetworkDefinition{"old-a": {Driver: "bridge"}, "old-b": {Driver: "bridge"}, "default": {}}
	exp, err := planapi.ExpandDockerReplicas(ids, base, options)
	if err != nil {
		t.Fatal(err)
	}
	if exp.Slots["caller"][0].Service == "caller" || !slices.Contains(exp.OriginalServices, "caller") {
		t.Fatal("singleton application retains original unfenced service")
	}
	if got := exp.Model.Services[exp.Slots["caller"][0].Service].ContainerName; got != caller.ContainerName {
		t.Fatalf("singleton display name is %q, want %q", got, caller.ContainerName)
	}
	for physical, key := range exp.EnvoyContainment.Applications {
		app := exp.Model.Services[physical]
		definition := exp.EnvoyContainment.Networks[key]
		if len(app.Networks) != 1 || !definition.Internal || definition.DriverOpts["com.docker.network.bridge.gateway_mode_ipv4"] != "isolated" || definition.EnableIPv6 {
			t.Fatal("application lacks isolated private bridge")
		}
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("Docker CLI required for normalized Compose merge evidence")
	}
	directory := t.TempDir()
	source := filepath.Join(directory, "base.json")
	raw, _ := json.Marshal(base)
	if err := os.WriteFile(source, raw, 0600); err != nil {
		t.Fatal(err)
	}
	plan, err := planapi.BuildHTTPPlan(ids, exp.Model, planapi.EnvoyOptions{ReplicaSources: exp.ReplicaSources, Installation: options.Installation, Epoch: options.Epoch, OutputDirectory: options.OutputDirectory, GatewayService: "gateway", GatewayHost: "gateway", ListenerPort: 8444})
	if err != nil {
		t.Fatal(err)
	}
	override, err := planapi.MergeReplicaOverride(plan, exp, options.OutputDirectory)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(directory, "compose.override.json")
	if err := os.WriteFile(target, override, 0600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command("docker", "compose", "-p", "project", "--profile", "*", "-f", source, "-f", target, "config", "--format", "json").CombinedOutput()
	if err != nil {
		t.Fatalf("actual Compose normalization failed: %s %v\n%s", output, err, override)
	}
	if evidence := os.Getenv("IOC_ENVOY_CONTAINMENT_EVIDENCE_DIR"); evidence != "" {
		if err := os.MkdirAll(evidence, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(evidence, "docker-compose-normalized-fixture.json"), output, 0644); err != nil {
			t.Fatal(err)
		}
	}
	var final planapi.ComposeModel
	if err := json.Unmarshal(output, &final); err != nil {
		t.Fatal(err)
	}
	for physical, key := range exp.EnvoyContainment.Applications {
		app := final.Services[physical]
		if exp.ReplicaSources[physical] == "caller" && (app.ContainerName != caller.ContainerName || final.Services["caller"].ContainerName != "") {
			t.Fatalf("Compose did not move the singleton display name to the physical slot: %#v", app)
		}
		if len(app.Networks) != 1 {
			t.Fatalf("Compose inherited old application attachments: %s %#v", physical, app.Networks)
		}
		if _, exists := app.Networks[key]; !exists {
			t.Fatalf("isolated attachment absent: %#v", app.Networks)
		}
		if final.Services[exp.ReplicaSources[physical]].Scale == nil || *final.Services[exp.ReplicaSources[physical]].Scale != 0 {
			t.Fatal("original application can still start")
		}
	}
}

func TestEnvoyContainmentSeparatesLoopbackMCPAndAttachesGatewayNamespaceOwner(t *testing.T) {
	ids, model, options := replicaModelFixture(t)
	options.EnvoyContainment = true
	options.GatewayHost = "envoy"
	one := 1
	tools := model.Services["tools"]
	tools.Deploy.Replicas = &one
	tools.Environment["MCP_SERVER_HOST"] = "127.0.0.1"
	tools.NetworkMode = "service:anchor"
	model.Services["tools"] = tools
	gateway := model.Services["gateway"]
	gateway.NetworkMode = "service:anchor"
	model.Services["gateway"] = gateway
	model.Services["anchor"] = planapi.ComposeService{Environment: map[string]string{}}
	exp, err := planapi.ExpandDockerReplicas(ids, model, options)
	if err != nil {
		t.Fatal(err)
	}
	physical := exp.Slots["tools"][0].Service
	app := exp.Model.Services[physical]
	if app.NetworkMode != "" || app.Environment["MCP_SERVER_HOST"] != "0.0.0.0" || exp.EnvoyContainment.GatewayOwner != "anchor" {
		t.Fatal("MCP remains inside trusted gateway namespace")
	}
	for key := range exp.EnvoyContainment.Networks {
		if _, ok := exp.Model.Services["anchor"].Networks[key]; !ok {
			t.Fatal("gateway namespace owner lacks private bridge")
		}
	}
	if _, err := planapi.BuildHTTPPlan(ids, exp.Model, planapi.EnvoyOptions{ReplicaSources: exp.ReplicaSources, Installation: options.Installation, Epoch: options.Epoch, OutputDirectory: options.OutputDirectory, GatewayService: "gateway", GatewayHost: "envoy", ListenerPort: 8444}); err != nil {
		t.Fatal(err)
	}
}

func TestEnvoyContainmentRejectsEscapeCapabilitiesAndBusinessIngressPeers(t *testing.T) {
	for _, capability := range []string{"privileged", "capability", "namespace", "pid", "mount", "business-peer", "device"} {
		t.Run(capability, func(t *testing.T) {
			ids, model, opts := replicaModelFixture(t)
			opts.EnvoyContainment = true
			app := model.Services["caller"]
			switch capability {
			case "privileged":
				app.Privileged = true
			case "capability":
				app.CapAdd = []string{"NET_ADMIN"}
			case "namespace":
				app.NetworkMode = "host"
			case "pid":
				app.PIDMode = "host"
			case "mount":
				app.Volumes = []planapi.VolumeMount{{Type: "bind", Source: "/var/run/docker.sock", Target: "/socket", ReadOnly: true}}
			case "business-peer":
				opts.EnvoyTrustedIngressPeers = map[string][]string{"caller": {"tools"}}
			case "device":
				app.Unsupported = []string{"devices"}
			}
			model.Services["caller"] = app
			if _, err := planapi.ExpandDockerReplicas(ids, model, opts); err == nil {
				t.Fatal("unsupported escape capability qualified")
			}
		})
	}
}

func TestEnvoyContainmentRequiresExplicitExactTrustedIngressPeer(t *testing.T) {
	ids, model, options := replicaModelFixture(t)
	options.EnvoyContainment = true
	options.GatewayHost = "gateway"
	options.EnvoyTrustedIngressPeers = map[string][]string{"caller": {"ui"}}
	model.Services["ui"] = planapi.ComposeService{Environment: map[string]string{}}
	exp, err := planapi.ExpandDockerReplicas(ids, model, options)
	if err != nil {
		t.Fatal(err)
	}
	for _, slot := range exp.Slots["caller"] {
		key := exp.EnvoyContainment.Applications[slot.Service]
		if !slices.Equal(exp.EnvoyContainment.IngressPeers[key], []string{"ui"}) {
			t.Fatal("explicit ingress capability was lost")
		}
	}
	for _, slot := range exp.Slots["tools"] {
		key := exp.EnvoyContainment.Applications[slot.Service]
		if len(exp.EnvoyContainment.IngressPeers[key]) != 0 {
			t.Fatal("ingress capability widened to business peer")
		}
	}
}

func TestEnvoyTrustedIngressComposeDoesNotDependOnDisabledOriginal(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("Docker CLI required for normalized Compose validation")
	}
	ids, model, options := replicaModelFixture(t)
	options.EnvoyContainment = true
	options.GatewayHost = "gateway"
	options.EnvoyTrustedIngressPeers = map[string][]string{"caller": {"ui"}}
	model.Networks = map[string]planapi.ComposeNetworkDefinition{"default": {}}
	ui := model.Services["gateway"]
	ui.DependsOn = map[string]planapi.ComposeDependency{"caller": {Condition: "service_healthy"}}
	model.Services["ui"] = ui
	directory := t.TempDir()
	base := filepath.Join(directory, "base.json")
	raw, _ := json.Marshal(model)
	if err := os.WriteFile(base, raw, 0600); err != nil {
		t.Fatal(err)
	}
	exp, err := planapi.ExpandDockerReplicas(ids, model, options)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := planapi.BuildHTTPPlan(ids, exp.Model, planapi.EnvoyOptions{ReplicaSources: exp.ReplicaSources, Installation: options.Installation, Epoch: options.Epoch, OutputDirectory: options.OutputDirectory, GatewayService: "gateway", GatewayHost: "gateway", ListenerPort: 8444})
	if err != nil {
		t.Fatal(err)
	}
	override, err := planapi.MergeReplicaOverride(plan, exp, options.OutputDirectory)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(directory, "override.yaml")
	if err := os.WriteFile(target, override, 0600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command("docker", "compose", "-p", "project", "-f", base, "-f", target, "config", "--format", "json").CombinedOutput()
	if err != nil {
		t.Fatalf("active Compose project retains a disabled business dependency: %s %v", output, err)
	}
	if evidence := os.Getenv("IOC_ENVOY_CONTAINMENT_EVIDENCE_DIR"); evidence != "" {
		if err := os.MkdirAll(evidence, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(evidence, "docker-compose-trusted-ingress-normalized-fixture.json"), output, 0644); err != nil {
			t.Fatal(err)
		}
	}
	var final planapi.ComposeModel
	if err := json.Unmarshal(output, &final); err != nil {
		t.Fatal(err)
	}
	if _, business := final.Services["ui"].DependsOn["caller"]; business {
		t.Fatal("trusted ingress still waits on disabled original application")
	}
	if _, business := plan.Workloads["ui"]; business {
		t.Fatal("trusted ingress acquired business ownership")
	}
	if _, credentials := plan.SourceSANs["ui"]; credentials {
		t.Fatal("trusted ingress acquired application credentials")
	}
}
