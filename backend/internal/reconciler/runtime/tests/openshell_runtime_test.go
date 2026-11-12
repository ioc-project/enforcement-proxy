// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	openshellmiddleware "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/configuration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker"
	native "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker/openshell"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/artifactfs"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/pki"
	materializer "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/material"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
	dockerruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/runtime"
)

func openShellFixture(t *testing.T) (declaration.IdentityConfig, planmodel.ComposeModel, planmodel.EnvoyOptions, planmodel.OpenShellOptions) {
	t.Helper()
	ids, model, opts := httpFixture(t)
	for name, service := range model.Services {
		service.Image, service.ImageID = "fixture:local", "sha256:"+strings.Repeat("a", 64)
		service.NetworkMode = ""
		service.Entrypoint = []string{"/usr/local/bin/python3"}
		service.Command = []string{"app.py"}
		service.Healthcheck = &planmodel.ComposeHealthcheck{Test: []string{"CMD", "/bin/sh", "-c", "exit 0"}}
		model.Services[name] = service
	}
	model.Services[planmodel.OpenShellClient] = model.Services["gateway"]
	policy := planmodel.OpenShellOptions{Gateway: "test", Endpoint: "https://host.docker.internal:18820", GatewayID: "gateway-actual", Audience: "urn:ioc:openshell:mediation", Middleware: "ioc-mediation", ConfigDirectory: "/trust/cli", PublicKeyFile: "/trust/gateway-public.pem", TLSDirectory: "/trust/middleware"}
	return ids, model, opts, policy
}

// Pinned get serializes names derived from map keys and omits empty config.
func openShellCanonicalPolicyFixture(t *testing.T, raw []byte) []byte {
	t.Helper()
	var policy map[string]any
	if err := json.Unmarshal(raw, &policy); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"network_policies", "network_middlewares"} {
		entries, _ := policy[field].(map[string]any)
		for key, value := range entries {
			entry := value.(map[string]any)
			if entry["name"] == nil || entry["name"] == "" {
				entry["name"] = key
			}
			if config, ok := entry["config"].(map[string]any); ok && len(config) == 0 {
				delete(entry, "config")
			}
		}
	}
	canonical, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	return canonical
}

