// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	planapi "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
)

func TestDockerReplicaExpansionKeepsCanonicalIdentitiesAndUniquePhysicalSources(t *testing.T) {
	plan, _ := buildReplicaFixture(t)
	if len(plan.Workloads) != 5 || len(plan.SourceSANs) != 2 || len(plan.Routes) != 4 || len(plan.Replicas.Startup) != 6 {
		t.Fatalf("desired counts workload=%d SAN=%d routes=%d startup=%d", len(plan.Workloads), len(plan.SourceSANs), len(plan.Routes), len(plan.Replicas.Startup))
	}
	sans := map[string]bool{}
	for _, san := range plan.SourceSANs {
		if sans[san] {
			t.Fatal("replicas reused a source SAN")
		}
		sans[san] = true
	}
	for _, route := range plan.Routes {
		if route.MASID != "declared-mas" || route.SourceAgentID != "declared-agent" || route.DestinationAgentID != "declared-tools" || route.Upstream.Host != "tools" {
			t.Fatal("replica expansion changed canonical identity or logical destination")
		}
	}
	for _, slot := range plan.Replicas.Slots["tools"] {
		service := plan.Replicas.Model.Services[slot.Service]
		if !slices.Contains(service.Networks["default"].Aliases, "tools") {
			t.Fatal("destination replicas lost their original local DNS alias")
		}
	}
	if !strings.Contains(string(plan.ComposeOverride), "!override") {
		t.Fatal("Compose replace semantics were lost")
	}
}

func TestDockerReplicaExpansionRejectsMissingRealImageMetadataAndImplicitBootstrap(t *testing.T) {
	ids, model, options := replicaModelFixture(t)
	missing := model.Services["caller"]
	missing.ImageID = ""
	model.Services["caller"] = missing
	if _, err := planapi.ExpandDockerReplicas(ids, model, options); err == nil {
		t.Fatal("missing actual image identity was accepted")
	}
	_, model, options = replicaModelFixture(t)
	options.Bootstrap = ""
	if _, err := planapi.ExpandDockerReplicas(ids, model, options); err == nil {
		t.Fatal("implicit shell integration was accepted")
	}
}