func TestOpenShellApplierUsesActualUUIDAndNoUnconfinedOriginal(t *testing.T) {
	ids, model, opts, policy := openShellFixture(t)
	worker := model.Services["worker"]
	worker.DependsOn = map[string]planmodel.ComposeDependency{"coordinator": {Condition: "service_healthy"}}
	model.Services["worker"] = worker
	model.Services["coordinator"].Environment["PRIVATE_APP_TOKEN"] = "never-persist-this"
	model.Services["coordinator"].Environment["PATH"] = "/app/bin"
	model.Services["coordinator"].Environment["XDG_CONFIG_HOME"] = "/app/config"
	model.Services["coordinator"].Environment["OPENSHELL_GATEWAY_INSECURE"] = "true"
	model.Services["coordinator"].Environment["COMPOSE_PORT"] = "8081"
	model.Services["coordinator"].Healthcheck.Test = []string{"CMD", "/bin/sh", "-c", `test "$IMAGE_PORT" = 8080 && test "$IMAGE_LITERAL" = 'literal$$image=value' && test "$COMPOSE_PORT" = 8081`}
	plan, err := planmodel.BuildOpenShellPlan(ids, model, opts, policy)
	if err != nil {
		t.Fatal(err)
	}
	material, err := materializer.MaterializeOpenShellPlan(plan, opts)
	if err != nil {
		t.Fatal(err)
	}
	d := &dockerruntime.DockerRuntime{Setup: configuration.DockerSetup{Adapter: "openshell", Installation: opts.Installation, Project: model.Name, ProjectDirectory: t.TempDir(), Files: []string{"/compose.yaml"}, OutputDirectory: opts.OutputDirectory, GatewayService: opts.GatewayService, OpenShell: &policy}}
	clientID := strings.Repeat("b", 64)
	originalID := strings.Repeat("c", 64)
	created := map[string]native.Status{}
	physicalContainers := map[string]string{}
	clientRunning := false
	clientStarts := 0
	createdCount := 0
	stoppedUnrelated := false
	removed := false
	seenCreate := false
	probed := map[string]bool{}
	probeEnvironments := map[string][]string{}
	d.Executor = func(_ context.Context, cmd docker.Command) ([]byte, error) {
		a := cmd.Args
		joined := strings.Join(a, " ")
		encode := func(v any) ([]byte, error) { raw, err := json.Marshal(v); return raw, err }
		if a[0] == "info" {
			return []byte("Linux"), nil
		}
		if a[0] == "image" && slices.Contains(a, "{{json .Config.Env}}") {
			if a[len(a)-1] != model.Services["worker"].ImageID {
				t.Fatal("image environment not read from pinned image")
			}
			return encode([]string{"IMAGE_PORT=8080", "IMAGE_LITERAL=literal$$image=value", "COMPOSE_PORT=9090", "IMAGE_PRIVATE=never-persist-image-secret"})
		}
		if a[0] == "compose" {
			if slices.Contains(a, "config") {
				return encode(model)
			}
			if slices.Contains(a, "ps") {
				return []byte(clientID), nil
			}
			if slices.Contains(a, "up") && a[len(a)-1] == planmodel.OpenShellClient {
				clientStarts++
				if clientStarts > 1 {
					clientID = strings.Repeat("e", 64)
				}
				clientRunning = true
			}
			return nil, nil
		}
		if len(a) > 1 && a[0] == "container" && a[1] == "ls" {
			if slices.Contains(a, "id="+clientID) {
				return []byte(clientID), nil
			}
			for _, arg := range a {
				if strings.HasPrefix(arg, "label=openshell.ai/sandbox-id=") {
					uuid := strings.TrimPrefix(arg, "label=openshell.ai/sandbox-id=")
					id := artifactfs.Digest([]byte(uuid))
					physicalContainers[id] = uuid
					return []byte(id), nil
				}
			}
			if slices.Contains(a, "{{.ID}}") {
				if strings.Contains(joined, "service=worker") && !removed {
					return []byte(originalID), nil
				}
				return nil, nil
			}
			if removed {
				var rows []string
				for _, item := range []struct{ id, service string }{{clientID, planmodel.OpenShellClient}, {strings.Repeat("f", 64), d.Setup.GatewayService}, {strings.Repeat("9", 64), "unrelated-service"}} {
					row, _ := json.Marshal(map[string]string{"id": item.id, "service": item.service, "working_dir": d.Setup.ProjectDirectory, "oneoff": "false"})
					rows = append(rows, string(row))
				}
				return []byte(strings.Join(rows, "\n")), nil
			}
			return encode(map[string]any{"id": originalID, "service": "worker", "working_dir": d.Setup.ProjectDirectory, "oneoff": "false"})
		}
		if len(a) > 1 && a[0] == "container" && a[1] == "rm" {
			removed = true
			return nil, nil
		}
		if len(a) > 1 && a[0] == "container" && a[1] == "stop" {
			if slices.Contains(a, clientID) {
				clientRunning = false
			}
			if slices.Contains(a, strings.Repeat("9", 64)) {
				stoppedUnrelated = true
			}
			return nil, nil
		}
		if len(a) > 1 && a[0] == "container" && a[1] == "inspect" {
			id := a[len(a)-1]
			if id == originalID {
				return encode(map[string]any{"project": d.Setup.Project, "service": "worker", "directory": d.Setup.ProjectDirectory, "oneoff": "false", "running": false})
			}
			if uuid, ok := physicalContainers[id]; ok {
				return encode(map[string]any{"id": id, "image": model.Services["worker"].ImageID, "running": true, "network": "none", "privileged": false, "pid": "", "sandbox": uuid, "started": "2026-11-03T00:00:00Z", "restarts": 0, "mounts": []any{}})
			}
			return encode(map[string]any{"id": clientID, "project": d.Setup.Project, "service": planmodel.OpenShellClient, "directory": d.Setup.ProjectDirectory, "running": clientRunning, "ip": "172.17.0.20"})
		}
		if a[0] == "exec" && slices.Contains(a, "--version") {
			return []byte("openshell 0.1.6\n"), nil
		}
		if a[0] == "exec" && strings.Contains(joined, "sandbox create") {
			if !removed {
				t.Fatal("created sandbox before removing unconfined original")
			}
			seenCreate = true
			envPath := a[slices.Index(a, "--env-file")+1]
			envRaw, err := os.ReadFile(envPath)
			if err != nil {
				t.Fatal(err)
			}
			aliases := map[string]string{}
			for _, line := range strings.Split(strings.TrimSpace(string(envRaw)), "\n") {
				if !strings.HasPrefix(line, "IOC_OPENSHELL_APP_ENV_") {
					t.Fatal("application variable entered CLI environment", line)
				}
				key, value, _ := strings.Cut(line, "=")
				aliases[key] = value
			}
			name := a[slices.Index(a, "--name")+1]
			probeEnvironments[name] = nil
			for i, arg := range a {
				if arg == "--env-from" {
					key, alias, ok := strings.Cut(a[i+1], "=")
					if !ok || !strings.HasPrefix(alias, "IOC_OPENSHELL_APP_ENV_") {
						t.Fatal("sandbox binding lost CLI isolation")
					}
					probeEnvironments[name] = append(probeEnvironments[name], key+"="+aliases[alias])
				}
			}
			var service string
			for _, w := range plan.OpenShell.Sandboxes {
				if w.Name == name {
					service = w.Service
				}
			}
			createdCount++
			status := native.Status{ID: fmt.Sprintf("11111111-2222-4333-8444-%012d", createdCount), Name: name, Workspace: "default", Labels: map[string]string{native.OwnerLabel: d.OpenShellClient().Owner(), native.GenerationLabel: plan.Generation, native.ServiceLabel: service}}
			created[name] = status
			return encode(status)
		}
		if a[0] == "exec" && strings.Contains(joined, "sandbox get") {
			name := a[slices.Index(a, "get")+1]
			status := created[name]
			for key, w := range plan.OpenShell.Sandboxes {
				if w.Name == name {
					raw, err := os.ReadFile(filepath.Join(opts.OutputDirectory, "openshell", plan.Generation, key+".json"))
					if err != nil {
						return nil, err
					}
					status.Policy = openShellCanonicalPolicyFixture(t, raw)
				}
			}
			status.PolicySource, status.Admission.State, status.Revision, status.Admission.PolicyVersion = "sandbox", "accepted", 2, 2
			return encode(status)
		}
		if a[0] == "exec" && strings.Contains(joined, "sandbox list") {
			if !clientRunning {
				t.Fatal("retirement used stopped client")
			}
			items := []native.Status{}
			for _, item := range created {
				items = append(items, item)
			}
			return encode(map[string]any{"sandboxes": items, "next_page_token": ""})
		}
		if a[0] == "exec" && strings.Contains(joined, "sandbox delete") {
			delete(created, a[slices.Index(a, "delete")+1])
			return nil, nil
		}
		if a[0] == "exec" && slices.Contains(a, "ioc-release") {
			name := a[slices.Index(a, "sandbox")+2]
			for _, w := range plan.OpenShell.Sandboxes {
				if w.Name != name {
					continue
				}
				for _, other := range plan.OpenShell.Sandboxes {
					if slices.Contains(w.Dependencies, other.Service) && !probed[other.Name] {
						t.Fatal("released dependent before dependency readiness")
					}
				}
			}
			return nil, nil
		}
		if a[0] == "exec" && strings.Contains(joined, "sandbox exec") {
			name := a[slices.Index(a, "sandbox")+2]
			argv := a[slices.Index(a, "--")+1:]
			probe := exec.Command(argv[0], argv[1:]...)
			// Match OpenShell exec: no inherited image/process environment.
			probe.Env = probeEnvironments[name]
			output, err := probe.CombinedOutput()
			if err != nil {
				t.Fatalf("readiness without inherited image ENV failed: %v", err)
			}
			probed[name] = true
			return output, nil
		}
		if a[0] == "exec" {
			return nil, nil
		}
		return nil, errors.New("unexpected fixture command")
	}
	if err := d.ApplyOpenShell(context.Background(), plan, material.OverridePath, nil); err != nil {
		t.Fatal(err)
	}
	if !removed || !seenCreate {
		t.Fatal("missing real sandbox creation/removal path")
	}
	r, err := d.OpenShellClient().ReadReceipt()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(opts.OutputDirectory, "openshell", plan.Generation, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	config, err := openshellmiddleware.ReadConfig(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if config.Activation == nil || config.Activation.Generation != plan.Generation || config.GatewayID != policy.GatewayID || len(config.Sandboxes) != 3 {
		t.Fatal("incomplete actual mapping")
	}
	for _, bound := range config.Sandboxes {
		found := false
		for _, actual := range r.Sandboxes {
			if actual.ID == bound.ID {
				if bound.WorkloadRef != actual.WorkloadRef {
					t.Fatal("middleware mapping lost canonical workload reference")
				}
				if actual.WorkloadRef != "compose:"+model.Name+"/service:"+actual.Service {
					t.Fatal("native UUID lacks explicit workload reference")
				}
				found = true
			}
		}
		if !found || !native.UUID.MatchString(bound.ID) {
			t.Fatal("invented sandbox mapping")
		}
	}
	for _, file := range []string{"plan.json", "compose.override.json", "deny.json"} {
		b, err := os.ReadFile(filepath.Join(opts.OutputDirectory, materializer.OpenShellGenerations, plan.Generation, file))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "never-persist-this") || strings.Contains(string(b), "never-persist-image-secret") {
			t.Fatal("application secret persisted")
		}
	}
	files, _ := filepath.Glob(filepath.Join(opts.OutputDirectory, "openshell", ".environment-*"))
	if len(files) != 0 {
		t.Fatal("temporary application environment retained")
	}
	previous := r
	for range 2 {
		if err := d.Stop(context.Background(), []string{d.Setup.GatewayService}); err != nil {
			t.Fatal("down is not repeatable", err)
		}
	}
	if clientRunning || stoppedUnrelated || len(created) != 0 {
		t.Fatal("retirement left owned resources or stopped unrelated container")
	}
	if _, err := os.Stat(d.OpenShellClient().ReceiptPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("retirement retained receipt", err)
	}
	opts.Epoch = "re-enrolled"
	plan, err = planmodel.BuildOpenShellPlan(ids, model, opts, policy)
	if err != nil {
		t.Fatal(err)
	}
	material, err = materializer.MaterializeOpenShellPlan(plan, opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.ApplyOpenShell(context.Background(), plan, material.OverridePath, nil); err != nil {
		t.Fatal("down/up could not create fresh generation", err)
	}
	replacement, err := d.OpenShellClient().ReadReceipt()
	if err != nil {
		t.Fatal(err)
	}
	if !clientRunning || replacement.SandboxesRetired || replacement.Generation == previous.Generation || replacement.ClientID == previous.ClientID || len(replacement.Sandboxes) != len(previous.Sandboxes) {
		t.Fatal("down/up reused retired physical receipt")
	}
	for key, bound := range replacement.Sandboxes {
		if bound.ID == previous.Sandboxes[key].ID {
			t.Fatal("down/up reused sandbox UUID")
		}
	}
}

func TestOpenShellPinnedInventorySelectorAndPagination(t *testing.T) {
	_, _, opts, policy := openShellFixture(t)
	d := &dockerruntime.DockerRuntime{Setup: configuration.DockerSetup{Installation: opts.Installation, Project: "sample", OutputDirectory: opts.OutputDirectory}}
	r := native.Receipt{ClientID: strings.Repeat("b", 64), Gateway: policy}
	pages := 0
	d.Executor = func(_ context.Context, cmd docker.Command) ([]byte, error) {
		a := cmd.Args
		if !slices.Contains(a, "--selector") || !slices.Contains(a, "--page-size") || !slices.Contains(a, "--page-token") || slices.Contains(a, "--label-selector") {
			t.Fatal("unpinned inventory flags", a)
		}
		if a[slices.Index(a, "--selector")+1] != native.OwnerLabel+"="+d.OpenShellClient().Owner() {
			t.Fatal("unscoped gateway inventory")
		}
		pages++
		if pages == 1 {
			return []byte(`{"sandboxes":[],"next_page_token":"next"}`), nil
		}
		if a[slices.Index(a, "--page-token")+1] != "next" {
			t.Fatal("pagination lost")
		}
		return []byte(`{"sandboxes":[],"next_page_token":""}`), nil
	}
	items, err := d.OpenShellClient().Inventory(context.Background(), r)
	if err != nil || len(items) != 0 || pages != 2 {
		t.Fatal("incomplete inventory", err)
	}
}

func TestOpenShellPhysicalProofRejectsUnconfinedNetworkAndKeyMounts(t *testing.T) {
	_, model, opts, policy := openShellFixture(t)
	uuid := "11111111-2222-4333-8444-555555555555"
	id := strings.Repeat("d", 64)
	image := model.Services["worker"].ImageID
	d := &dockerruntime.DockerRuntime{Setup: configuration.DockerSetup{OutputDirectory: opts.OutputDirectory, OpenShell: &policy}}
	for _, invalid := range []string{"", "network", "pid", "privileged", "control", "keys", "socket"} {
		d.Executor = func(_ context.Context, cmd docker.Command) ([]byte, error) {
			if cmd.Args[0] == "info" {
				return []byte("Docker Desktop"), nil
			}
			if cmd.Args[1] == "ls" {
				return []byte(id), nil
			}
			value := map[string]any{"id": id, "image": image, "running": true, "network": "none", "pid": "", "privileged": false, "sandbox": uuid, "started": "2026-11-03T00:00:00Z", "restarts": 0, "mounts": []any{}}
			switch invalid {
			case "network":
				value["network"] = "bridge"
			case "pid":
				value["pid"] = "host"
			case "privileged":
				value["privileged"] = true
			case "control":
				value["mounts"] = []any{map[string]any{"type": "bind", "source": opts.OutputDirectory, "target": "/control", "rw": false}}
			case "keys":
				value["mounts"] = []any{map[string]any{"type": "bind", "source": "/host_mnt" + policy.ConfigDirectory, "target": "/keys", "rw": false}}
			case "socket":
				value["mounts"] = []any{map[string]any{"type": "bind", "source": "/var/run/docker.sock", "target": "/var/run/docker.sock", "rw": true}}
			}
			return json.Marshal(value)
		}
		proof, err := d.VerifyOpenShellContainer(context.Background(), uuid, image)
		if invalid == "" {
			if err != nil || proof == "" {
				t.Fatal("valid sandbox rejected", err)
			}
		} else if err == nil {
			t.Fatalf("unsafe sandbox accepted: %s", invalid)
		}
	}
}

// Opt-in: exercises the real packaged CLI container, not a live gateway or MAS.
func TestOpenShellClientRecoveryDocker(t *testing.T) {
	image := os.Getenv("IOC_TEST_OPENSHELL_CLIENT_IMAGE")
	if image == "" {
		t.Skip("set IOC_TEST_OPENSHELL_CLIENT_IMAGE to a cached operator image")
	}
	d, _ := openShellRetirementFixture(t)
	d.Executor = nil
	d.Setup.Project = "ioc-client-recovery-" + contract.ShortHash(d.Setup.OutputDirectory)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	docker := func(args ...string) []byte {
		t.Helper()
		raw, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("Docker fixture %v: %v\n%s", args, err, raw)
		}
		return raw
	}
	imageID := strings.TrimSpace(string(docker("image", "inspect", "--format", "{{.Id}}", image)))
	if !contract.ImageID(imageID) {
		t.Fatal("not a pinned image ID")
	}
	r, err := d.OpenShellClient().ReadReceipt()
	if err != nil {
		t.Fatal(err)
	}
	plan := planmodel.OpenShellPlan{Options: r.Gateway, ClientImage: imageID}
	if err := artifactfs.AtomicJSON(filepath.Join(d.Setup.OutputDirectory, materializer.OpenShellGenerations, r.Generation, "plan.json"), plan, 0600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(d.Setup.OutputDirectory, "openshell", "recovery.compose.json")
	t.Cleanup(func() {
		if _, err := os.Stat(file); err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if raw, err := exec.CommandContext(ctx, "docker", "compose", "--project-name", d.Setup.Project, "--project-directory", d.Setup.ProjectDirectory, "-f", file, "down", "--timeout", "1").CombinedOutput(); err != nil {
			t.Errorf("fixture cleanup: %v\n%s", err, raw)
		}
	})
	if err := d.OpenShellClient().Recover(ctx, &r); err != nil {
		t.Fatal("create recovery client", err)
	}
	first := r.ClientID
	// Simulate a crash after Compose creation but before receipt acknowledgement.
	r.ClientID = strings.Repeat("b", 64)
	if err := d.OpenShellClient().Recover(ctx, &r); err != nil || r.ClientID != first {
		t.Fatal("adopt recovery client", err)
	}
	docker("container", "stop", "--time", "1", r.ClientID)
	if err := d.OpenShellClient().Recover(ctx, &r); err != nil || r.ClientID != first {
		t.Fatal("restart recovery client", err)
	}
	docker("container", "rm", "--force", r.ClientID)
	if err := d.OpenShellClient().Recover(ctx, &r); err != nil || r.ClientID == first {
		t.Fatal("recreate deleted client", err)
	}
	persisted, err := d.OpenShellClient().ReadReceipt()
	if err != nil || persisted.ClientID != r.ClientID || persisted.SandboxesRetired || len(persisted.Sandboxes) != 1 {
		t.Fatal("recovery lost receipt authority", err)
	}
	var ports map[string]any
	if err := json.Unmarshal(docker("container", "inspect", "--format", "{{json .HostConfig.PortBindings}}", r.ClientID), &ports); err != nil || len(ports) != 0 {
		t.Fatal("recovery exposed ingress", err)
	}
}

func TestOpenShellModelDecodesOnlyComposeBeforeImageInheritance(t *testing.T) {
	ids, model, opts, _ := openShellFixture(t)
	worker := model.Services["worker"]
	worker.Entrypoint, worker.Command, worker.Healthcheck = nil, nil, nil
	worker.Environment["SECRET"] = "literal$$value$$$$end"
	model.Services["worker"] = worker
	coordinator := model.Services["coordinator"]
	coordinator.Command = []string{`echo $${PORT}`}
	coordinator.Healthcheck.Test = []string{"CMD-SHELL", `test "$${PORT}" = 8080`}
	model.Services["coordinator"] = coordinator
	raw, err := json.Marshal(model)
	if err != nil {
		t.Fatal(err)
	}
	for _, adapter := range []string{"openshell", "envoy", "shadi"} {
		t.Run(adapter, func(t *testing.T) {
			runtime := dockerruntime.DockerRuntime{Setup: configuration.DockerSetup{Adapter: adapter, Project: model.Name, ProjectDirectory: t.TempDir(), Files: []string{"compose.yaml"}, GatewayService: opts.GatewayService}}
			runtime.Executor = func(_ context.Context, command docker.Command) ([]byte, error) {
				if command.Args[0] == "compose" {
					return raw, nil
				}
				if strings.Contains(strings.Join(command.Args, " "), ".Config.Healthcheck.Test") {
					return json.Marshal([]string{"CMD-SHELL", `test "$$" -gt 0`})
				}
				if slices.Contains(command.Args, "{{json .Config.Shell}}") {
					return []byte("null"), nil
				}
				return json.Marshal(map[string]any{"id": "sha256:" + strings.Repeat("a", 64), "os": "linux", "architecture": "arm64", "healthcheck": true,
					"entrypoint": []string{"/bin/sh", "-c", `echo $$`}, "command": []string{`literal$$image`}})
			}
			actual, _, err := runtime.Model(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if adapter != "openshell" {
				if actual.Services["coordinator"].Command[0] != `echo $${PORT}` || actual.Services["coordinator"].Healthcheck.Test[1] != `test "$${PORT}" = 8080` {
					t.Fatal("native decoding changed another Compose adapter")
				}
				return
			}
			if actual.Services["worker"].Environment["SECRET"] != "literal$value$$end" {
				t.Fatal("application environment kept Compose serialization escapes")
			}
			actual, err = runtime.ResolveOpenShellMetadata(context.Background(), ids, actual)
			if err != nil {
				t.Fatal(err)
			}
			worker := actual.Services["worker"]
			if worker.Entrypoint[2] != `echo $$` || !slices.Equal(worker.Command, []string{`literal$$image`}) || !slices.Equal(worker.Healthcheck.Test, []string{"CMD", "/bin/sh", "-c", `test "$$" -gt 0`}) {
				t.Fatal("image-derived values were incorrectly unescaped")
			}
			coordinator := actual.Services["coordinator"]
			if coordinator.Command[0] != `echo ${PORT}` || !slices.Equal(coordinator.Healthcheck.Test, []string{"CMD", "/bin/sh", "-c", `test "${PORT}" = 8080`}) {
				t.Fatal("explicit Compose commands were not decoded")
			}
		})
	}
}

func TestOpenShellMiddlewareDesktopMountsKeepExactReadOnlyBindings(t *testing.T) {
	for _, test := range []string{"desktop", "linux", "writable", "wrong-source", "unknown-daemon"} {
		t.Run(test, func(t *testing.T) {
			_, _, opts, policy := openShellFixture(t)
			d := &dockerruntime.DockerRuntime{Setup: configuration.DockerSetup{Adapter: "openshell", Project: "sample", ProjectDirectory: "/app", Files: []string{"/app/compose.yaml"}, OutputDirectory: opts.OutputDirectory, GatewayService: "middleware"}}
			plan := planmodel.HTTPPlan{Generation: "generation", OpenShell: &planmodel.OpenShellPlan{Options: policy, MiddlewareImage: "sha256:" + strings.Repeat("a", 64)}}
			mounts := []map[string]any{}
			for target, source := range map[string]string{
				"/run/openshell":                          filepath.Join(opts.OutputDirectory, "openshell", plan.Generation),
				"/etc/ioc/control":                        filepath.Join(opts.OutputDirectory, "control"),
				"/run/openshell-trust/gateway-public.pem": policy.PublicKeyFile,
				"/run/openshell-tls":                      policy.TLSDirectory,
			} {
				mounts = append(mounts, map[string]any{"type": "bind", "source": "/host_mnt" + source, "target": target, "rw": false})
			}
			if test == "writable" {
				mounts[0]["rw"] = true
			}
			if test == "wrong-source" {
				mounts[0]["source"] = "/host_mnt/unrelated"
			}
			healthChecked := false
			d.Executor = func(_ context.Context, command docker.Command) ([]byte, error) {
				switch command.Args[0] {
				case "compose":
					return []byte(strings.Repeat("b", 64)), nil
				case "container":
					return json.Marshal(map[string]any{"project": "sample", "service": "middleware", "directory": "/app", "image": plan.OpenShell.MiddlewareImage, "running": true, "mounts": mounts})
				case "info":
					if test == "unknown-daemon" {
						return nil, errors.New("engine unavailable")
					}
					if test == "linux" {
						return []byte("Linux"), nil
					}
					return []byte("Docker Desktop"), nil
				case "exec":
					healthChecked = true
					return nil, nil
				}
				return nil, errors.New("unexpected command")
			}
			err := d.VerifyOpenShellMiddleware(context.Background(), plan)
			if test == "desktop" {
				if err != nil || !healthChecked {
					t.Fatal("qualified Desktop bind paths were rejected", err)
				}
			} else if err == nil || healthChecked {
				t.Fatal("invalid or unverifiable bind paths were accepted", err)
			}
		})
	}
}

func TestOpenShellPhysicalProofCanonicalizesMountOrderNotInstanceChanges(t *testing.T) {
	_, model, opts, policy := openShellFixture(t)
	uuid := "11111111-2222-4333-8444-555555555555"
	id := strings.Repeat("d", 64)
	image := model.Services["worker"].ImageID
	d := &dockerruntime.DockerRuntime{Setup: configuration.DockerSetup{OutputDirectory: opts.OutputDirectory, OpenShell: &policy}}
	observations := 0
	source := "/native/boundary/one"
	d.Executor = func(_ context.Context, command docker.Command) ([]byte, error) {
		if command.Args[0] == "info" {
			return []byte("Linux"), nil
		}
		if command.Args[1] == "ls" {
			return []byte(id), nil
		}
		mounts := []map[string]any{
			{"type": "bind", "source": source, "target": "/.openshell/channel", "rw": false},
			{"type": "bind", "source": "/native/boundary/control", "target": "/.openshell/channel/control", "rw": false},
		}
		observations++
		if observations%2 == 0 {
			mounts[0], mounts[1] = mounts[1], mounts[0]
		}
		return json.Marshal(map[string]any{"id": id, "image": image, "running": true, "network": "none", "pid": "", "privileged": false, "sandbox": uuid, "started": "2026-11-04T00:00:00Z", "restarts": 0, "mounts": mounts})
	}
	first, err := d.VerifyOpenShellContainer(context.Background(), uuid, image)
	if err != nil {
		t.Fatal(err)
	}
	second, err := d.VerifyOpenShellContainer(context.Background(), uuid, image)
	if err != nil || first != second {
		t.Fatal("mount order alone invalidated a qualified instance", err)
	}
	source = "/native/replaced-boundary/one"
	replaced, err := d.VerifyOpenShellContainer(context.Background(), uuid, image)
	if err != nil || replaced == first {
		t.Fatal("real mount-source replacement retained the prior proof", err)
	}
}

func TestOpenShellRecoveryReadsLargeMaterializedPlan(t *testing.T) {
	d, state := openShellRetirementFixture(t)
	ids, model, opts, _ := openShellFixture(t)
	opts.OutputDirectory = d.Setup.OutputDirectory
	caller := model.Services["coordinator"]
	replicas := 64
	caller.Scale = &replicas
	aliases := map[string]string{}
	for i := range 40 {
		aliases[fmt.Sprintf("a%d", i)] = fmt.Sprintf("http://worker:8000/a%d", i)
	}
	raw, err := json.Marshal(aliases)
	if err != nil {
		t.Fatal(err)
	}
	caller.Environment["A2A_HTTP_URLS"] = string(raw)
	model.Services["coordinator"] = caller
	plan, err := planmodel.BuildOpenShellPlan(ids, model, opts, *d.Setup.OpenShell)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := materializer.MaterializeOpenShellPlan(plan, opts); err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(filepath.Join(opts.OutputDirectory, materializer.OpenShellGenerations, plan.Generation, "plan.json"))
	if err != nil || len(raw) <= 1<<20 || len(raw) > materializer.MaxOpenShellPlanBytes {
		t.Fatalf("unexpected replicated plan size %d: %v", len(raw), err)
	}
	t.Logf("recovering controller-generated plan: %d bytes", len(raw))
	if contract.StrictJSON(raw, &planmodel.OpenShellPlan{}) == nil {
		t.Fatal("ordinary configuration limit was widened")
	}
	r, err := d.OpenShellClient().ReadReceipt()
	if err != nil {
		t.Fatal(err)
	}
	r.Generation, state.generation = plan.Generation, plan.Generation
	if err := artifactfs.AtomicJSON(d.OpenShellClient().ReceiptPath(), r, 0600); err != nil {
		t.Fatal(err)
	}
	state.client = "" // The administrative container disappeared.
	if err := d.RetireOpenShell(context.Background()); err != nil {
		t.Fatal("intact published plan could not recover and retire", err)
	}
	recovered, err := d.OpenShellClient().ReadReceipt()
	if err != nil || !recovered.SandboxesRetired || state.creates != 1 || recovered.ClientID != state.client || len(state.native) != 1 || state.native["unrelated-sandbox"].ID == "" {
		t.Fatal("large plan recovery lost retirement ownership", err)
	}
}

func TestOpenShellReadinessPreservesImageShell(t *testing.T) {
	for _, test := range []struct {
		name    string
		shell   []string
		probe   []string
		want    []string
		healthy bool
	}{
		{"default shell", nil, []string{"CMD-SHELL", "false | true"}, []string{"CMD", "/bin/sh", "-c", "false | true"}, true},
		{"empty shell", []string{}, []string{"CMD-SHELL", "exit 0"}, []string{"CMD", "/bin/sh", "-c", "exit 0"}, true},
		{"pipefail denies", []string{"/bin/bash", "-o", "pipefail", "-c"}, []string{"CMD-SHELL", "false | true"}, []string{"CMD", "/bin/bash", "-o", "pipefail", "-c", "false | true"}, false},
		{"pipefail healthy", []string{"/bin/bash", "-o", "pipefail", "-c"}, []string{"CMD-SHELL", "true | true"}, []string{"CMD", "/bin/bash", "-o", "pipefail", "-c", "true | true"}, true},
		{"argument boundaries", []string{"/bin/bash", "-o", "pipefail", "-c"}, []string{"CMD-SHELL", `test "$0" = 'probe argument'`, "probe argument"}, []string{"CMD", "/bin/bash", "-o", "pipefail", "-c", `test "$0" = 'probe argument'`, "probe argument"}, true},
		{"exec bypasses shell", []string{"/nonexistent-shell"}, []string{"CMD", "/bin/sh", "-c", "exit 0"}, []string{"CMD", "/bin/sh", "-c", "exit 0"}, true},
	} {
		for _, inherited := range []bool{false, true} {
			origin := "compose"
			if inherited {
				origin = "image"
			}
			t.Run(test.name+"/"+origin, func(t *testing.T) {
				ids, model, opts, policy := openShellFixture(t)
				worker := model.Services["worker"]
				worker.Healthcheck = &planmodel.ComposeHealthcheck{Test: slices.Clone(test.probe)}
				if inherited {
					worker.Healthcheck = nil
				}
				model.Services["worker"] = worker
				d := &dockerruntime.DockerRuntime{Setup: configuration.DockerSetup{Adapter: "openshell", Project: model.Name, GatewayService: opts.GatewayService}}
				shellReads, executions := 0, 0
				d.Executor = func(ctx context.Context, command docker.Command) ([]byte, error) {
					a := command.Args
					switch {
					case slices.Contains(a, "{{json .Config.Healthcheck.Test}}"):
						return json.Marshal(test.probe)
					case slices.Contains(a, "{{json .Config.Shell}}"):
						shellReads++
						if a[len(a)-1] != worker.ImageID {
							t.Fatal("shell was not resolved from the pinned image")
						}
						return json.Marshal(test.shell)
					case a[0] == "image":
						return json.Marshal(map[string]any{"id": worker.ImageID, "os": "linux", "architecture": "arm64", "healthcheck": true,
							"entrypoint": []string{"/bin/sh"}, "command": []string{"-c", "exit 0"}})
					case a[0] == "exec":
						executions++
						argv := a[slices.Index(a, "--")+1:]
						if !slices.Equal(argv, test.want[1:]) {
							t.Fatalf("qualification changed probe arguments: %q", argv)
						}
						probe := exec.CommandContext(ctx, argv[0], argv[1:]...)
						probe.Env = []string{}
						return probe.CombinedOutput()
					default:
						return nil, errors.New("unexpected fixture command")
					}
				}
				resolved, err := d.ResolveOpenShellMetadata(context.Background(), ids, model)
				if err != nil {
					t.Fatal(err)
				}
				if !inherited && !slices.Equal(model.Services["worker"].Healthcheck.Test, test.probe) {
					t.Fatal("resolution mutated the Compose input")
				}
				plan, err := planmodel.BuildOpenShellPlan(ids, resolved, opts, policy)
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(plan.OpenShell.Sandboxes["worker-0"].Healthcheck, test.want) {
					t.Fatal("plan lost resolved shell arguments")
				}
				if (test.probe[0] == "CMD-SHELL" && shellReads != 1) || (test.probe[0] == "CMD" && shellReads != 0) {
					t.Fatal("exec-form healthcheck used image shell metadata")
				}
				r := native.Receipt{ClientID: strings.Repeat("b", 64), Gateway: policy, Sandboxes: map[string]native.Sandbox{"worker-0": {Name: "worker"}}}
				err = d.CheckOpenShellProbeGroup(context.Background(), plan, r, []string{"worker-0"})
				if (err == nil) != test.healthy || executions != 1 {
					t.Fatalf("qualification differs from shell exit status: %v (executions=%d)", err, executions)
				}
			})
		}
	}
}

func TestOpenShellReadinessRejectsInvalidImageShell(t *testing.T) {
	for _, raw := range []string{`{"unexpected":"shape"}`, `[""]`, `[1]`} {
		t.Run(raw, func(t *testing.T) {
			ids, model, opts, _ := openShellFixture(t)
			model.Services["worker"].Healthcheck.Test = []string{"CMD-SHELL", "exit 0"}
			d := &dockerruntime.DockerRuntime{Setup: configuration.DockerSetup{Adapter: "openshell", Project: model.Name, GatewayService: opts.GatewayService}}
			d.Executor = func(_ context.Context, command docker.Command) ([]byte, error) {
				if slices.Contains(command.Args, "{{json .Config.Shell}}") {
					return []byte(raw), nil
				}
				return json.Marshal(map[string]any{"id": model.Services["worker"].ImageID, "os": "linux", "architecture": "arm64", "healthcheck": true})
			}
			if _, err := d.ResolveOpenShellMetadata(context.Background(), ids, model); err == nil || !strings.Contains(err.Error(), "invalid OpenShell image shell metadata") {
				t.Fatalf("invalid image shell was not rejected before planning: %v", err)
			}
		})
	}
}

type openShellRetirementFixtureState struct {
	failure         string
	running         map[string]bool
	native          map[string]native.Status
	stops           []string
	cliCalls        int
	client          string
	generation      string
	starts, creates int
}

func openShellRetirementFixture(t *testing.T) (*dockerruntime.DockerRuntime, *openShellRetirementFixtureState) {
	t.Helper()
	ids, model, opts, policy := openShellFixture(t)
	ids.Workloads = []declaration.WorkloadIdentity{}
	identity := filepath.Join(t.TempDir(), "identities.json")
	saveIdentity(t, identity, ids)
	d := &dockerruntime.DockerRuntime{Setup: configuration.DockerSetup{Version: 1, Bootstrap: "posix", Adapter: "openshell", Installation: opts.Installation, Project: model.Name, ProjectDirectory: t.TempDir(), Files: []string{"/compose.yaml"}, IdentityFile: identity, OutputDirectory: opts.OutputDirectory, GatewayService: opts.GatewayService, GatewayHost: opts.GatewayHost, ListenerPort: opts.ListenerPort, OpenShell: &policy}}
	if err := os.MkdirAll(filepath.Join(d.Setup.OutputDirectory, "control"), 0755); err != nil {
		t.Fatal(err)
	}
	// Real disposable trust material makes recovery verify the recorded digest.
	if err := os.MkdirAll(filepath.Join(opts.OutputDirectory, "generations"), 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(opts.OutputDirectory)
	if err != nil {
		t.Fatal(err)
	}
	ca, key, caPEM, err := pki.CA(root, opts.Installation, false)
	root.Close()
	if err != nil {
		t.Fatal(err)
	}
	cert, private, _, err := pki.Leaf(ca, key, time.Now(), "localhost", "")
	if err != nil {
		t.Fatal(err)
	}
	policy.ConfigDirectory, policy.TLSDirectory = filepath.Join(t.TempDir(), "cli"), t.TempDir()
	policy.PublicKeyFile = filepath.Join(policy.TLSDirectory, "public.pem")
	for _, dir := range []string{policy.TLSDirectory, filepath.Join(policy.ConfigDirectory, "openshell", "gateways", policy.Gateway, "mtls")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for name, data := range map[string][]byte{"tls.crt": cert, "tls.key": private, "ca.crt": caPEM, "public.pem": []byte("test public key")} {
			if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	policy, err = native.Trust(policy)
	if err != nil {
		t.Fatal(err)
	}
	d.Setup.OpenShell = &policy
	client, gateway, foreign := strings.Repeat("b", 64), strings.Repeat("f", 64), strings.Repeat("9", 64)
	owned := native.Status{ID: "11111111-2222-4333-8444-555555555555", Name: "owned-sandbox", Workspace: "default", Labels: map[string]string{native.OwnerLabel: d.OpenShellClient().Owner()}}
	unrelated := native.Status{ID: "99999999-2222-4333-8444-555555555555", Name: "unrelated-sandbox", Workspace: "default", Labels: map[string]string{native.OwnerLabel: "unrelated-installation"}}
	state := &openShellRetirementFixtureState{client: client, running: map[string]bool{client: true, gateway: true, foreign: true}, native: map[string]native.Status{owned.Name: owned, unrelated.Name: unrelated}}
	r := native.Receipt{Version: 1, Generation: "generation", ClientID: client, ClientIP: "172.17.0.20", Gateway: policy, Sandboxes: map[string]native.Sandbox{"worker-0": {ID: owned.ID, Name: owned.Name, Service: "worker"}}}
	state.generation = r.Generation
	if err := os.MkdirAll(filepath.Dir(d.OpenShellClient().ReceiptPath()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := artifactfs.AtomicJSON(d.OpenShellClient().ReceiptPath(), r, 0600); err != nil {
		t.Fatal(err)
	}
	plans := filepath.Join(opts.OutputDirectory, materializer.OpenShellGenerations, r.Generation)
	if err := os.MkdirAll(plans, 0700); err != nil {
		t.Fatal(err)
	}
	if err := artifactfs.AtomicJSON(filepath.Join(plans, "plan.json"), planmodel.OpenShellPlan{Options: policy, ClientImage: model.Services[planmodel.OpenShellClient].ImageID}, 0600); err != nil {
		t.Fatal(err)
	}
	d.Executor = func(_ context.Context, command docker.Command) ([]byte, error) {
		a := command.Args
		encode := func(value any) ([]byte, error) { return json.Marshal(value) }
		if a[0] == "info" {
			return encode("test-daemon")
		}
		if len(a) > 1 && a[0] == "container" && a[1] == "inspect" {
			if a[len(a)-1] != state.client {
				t.Fatal("inspected unrelated client")
			}
			project := d.Setup.Project
			if state.failure == "client-ownership" {
				project = "foreign"
			}
			return encode(map[string]any{"id": state.client, "project": project, "service": planmodel.OpenShellClient, "directory": d.Setup.ProjectDirectory, "running": state.running[state.client], "ip": "172.17.0.20", "image": model.Services[planmodel.OpenShellClient].ImageID, "owner": d.OpenShellClient().Owner(), "generation": state.generation})
		}
		if len(a) > 1 && a[0] == "container" && a[1] == "ls" {
			if slices.Contains(a, "{{.ID}}") {
				if state.failure == "client-list" {
					return nil, errors.New("Docker unavailable")
				}
				for _, arg := range a {
					if strings.HasPrefix(arg, "id=") && arg != "id="+state.client {
						return nil, nil
					}
				}
				return []byte(state.client), nil
			}
			var raw []byte
			for _, item := range []struct{ id, service string }{{state.client, planmodel.OpenShellClient}, {gateway, d.Setup.GatewayService}, {foreign, "unrelated-service"}} {
				line, _ := encode(map[string]string{"id": item.id, "service": item.service, "working_dir": d.Setup.ProjectDirectory, "oneoff": "false"})
				raw = append(raw, line...)
				raw = append(raw, '\n')
			}
			return raw, nil
		}
		if len(a) > 1 && a[0] == "container" && a[1] == "start" {
			if a[2] != state.client {
				t.Fatal("started unowned client")
			}
			state.starts++
			if state.failure == "client-start" {
				return nil, errors.New("start failed")
			}
			state.running[state.client] = true
			return nil, nil
		}
		if a[0] == "compose" && slices.Contains(a, "up") {
			if state.client != "" || a[len(a)-1] != planmodel.OpenShellClient || len(d.Setup.Files) != 1 {
				t.Fatal("unexpected recovery recreation")
			}
			raw, err := os.ReadFile(a[slices.Index(a, "-f")+1])
			var recipe planmodel.ComposeModel
			if err != nil || json.Unmarshal(raw, &recipe) != nil {
				t.Fatal("invalid recovery recipe", err)
			}
			service := recipe.Services[planmodel.OpenShellClient]
			if len(recipe.Services) != 1 || service.Image != model.Services[planmodel.OpenShellClient].ImageID || len(service.Ports) != 0 || len(service.Volumes) != 2 || !service.Volumes[1].ReadOnly || service.Volumes[1].Source != policy.ConfigDirectory {
				t.Fatal("recovery widened scope or changed pinned trust/image")
			}
			state.client = strings.Repeat("e", 64)
			state.running[state.client] = true
			state.creates++
			if state.failure == "client-create" {
				return nil, errors.New("lost create acknowledgement")
			}
			return nil, nil
		}
		if len(a) > 1 && a[0] == "container" && a[1] == "stop" {
			for _, id := range a[4:] {
				if id == foreign {
					t.Fatal("stopped unrelated container")
				}
				state.stops = append(state.stops, id)
				state.running[id] = false
				if state.failure == "stop" {
					return nil, errors.New("partial stop")
				}
			}
			return nil, nil
		}
		if a[0] == "exec" {
			state.cliCalls++
			if !state.running[state.client] {
				t.Fatal("used stopped client after durable native retirement")
			}
			if slices.Contains(a, "--client-healthcheck") {
				if state.failure == "client-health" {
					return nil, errors.New("trust initialization failed")
				}
				return nil, nil
			}
			if slices.Contains(a, "--version") {
				return []byte("openshell 0.1.6"), nil
			}
			if i := slices.Index(a, "list"); i >= 0 {
				if state.failure == "inventory" {
					return nil, errors.New("inventory unavailable")
				}
				if a[slices.Index(a, "--selector")+1] != native.OwnerLabel+"="+d.OpenShellClient().Owner() {
					t.Fatal("unscoped sandbox inventory")
				}
				items := []native.Status{}
				for _, item := range state.native {
					if item.Labels[native.OwnerLabel] == d.OpenShellClient().Owner() || state.failure == "ownership" {
						items = append(items, item)
					}
				}
				return encode(map[string]any{"sandboxes": items, "next_page_token": ""})
			}
			if i := slices.Index(a, "get"); i >= 0 {
				return encode(state.native[a[i+1]])
			}
			if i := slices.Index(a, "delete"); i >= 0 {
				name := a[i+1]
				if name != owned.Name {
					t.Fatal("deleted unrelated sandbox")
				}
				if state.failure == "delete" {
					return nil, errors.New("delete unavailable")
				}
				if state.failure != "pending" {
					delete(state.native, name)
				}
				return nil, nil
			}
		}
		return nil, errors.New("unexpected retirement command")
	}
	return d, state
}

func TestOpenShellRetirementFailuresRetainReceiptAndAuthority(t *testing.T) {
	for _, failure := range []string{"inventory", "ownership", "delete", "pending", "stop", "client-start", "client-list", "client-ownership", "client-health"} {
		t.Run(failure, func(t *testing.T) {
			d, state := openShellRetirementFixture(t)
			state.failure = failure
			if failure == "client-start" || failure == "client-ownership" {
				state.running[strings.Repeat("b", 64)] = false
			}
			if err := d.Stop(context.Background(), []string{d.Setup.GatewayService}); err == nil {
				t.Fatal("partial retirement accepted")
			}
			r, err := d.OpenShellClient().ReadReceipt()
			if err != nil {
				t.Fatal("lost partial retirement receipt", err)
			}
			if r.SandboxesRetired != (failure == "stop") {
				t.Fatal("unconfirmed native retirement persisted")
			}
			if failure != "stop" && len(state.stops) != 0 {
				t.Fatal("stopped administrative client before native retirement")
			}
			if state.native["unrelated-sandbox"].ID == "" || !state.running[strings.Repeat("9", 64)] {
				t.Fatal("failure touched unrelated resources")
			}
		})
	}
}

func TestOpenShellRetirementRetryAfterPartialClientStopUsesDurableEmptyInventory(t *testing.T) {
	d, state := openShellRetirementFixture(t)
	state.failure = "stop"
	if err := d.Stop(context.Background(), []string{d.Setup.GatewayService}); err == nil {
		t.Fatal("partial stop accepted")
	}
	r, err := d.OpenShellClient().ReadReceipt()
	if err != nil || !r.SandboxesRetired || state.running[r.ClientID] {
		t.Fatal("native retirement was not persisted before client stopped", err)
	}
	calls := state.cliCalls
	state.failure = ""
	if err := d.Stop(context.Background(), []string{d.Setup.GatewayService}); err != nil {
		t.Fatal("retry required stopped client", err)
	}
	if state.cliCalls != calls {
		t.Fatal("retry used stopped administrative client")
	}
	if _, err := os.Stat(d.OpenShellClient().ReceiptPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("completed receipt retained", err)
	}
}

func TestOpenShellCannotClearUnretiredReceipt(t *testing.T) {
	d, _ := openShellRetirementFixture(t)
	if err := d.ClearRetiredOpenShellReceipt(); err == nil {
		t.Fatal("cleared active receipt without native retirement")
	}
	if _, err := d.OpenShellClient().ReadReceipt(); err != nil {
		t.Fatal("lost active receipt", err)
	}
}

func TestOpenShellRecoveryResumesAfterLostCreateAcknowledgement(t *testing.T) {
	d, state := openShellRetirementFixture(t)
	original, _ := d.OpenShellClient().ReadReceipt()
	state.client, state.failure = "", "client-create"
	if err := d.RetireOpenShell(context.Background()); err == nil {
		t.Fatal("lost acknowledgement accepted")
	}
	retained, err := d.OpenShellClient().ReadReceipt()
	if err != nil || retained.ClientID != original.ClientID || retained.SandboxesRetired || len(state.native) != 2 {
		t.Fatal("failed recovery lost authority", err)
	}
	// New client exists, but the old receipt still points to its predecessor.
	state.failure = "delete"
	if err := d.RetireOpenShell(context.Background()); err == nil {
		t.Fatal("failed delete accepted")
	}
	retained, err = d.OpenShellClient().ReadReceipt()
	if err != nil || retained.ClientID != state.client || retained.SandboxesRetired || retained.Sandboxes["worker-0"] != original.Sandboxes["worker-0"] || state.creates != 1 {
		t.Fatal("recovery identity not persisted before retirement", err)
	}
	state.failure = ""
	if err := d.Stop(context.Background(), []string{d.Setup.GatewayService}); err != nil {
		t.Fatal(err)
	}
	if state.creates != 1 || len(state.native) != 1 {
		t.Fatal("retry recreated client or lost inventory")
	}
}

func TestOpenShellRecoveryRejectsUnverifiedReplacementAndMissingAuthority(t *testing.T) {
	for _, failure := range []string{"missing-plan", "changed-plan", "changed-trust", "foreign-client", "multiple-clients"} {
		t.Run(failure, func(t *testing.T) {
			d, state := openShellRetirementFixture(t)
			r, _ := d.OpenShellClient().ReadReceipt()
			state.client = ""
			path := filepath.Join(d.Setup.OutputDirectory, materializer.OpenShellGenerations, r.Generation, "plan.json")
			switch failure {
			case "missing-plan":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			case "changed-plan":
				if err := artifactfs.AtomicJSON(path, planmodel.OpenShellPlan{ClientImage: "unpinned:latest"}, 0600); err != nil {
					t.Fatal(err)
				}
			case "changed-trust":
				if err := os.WriteFile(r.Gateway.PublicKeyFile, []byte("rotated"), 0600); err != nil {
					t.Fatal(err)
				}
			case "foreign-client", "multiple-clients":
				state.client = strings.Repeat("e", 64)
				state.failure = "client-ownership"
				if failure == "multiple-clients" {
					previous := d.Executor
					d.Executor = func(ctx context.Context, cmd docker.Command) ([]byte, error) {
						if slices.Contains(cmd.Args, "{{.ID}}") && slices.Contains(cmd.Args, "label=com.docker.compose.service="+planmodel.OpenShellClient) {
							return []byte(state.client + "\n" + strings.Repeat("f", 64)), nil
						}
						return previous(ctx, cmd)
					}
				}
			}
			if err := d.RetireOpenShell(context.Background()); err == nil {
				t.Fatal("unsafe recovery accepted")
			}
			if state.starts != 0 || state.creates != 0 || state.cliCalls != 0 || len(state.native) != 2 {
				t.Fatal("unverified recovery executed a side effect")
			}
			retained, err := d.OpenShellClient().ReadReceipt()
			if err != nil || retained.ClientID != r.ClientID || retained.SandboxesRetired {
				t.Fatal("unsafe recovery lost receipt", err)
			}
		})
	}
}