func TestDockerReplicaOverrideIsAcceptedAsYAMLInExistingJSONArtifact(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("Docker CLI is required for read-only Compose rendering")
	}
	ids, base, options := replicaModelFixture(t)
	caller := base.Services["caller"]
	caller.Ports = []json.RawMessage{json.RawMessage(`{"target":8000,"published":"18000","host_ip":"127.0.0.1","protocol":"tcp"}`)}
	caller.Environment["PRIVATE_APPLICATION_VALUE"] = "unit-private-value"
	caller.Platform = "linux/arm64"
	caller.CapDrop = []string{"ALL"}
	caller.SecurityOpt = []string{"no-new-privileges:true"}
	caller.Tmpfs = []string{"/owner-tmp:rw,noexec,size=1024"}
	caller.Volumes = []planapi.VolumeMount{{Type: "bind", Source: "./native-owner", Target: "/owner", ReadOnly: true}}
	caller.Healthcheck = &planapi.ComposeHealthcheck{Test: []string{"CMD", "/bin/true"}}
	base.Services["caller"] = caller
	directory := t.TempDir()
	source := filepath.Join(directory, "base.json")
	raw, _ := json.Marshal(base)
	if err := os.WriteFile(source, raw, 0600); err != nil {
		t.Fatal(err)
	}
	pathsOnly := false
	render := func(paths ...string) []byte {
		args := []string{"compose", "--env-file", "/dev/null", "-p", "project", "--profile", "*"}
		for _, path := range paths {
			args = append(args, "-f", path)
		}
		args = append(args, "config", "--format", "json")
		if pathsOnly {
			args = append(args, "--no-env-resolution")
		}
		result := exec.Command("docker", args...)
		output, err := result.CombinedOutput()
		if err != nil {
			t.Fatalf("read-only Compose rejected actual generated input: %v %s", err, output)
		}
		return output
	}
	if err := os.Mkdir(filepath.Join(directory, "subdir"), 0700); err != nil {
		t.Fatal(err)
	}
	overlay := filepath.Join(directory, "subdir", "overlay.yaml")
	if err := os.WriteFile(filepath.Join(directory, "private-labels.env"), []byte("native.owner=owner-label-value\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "private.env"), []byte("ENV_FILE_SECRET=owner-env-file-secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(overlay, []byte("services:\n  caller:\n    env_file: [private.env]\n    label_file: [private-labels.env]\n    environment: {ROLE: owner-role}\n    platform: linux/amd64\n    healthcheck:\n      test: [CMD, /bin/false]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	options.ComposeFiles = []string{source, overlay}
	var normalized planapi.ComposeModel
	if err := json.Unmarshal(render(source, overlay), &normalized); err != nil {
		t.Fatal(err)
	}
	pathsOnly = true
	var references planapi.ComposeModel
	if err := json.Unmarshal(render(source, overlay), &references); err != nil {
		t.Fatal(err)
	}
	pathsOnly = false
	// Supply image-inspect metadata and path-only native observation as platform boundaries.
	for name, service := range normalized.Services {
		service.ImageID = base.Services[name].ImageID
		service.NativePathsResolved = true
		service.EnvFiles = references.Services[name].EnvFiles
		service.LabelFiles = references.Services[name].LabelFiles
		service.NativeVolumes = references.Services[name].NativeVolumes
		normalized.Services[name] = service
	}
	expansion, err := planapi.ExpandDockerReplicas(ids, normalized, options)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := planapi.BuildHTTPPlan(ids, expansion.Model, planapi.EnvoyOptions{ReplicaSources: expansion.ReplicaSources, Installation: options.Installation, Epoch: options.Epoch, OutputDirectory: options.OutputDirectory, GatewayService: "gateway", GatewayHost: "gateway", ListenerPort: 8444})
	if err != nil {
		t.Fatal(err)
	}
	override, err := planapi.MergeReplicaOverride(plan, expansion, options.OutputDirectory)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(override), "unit-private-value") || strings.Contains(string(override), "owner-env-file-secret") || strings.Contains(string(override), "owner-label-value") {
		t.Fatal("replica artifact copied unrelated application environment")
	}
	path := filepath.Join(directory, "compose.override.json")
	if err := os.WriteFile(path, override, 0600); err != nil {
		t.Fatal(err)
	}
	paths := []string{source, overlay}
	for _, name := range expansion.ComposeFiles {
		raw := expansion.Files[name]
		if strings.Contains(string(raw), "unit-private-value") || strings.Contains(string(raw), "owner-env-file-secret") || strings.Contains(string(raw), "owner-role") {
			t.Fatal("inheritance artifact copied owner values")
		}
		file := filepath.Join(directory, name)
		if err := os.WriteFile(file, raw, 0600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, file)
	}
	paths = append(paths, path)
	var actual planapi.ComposeModel
	rendered := render(paths...)
	if !strings.Contains(string(rendered), "owner-label-value") {
		t.Fatal("native label file reference was lost")
	}
	if err := json.Unmarshal(rendered, &actual); err != nil {
		t.Fatal(err)
	}
	for original, slots := range expansion.Slots {
		if actual.Services[original].Scale == nil || *actual.Services[original].Scale != 0 {
			t.Fatal("original scaled workload can still start")
		}
		for _, slot := range slots {
			service := actual.Services[slot.Service]
			if original == "caller" && (service.Environment["PRIVATE_APPLICATION_VALUE"] != "unit-private-value" || service.Environment["ROLE"] != "owner-role" || service.Environment["ENV_FILE_SECRET"] != "owner-env-file-secret" || service.Platform != "linux/amd64" || service.Healthcheck == nil || !slices.Equal(service.Healthcheck.Test, []string{"CMD", "/bin/false"})) {
				t.Fatalf("replica lost native environment, platform or healthcheck: private=%t role=%t envfile=%t platform=%q health=%+v", service.Environment["PRIVATE_APPLICATION_VALUE"] == "unit-private-value", service.Environment["ROLE"] == "owner-role", service.Environment["ENV_FILE_SECRET"] == "owner-env-file-secret", service.Platform, service.Healthcheck)
			}
			if original == "caller" && (!slices.Equal(service.CapDrop, caller.CapDrop) || !slices.Equal(service.SecurityOpt, caller.SecurityOpt) || !slices.Contains(service.Tmpfs, caller.Tmpfs[0]) || !slices.Contains(service.Volumes, normalized.Services[original].Volumes[0])) {
				t.Fatal("replica lost native security or mount constraints")
			}
			if service.Scale == nil || *service.Scale != 1 || !slices.Equal(service.Entrypoint, []string{"/bin/sh", "/ioc-startup/start.sh"}) || len(service.Command) != 0 {
				t.Fatal("normalized slot does not use exactly one fenced process")
			}
			if slot.Index > 0 && len(service.Ports) > 0 {
				t.Fatal("replica inherited a conflicting fixed host port")
			}
		}
	}
}

func TestDockerSHADiReplicasGeneratePrivatePairsAndOneCanonicalTransportRoute(t *testing.T) {
	ids, model, options := replicaModelFixture(t)
	caller := model.Services["caller"]
	caller.Environment["SHADI_MCP_HOST_SERVICE"] = "caller-native"
	caller.Environment["SHADI_MCP_TOOLS"] = `["calculate"]`
	caller.Volumes = []planapi.VolumeMount{{Type: "volume", Source: "caller-ipc", Target: "/run/mcp"}}
	model.Services["caller"] = caller
	tools := model.Services["tools"]
	tools.Environment["SHADI_MCP_HOST_SERVICE"] = "tools-native"
	model.Services["tools"] = tools
	host := func(role string) planapi.ComposeService {
		return planapi.ComposeService{Image: "native:selected", ImageID: "sha256:" + strings.Repeat("b", 64), Entrypoint: []string{"/usr/local/bin/ioc-slim-mcp-host"}, Environment: map[string]string{"MCP_ROLE": role}}
	}
	client := host("client")
	client.Volumes = []planapi.VolumeMount{{Type: "volume", Source: "caller-ipc", Target: "/run/host"}}
	model.Services["caller-native"] = client
	model.Services["tools-native"] = host("server")
	gateway := model.Services["gateway"]
	gateway.Entrypoint = []string{"/ioc-shadi-verifier"}
	model.Services["gateway"] = gateway
	expansion, err := planapi.ExpandDockerReplicas(ids, model, options)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := planapi.BuildSHADiPlan(ids, expansion.Model, planapi.SHADiOptions{ReplicaSources: expansion.ReplicaSources, ReplicaHosts: expansion.HostSources, Installation: options.Installation, Epoch: options.Epoch, OutputDirectory: options.OutputDirectory, VerifierService: "gateway", VerifierHost: "gateway", ListenerPort: 8443})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Workloads) != 10 || len(plan.SHADi.Hosts) != 5 || len(plan.SHADi.Routes) != 1 || plan.SHADi.Routes[0].Protocol != "mcp" {
		t.Fatalf("replica group topology differs: apps/hosts=%d physicalhosts=%d routes=%d", len(plan.Workloads), len(plan.SHADi.Hosts), len(plan.SHADi.Routes))
	}
	private := map[string]bool{}
	for index, slot := range expansion.Slots["caller"] {
		app := expansion.Model.Services[slot.Service]
		hostSlot := expansion.Slots["caller-native"][index]
		sidecar := expansion.Model.Services[hostSlot.Service]
		if len(app.Volumes) != 1 || app.Volumes[0].Source != sidecar.Volumes[0].Source || private[app.Volumes[0].Source] {
			t.Fatal("trusted host socket volume is shared across replica instances")
		}
		private[app.Volumes[0].Source] = true
	}
	sans := map[string]bool{}
	for _, h := range plan.SHADi.Hosts {
		if h.LogicalService == "" || sans[h.Identity.CertificateURI] {
			t.Fatal("physical hosts lost their logical group or unique certificate binding")
		}
		sans[h.Identity.CertificateURI] = true
		if h.Role == "server" && !strings.Contains(h.Executor, h.Workload) {
			t.Fatal("replica receiver does not execute its own physical backend")
		}
	}
}

func TestDockerReplicaExpansionRejectsSharedExternalNamespaceAndFixedAddresses(t *testing.T) {
	for _, mode := range []string{"namespace", "fixed-address"} {
		t.Run(mode, func(t *testing.T) {
			ids, model, options := replicaModelFixture(t)
			caller := model.Services["caller"]
			if mode == "namespace" {
				caller.NetworkMode = "service:external-anchor"
			} else {
				caller.Networks = map[string]planapi.ComposeNetwork{"default": {IPv4Address: "192.0.2.10"}}
			}
			model.Services["caller"] = caller
			if _, err := planapi.ExpandDockerReplicas(ids, model, options); err == nil {
				t.Fatal("ambiguous physical replica placement was accepted")
			}
		})
	}
}

func TestEnvoyAdapterHealthcheckIsGeneratedWithoutManualRecipe(t *testing.T) {
	plan, _ := buildReplicaFixture(t)
	if !strings.Contains(string(plan.ComposeOverride), "healthcheck:") || !strings.Contains(string(plan.ComposeOverride), "validate") {
		t.Fatal("generated Envoy lacks its native configuration readiness probe")
	}
}

func TestDockerReplicaStartupRejectsOwnerMountsOverItsProofSources(t *testing.T) {
	for _, target := range []string{"/ioc-startup", "/ioc-startup/process", "/ioc-startup/process/nonce", "/proc", "/proc/sys/kernel/random/uuid", "/proc/1/ns/pid", "/etc/ioc/startup"} {
		for _, kind := range []string{"bind", "volume", "tmpfs"} {
			t.Run(kind+target, func(t *testing.T) {
				ids, model, opts := replicaModelFixture(t)
				caller := model.Services["caller"]
				if kind == "tmpfs" {
					raw, _ := json.Marshal(map[string]any{"tmpfs": []string{target + ":mode=1777"}})
					if err := json.Unmarshal(raw, &caller); err != nil {
						t.Fatal(err)
					}
				} else {
					caller.Volumes = append(caller.Volumes, planapi.VolumeMount{Type: kind, Source: "owner-mounted", Target: target})
				}
				model.Services["caller"] = caller
				if _, err := planapi.ExpandDockerReplicas(ids, model, opts); err == nil {
					t.Fatal("owner mount can replace protected startup identity source")
				}
			})
		}
	}
}

func TestDockerReplicaInheritanceRejectsUnresolvedAndIncludedNativeSources(t *testing.T) {
	for _, document := range []string{"services: {unrelated: {image: alpine}}", "include: [native.yaml]\nservices: {caller: {environment: {ROLE: caller}}}"} {
		ids, model, options := replicaModelFixture(t)
		source := filepath.Join(t.TempDir(), "compose.yaml")
		if err := os.WriteFile(source, []byte(document), 0600); err != nil {
			t.Fatal(err)
		}
		options.ComposeFiles = []string{source}
		if _, err := planapi.ExpandDockerReplicas(ids, model, options); err == nil {
			t.Fatal("incomplete native inheritance was accepted")
		}
	}
}
