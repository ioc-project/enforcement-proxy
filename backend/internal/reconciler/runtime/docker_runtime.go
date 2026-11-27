// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package runtime owns scoped Docker and adapter execution and qualification.
package runtime

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	mathrand "math/rand/v2"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/configuration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/artifactfs"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
	materializer "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/material"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
	runtimeinput "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/runtime/input"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/runtime/observation"
)

// DockerRuntime executes an installation-scoped Compose plan. The controller
// owns the lock, revocation, durable receipts and retries; this executor never
// makes an activation decision or stores complete application environments.
type DockerRuntime struct {
	Setup    configuration.DockerSetup
	Executor Executor
}

// Executor is the native Docker command boundary; callers provide the scoped
// command environment and the execution context carries its cancellation budget.
type Executor func(context.Context, docker.Command) ([]byte, error)

func (d *DockerRuntime) Model(ctx context.Context) (planmodel.ComposeModel, string, error) {
	args, err := d.composeArgs("")
	if err != nil {
		return planmodel.ComposeModel{}, "", err
	}
	raw, err := d.Execute(ctx, "read Compose model", docker.ReadTimeout, append(args, "config", "--format", "json")...)
	if err != nil {
		return planmodel.ComposeModel{}, "", err
	}
	var model planmodel.ComposeModel
	if json.Unmarshal(raw, &model) != nil || model.Name != d.Setup.Project || len(model.Services) == 0 {
		return planmodel.ComposeModel{}, "", errors.New("Docker returned an invalid scoped Compose model")
	}

	// Resolve path references separately, without loading env-file values. Native
	// extends rebases paths per source; the final slot overrides must retain the
	// owner's original project-directory resolution instead.
	pathRaw, err := d.Execute(ctx, "read native Compose path references", docker.ReadTimeout, append(args, "config", "--no-env-resolution", "--format", "json")...)
	if err != nil {
		return planmodel.ComposeModel{}, "", fmt.Errorf("native Compose path observation requires config --no-env-resolution (packaged Compose 5.1.4+): %w", err)
	}
	var pathModel planmodel.ComposeModel
	if json.Unmarshal(pathRaw, &pathModel) != nil || pathModel.Name != model.Name || len(pathModel.Services) != len(model.Services) {
		return planmodel.ComposeModel{}, "", errors.New("Docker returned invalid native Compose path references")
	}
	for name, service := range model.Services {
		if !contract.ServiceName(name) {
			return planmodel.ComposeModel{}, "", errors.New("Docker returned an invalid Compose service")
		}
		paths, exists := pathModel.Services[name]
		if !exists {
			return planmodel.ComposeModel{}, "", errors.New("native Compose path reference service is absent")
		}
		service.NativePathsResolved = true
		service.EnvFiles = paths.EnvFiles
		service.LabelFiles = paths.LabelFiles
		service.NativeVolumes = paths.NativeVolumes
		selected := map[string]string{}
		for _, key := range observation.EnvironmentKeys() {
			if value, present := service.Environment[key]; present {
				selected[key] = value
			}
		}
		if d.Setup.Adapter == "openshell" {
			service = planmodel.OpenShellComposeValues(service)
		} else {
			service.Environment = selected
		}
		model.Services[name] = service
	}
	digest := sha256.Sum256(append(raw, pathRaw...))
	return model, hex.EncodeToString(digest[:]), nil
}

func (d *DockerRuntime) Apply(ctx context.Context, plan planmodel.HTTPPlan, overridePath string, retired []string) (result error) {
	defer func() {
		if result != nil {
			result = d.stopUnsafeEnvoyApplications(ctx, plan, result)
		}
	}()
	if plan.OpenShell != nil {
		return d.ApplyOpenShell(ctx, plan, overridePath, retired)
	}
	services, err := d.planServices(plan)
	if err != nil {
		return err
	}
	if overridePath != d.overridePath(plan) {
		return errors.New("Compose override does not match the selected generation")
	}
	args, err := d.composeArgs(overridePath, d.replicaComposeFiles(plan)...)
	if err != nil {
		return err
	}
	retiring := append([]string{d.Setup.GatewayService}, retired...)
	if plan.Replicas != nil {
		retiring = append(retiring, plan.Replicas.OriginalServices...)
	}
	if err := d.Stop(ctx, retiring); err != nil {
		return err
	}
	if plan.Replicas != nil {
		if err := d.EnsureReplicaDependencies(ctx, plan); err != nil {
			return err
		}
		root, err := os.OpenRoot(d.Setup.OutputDirectory)
		if err != nil {
			return err
		}
		for _, name := range contract.SortedNames(plan.Replicas.Startup) {
			for _, dir := range []string{"control", "control/startup", "control/startup/" + name} {
				if err := artifactfs.Directory(root, dir, 0755); err != nil {
					root.Close()
					return err
				}
			}
		}
		root.Close()
		args = append(args, "up", "-d", "--force-recreate", "--no-deps", "--no-build", "--pull", "never")
	} else {
		args = append(args, "up", "-d", "--force-recreate", "--wait", "--wait-timeout", "180")
	}
	args = append(args, services...)
	_, err = d.Execute(ctx, "apply Compose generation", 210*time.Second, args...)
	if err != nil {
		return err
	}
	if plan.Replicas != nil {
		if err := d.stageEnvoyTrustedIngressPeers(ctx, plan); err != nil {
			return err
		}
		if err := d.StageReplicaFences(ctx, plan); err != nil {
			return err
		}
		return d.WaitReplicaHealthy(ctx, plan)
	}
	return nil
}

// Stop always has an explicit service selection. An empty selection is a no-op;
// it must never become an unqualified project-wide Compose stop.
func (d *DockerRuntime) Stop(ctx context.Context, services []string) error {
	if d.Setup.Adapter == "openshell" {
		if err := d.RetireOpenShell(ctx); err != nil {
			return err
		}
		services = append(slices.Clone(services), "openshell-client")
		if err := d.stopCompose(ctx, services); err != nil {
			return err
		}
		return d.ClearRetiredOpenShellReceipt()
	}
	return d.stopCompose(ctx, services)
}

func (d *DockerRuntime) stopCompose(ctx context.Context, services []string) error {
	if len(services) == 0 {
		return nil
	}
	selected := slices.Clone(services)
	for _, service := range selected {
		if !contract.ServiceName(service) {
			return errors.New("invalid scoped stop service")
		}
	}
	slices.Sort(selected)
	selected = slices.Compact(selected)
	// Clones are generated services absent from the owner's base files. Select
	// actual owned containers rather than interpreting them in an older model.
	format := `{"id":{{json .ID}},"service":{{json (.Label "com.docker.compose.service")}},"working_dir":{{json (.Label "com.docker.compose.project.working_dir")}},"oneoff":{{json (.Label "com.docker.compose.oneoff")}}}`
	raw, err := d.ExecutePlatform(ctx, "list owned containers for retirement", docker.ReadTimeout, "container", "ls", "--all", "--no-trunc", "--filter", "label=com.docker.compose.project="+d.Setup.Project, "--format", format)
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	ids := []string{}
	seen := map[string]bool{}
	for {
		var item struct {
			ID         string `json:"id"`
			Service    string `json:"service"`
			WorkingDir string `json:"working_dir"`
			Oneoff     string `json:"oneoff"`
		}
		if err := decoder.Decode(&item); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return errors.New("invalid owned retirement metadata")
		}
		if !slices.Contains(selected, item.Service) {
			continue
		}
		if item.WorkingDir != d.Setup.ProjectDirectory || !strings.EqualFold(item.Oneoff, "false") || !contract.ContainerID.MatchString(item.ID) || seen[item.ID] {
			return errors.New("retirement container ownership does not match installation")
		}
		seen[item.ID] = true
		ids = append(ids, item.ID)
	}
	if len(ids) == 0 {
		return nil
	}
	slices.Sort(ids)
	_, err = d.ExecutePlatform(ctx, "stop owned containers", 20*time.Second, append([]string{"container", "stop", "--time", "10"}, ids...)...)
	return err
}

func (d *DockerRuntime) overridePath(plan planmodel.HTTPPlan) string {
	if plan.OpenShell != nil {
		return filepath.Join(d.Setup.OutputDirectory, materializer.OpenShellGenerations, plan.Generation, "compose.override.json")
	}
	return filepath.Join(d.Setup.OutputDirectory, "generations", plan.Generation, "compose.override.json")
}

func (d *DockerRuntime) planServices(plan planmodel.HTTPPlan) ([]string, error) {
	if !contract.Component(plan.Generation) || !contract.ServiceName(d.Setup.GatewayService) || len(plan.Workloads) == 0 || !filepath.IsAbs(d.Setup.OutputDirectory) {
		return nil, errors.New("complete scoped Compose generation required")
	}
	workloads := make([]string, 0, len(plan.Workloads))
	for service, workload := range plan.Workloads {
		if !contract.ServiceName(service) || service == d.Setup.GatewayService {
			return nil, errors.New("invalid or conflicting scoped workload service")
		}
		for key := range workload.Environment {
			if !slices.Contains(observation.EnvironmentKeys(), key) {
				return nil, errors.New("workload plan contains an unsupported environment setting")
			}
		}
		workloads = append(workloads, service)
	}
	slices.Sort(workloads)
	return append([]string{d.Setup.GatewayService}, workloads...), nil
}

func (d *DockerRuntime) composeArgs(override string, inheritance ...string) ([]string, error) {
	if !contract.ServiceName(d.Setup.Project) || !filepath.IsAbs(d.Setup.ProjectDirectory) || len(d.Setup.Files) == 0 {
		return nil, errors.New("complete scoped Compose installation required")
	}
	if d.Setup.Adapter != "envoy" && d.Setup.Adapter != "shadi" && d.Setup.Adapter != "openshell" {
		return nil, errors.New("explicit adapter profile required")
	}
	args := []string{"compose", "--project-name", d.Setup.Project, "--project-directory", d.Setup.ProjectDirectory, "--profile", d.Setup.Adapter}
	for _, path := range d.Setup.Files {
		if path == "" || strings.ContainsRune(path, 0) {
			return nil, errors.New("invalid Compose file path")
		}
		args = append(args, "-f", d.resolvePath(path))
	}
	for _, file := range inheritance {
		args = append(args, "-f", file)
	}
	if override != "" {
		args = append(args, "-f", override)
	}
	for _, path := range d.Setup.EnvFiles {
		if path == "" || strings.ContainsRune(path, 0) {
			return nil, errors.New("invalid Compose environment file path")
		}
		args = append(args, "--env-file", d.resolvePath(path))
	}
	return args, nil
}

func (d *DockerRuntime) resolvePath(path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(d.Setup.ProjectDirectory, path)
}

func (d *DockerRuntime) Execute(ctx context.Context, operation string, timeout time.Duration, args ...string) ([]byte, error) {
	return d.executeCommand(ctx, operation, timeout, true, args...)
}

// Native platform observation/retirement uses the process's trusted Docker
// transport and exact persisted scope. It needs no application/owner env data.
func (d *DockerRuntime) ExecutePlatform(ctx context.Context, operation string, timeout time.Duration, args ...string) ([]byte, error) {
	return d.executeCommand(ctx, operation, timeout, false, args...)
}

func (d *DockerRuntime) executeCommand(ctx context.Context, operation string, timeout time.Duration, ownerAuthority bool, args ...string) ([]byte, error) {
	if ctx == nil {
		return nil, errors.New("Docker runtime requires context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	commandCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	environment, err := runtimeinput.Environment(d.Setup, ownerAuthority)
	if err != nil {
		return nil, err
	}
	directory := d.Setup.ProjectDirectory
	if !ownerAuthority {
		directory = string(filepath.Separator)
	}
	command := dockerRuntimeCommand{Args: args, Directory: directory, Environment: environment}
	runner := d.Executor
	if runner == nil {
		runner = docker.Execute
	}
	raw, err := runner(commandCtx, command)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if commandCtx.Err() != nil {
		return nil, fmt.Errorf("Docker %s: %w", operation, commandCtx.Err())
	}
	if err != nil {
		return nil, fmt.Errorf("Docker %s failed", operation)
	}
	if len(raw) > docker.MaxOutput {
		return nil, fmt.Errorf("Docker %s output exceeds limit", operation)
	}
	return raw, nil
}

type runtimeReceipt struct {
	Service, ID, NetworkMode string
	StartedAt                time.Time
	RestartCount             int
	Networks                 []docker.Network
}

func (d *DockerRuntime) Verify(ctx context.Context, plan planmodel.HTTPPlan) (string, error) {
	if plan.OpenShell != nil {
		return d.VerifyOpenShell(ctx, plan)
	}
	if plan.Replicas != nil {
		if err := d.VerifyReplicaFences(ctx, plan); err != nil {
			return "", err
		}
	}
	if plan.SHADi != nil {
		return d.VerifySHADi(ctx, plan)
	}
	if !safeEnvoyInformationalResponses(plan.EnvoyConfig) {
		return "", errors.New("Envoy HTTP managers must suppress upstream informational responses")
	}
	return d.verifyApplied(ctx, plan)
}

// Standalone Envoy uses the exact generated bootstrap through a protected,
// read-only generation mount. Do not qualify a bootstrap that forwards 1xx
// headers: those bypass the Go encoder's response authorization callbacks.
func safeEnvoyInformationalResponses(raw []byte) bool {
	var root any
	if json.Unmarshal(raw, &root) != nil {
		return false
	}
	found, safe := false, true
	var walk func(any)
	walk = func(value any) {
		switch node := value.(type) {
		case map[string]any:
			if node["@type"] == "type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager" {
				found = true
				for _, key := range []string{"proxy_100_continue", "proxy100Continue"} {
					if value, present := node[key]; present && value != false {
						safe = false
					}
				}
			}
			for _, child := range node {
				walk(child)
			}
		case []any:
			for _, child := range node {
				walk(child)
			}
		}
	}
	walk(root)
	return found && safe
}

func (d *DockerRuntime) selectedComposeContainers(ctx context.Context, plan planmodel.HTTPPlan, operation string, services []string) ([]string, error) {
	args, err := d.composeArgs(d.overridePath(plan), d.replicaComposeFiles(plan)...)
	if err != nil {
		return nil, err
	}
	if d.Setup.Adapter == "envoy" && plan.Replicas != nil {
		// Use exact Compose labels to observe the protected generation without
		// reloading its Compose model. Callers inspect the returned IDs to qualify it.
		const format = `{{.ID}} {{.Label "com.docker.compose.service"}}`
		raw, err := d.ExecutePlatform(ctx, operation, docker.ReadTimeout,
			"ps", "--all", "--no-trunc", "--filter", "label=com.docker.compose.project="+d.Setup.Project,
			"--filter", "label=com.docker.compose.oneoff=False", "--format", format)
		if err != nil {
			return nil, err
		}
		var ids []string
		for _, row := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			fields := strings.Fields(row)
			if len(fields) == 2 && slices.Contains(services, fields[1]) {
				ids = append(ids, fields[0])
			}
		}
		return ids, nil
	}
	args = append(args, "ps", "--all", "--quiet")
	raw, err := d.Execute(ctx, operation, docker.ReadTimeout, append(args, services...)...)
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(raw)), nil
}

func (d *DockerRuntime) verifyApplied(ctx context.Context, plan planmodel.HTTPPlan) (string, error) {
	services, err := d.planServices(plan)
	if err != nil {
		return "", err
	}
	ids, err := d.selectedComposeContainers(ctx, plan, "list applied Compose services", services)
	if err != nil {
		return "", err
	}
	if len(ids) != len(services) {
		return "", errors.New("Compose qualification requires exactly one instance of every selected service")
	}
	daemonOS, err := d.Execute(ctx, "identify Docker mount namespace", docker.ReadTimeout, "info", "--format", "{{.OperatingSystem}}")
	if err != nil {
		return "", err
	}
	desktopMounts := strings.TrimSpace(string(daemonOS)) == "Docker Desktop"
	expectedIDs := map[string]bool{}
	for _, id := range ids {
		if !contract.ContainerID.MatchString(id) || expectedIDs[id] {
			return "", errors.New("Compose returned invalid or duplicate container IDs")
		}
		expectedIDs[id] = true
	}
	slices.Sort(ids)
	format := observation.InspectFormat(d.Setup.GatewayService)
	if plan.SHADi != nil {
		format = observation.InspectFormat(d.Setup.GatewayService, contract.SortedNames(plan.SHADi.Hosts)...)
	}
	args := append([]string{"container", "inspect", "--format", format}, ids...)
	raw, err := d.Execute(ctx, "inspect applied Compose services", d.replicaObservationTimeout(), args...)
	if err != nil {
		return "", err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	qualified := map[string]bool{}
	qualifiedIDs := map[string]bool{}
	namespaceIDs := map[string]bool{}
	var receipts []runtimeReceipt
	for {
		var item observation.Inspection
		if err := decoder.Decode(&item); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return "", errors.New("Docker returned invalid selected qualification metadata")
		}
		if !expectedIDs[item.ID] || qualified[item.Service] || !slices.Contains(services, item.Service) {
			return "", errors.New("Docker returned unexpected or duplicate scoped containers")
		}
		delete(expectedIDs, item.ID)
		observation.NormalizeDesktopMounts(item.Mounts, desktopMounts)
		if err := d.verifyContainer(item, plan); err != nil {
			return "", fmt.Errorf("qualify service %s: %w", item.Service, err)
		}
		qualified[item.Service] = true
		qualifiedIDs[item.ID] = true
		if strings.HasPrefix(item.NetworkMode, "container:") {
			owner := strings.TrimPrefix(item.NetworkMode, "container:")
			if !contract.ContainerID.MatchString(owner) || owner == item.ID {
				return "", errors.New("container has an invalid shared network namespace")
			}
			namespaceIDs[owner] = true
		}
		for i := range item.Networks {
			slices.Sort(item.Networks[i].Aliases)
			item.Networks[i].Aliases = slices.Compact(item.Networks[i].Aliases)
		}
		slices.SortFunc(item.Networks, func(a, b docker.Network) int { return strings.Compare(a.Name, b.Name) })
		receipts = append(receipts, runtimeReceipt{item.Service, item.ID, item.NetworkMode, item.StartedAt, item.RestartCount, item.Networks})
	}
	if len(expectedIDs) != 0 || len(qualified) != len(services) {
		return "", errors.New("Docker returned incomplete qualification metadata")
	}
	for id := range qualifiedIDs {
		delete(namespaceIDs, id)
	}
	if len(namespaceIDs) > 0 {
		namespaceReceipts, err := d.verifyNamespaces(ctx, namespaceIDs)
		if err != nil {
			return "", err
		}
		receipts = append(receipts, namespaceReceipts...)
	}
	slices.SortFunc(receipts, func(a, b runtimeReceipt) int { return strings.Compare(a.Service, b.Service) })
	raw, err = json.Marshal(receipts)
	if err != nil {
		return "", errors.New("cannot encode physical qualification receipt")
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:]), nil
}

// A container sharing another service's network namespace often reports no
// own addresses. Qualify that namespace owner too, without reading its Env,
// arguments, health output or unrelated labels. Nested ownership is outside
// this initial profile and fails qualification rather than hiding topology.
func (d *DockerRuntime) verifyNamespaces(ctx context.Context, expected map[string]bool) ([]runtimeReceipt, error) {
	args := append([]string{"container", "inspect", "--format", runtimeNamespaceFormat}, contract.SortedNames(expected)...)
	raw, err := d.Execute(ctx, "inspect shared network namespace", docker.ReadTimeout, args...)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var receipts []runtimeReceipt
	for {
		var item observation.Inspection
		if err := decoder.Decode(&item); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, errors.New("Docker returned invalid shared namespace metadata")
		}
		if !expected[item.ID] || item.Project != d.Setup.Project || item.WorkingDir != d.Setup.ProjectDirectory || !contract.ServiceName(item.Service) || !strings.EqualFold(item.Oneoff, "false") || item.State != "running" || item.Running == nil || !*item.Running || item.Errored == nil || *item.Errored || item.StartedAt.IsZero() || item.RestartCount < 0 || item.NetworkMode == "" || strings.HasPrefix(item.NetworkMode, "container:") || len(item.Networks) == 0 {
			return nil, errors.New("shared namespace owner is outside the supported healthy scope")
		}
		if err := runtimeValidateNetworks(item.Networks); err != nil {
			return nil, err
		}
		delete(expected, item.ID)
		for i := range item.Networks {
			slices.Sort(item.Networks[i].Aliases)
			item.Networks[i].Aliases = slices.Compact(item.Networks[i].Aliases)
		}
		slices.SortFunc(item.Networks, func(a, b docker.Network) int { return strings.Compare(a.Name, b.Name) })
		receipts = append(receipts, runtimeReceipt{"namespace:" + item.Service, item.ID, item.NetworkMode, item.StartedAt, item.RestartCount, item.Networks})
	}
	if len(expected) != 0 {
		return nil, errors.New("Docker returned incomplete shared namespace metadata")
	}
	return receipts, nil
}

func (d *DockerRuntime) verifyContainer(item observation.Inspection, plan planmodel.HTTPPlan) error {
	configFiles := d.appliedComposeFiles(plan)
	if item.Project != d.Setup.Project || item.WorkingDir != d.Setup.ProjectDirectory || !slices.Equal(strings.Split(item.ConfigFiles, ","), configFiles) || !strings.EqualFold(item.Oneoff, "false") {
		return errors.New("container does not match applied Compose ownership and generation")
	}
	if item.State != "running" || item.Running == nil || !*item.Running || item.Health != "healthy" || item.Errored == nil || *item.Errored || item.StartedAt.IsZero() || item.RestartCount < 0 || item.NetworkMode == "" || item.Networks == nil {
		return errors.New("selected container is not running and healthy")
	}
	if item.PIDMode == nil || *item.PIDMode != "" {
		return errors.New("selected container requires a private PID namespace")
	}
	if err := runtimeValidateNetworks(item.Networks); err != nil {
		return err
	}
	if _, fenced := dockerStartupFor(plan, item.Service); fenced {
		if err := verifyReplicaProcessTmpfs(item); err != nil {
			return err
		}
	}
	if plan.SHADi != nil {
		return d.verifySHADiContainer(item, plan)
	}
	want := plan.Workloads[item.Service]
	if item.Service == d.Setup.GatewayService {
		startup, wrapped := dockerStartupFor(plan, item.Service)
		if !wrapped && !runtimeEnvoyProcess(item.Path, item.Args) || wrapped && (len(startup.Argv) == 0 || !runtimeEnvoyProcess(startup.Argv[0], startup.Argv[1:]) || item.Path != "/bin/sh" || !slices.Equal(item.Args, []string{"/ioc-startup/start.sh"})) {
			return errors.New("gateway does not start the qualified Envoy configuration")
		}
		want.Volumes = []planmodel.VolumeMount{{Type: "bind", Source: filepath.Join(d.Setup.OutputDirectory, "generations", plan.Generation, "envoy"), Target: "/etc/envoy", ReadOnly: true}, {Type: "bind", Source: filepath.Join(d.Setup.OutputDirectory, "control"), Target: "/etc/ioc/control", ReadOnly: true}}
	}
	observed := map[string]string{}
	for _, setting := range item.Environment {
		key, value, ok := strings.Cut(setting, "=")
		if _, duplicate := observed[key]; !ok || duplicate || !slices.Contains(observation.EnvironmentKeys(), key) {
			return errors.New("container has invalid selected identity metadata")
		}
		observed[key] = value
	}
	for key, value := range want.Environment {
		if got, found := observed[key]; !found || got != value {
			return errors.New("container identity or controlled connection differs from desired generation")
		}
	}
	if item.Service != d.Setup.GatewayService {
		if want.Environment["AGENT_ID"] != "" && observed["MCP_SERVER_ID"] != "" || want.Environment["MCP_SERVER_ID"] != "" && observed["AGENT_ID"] != "" {
			return errors.New("container has conflicting logical resource identities")
		}
	}
	if startup, ok := dockerStartupFor(plan, item.Service); ok {
		want.Volumes = append(slices.Clone(want.Volumes), planmodel.VolumeMount{Type: "bind", Source: startup.ScriptPath, Target: "/ioc-startup/start.sh", ReadOnly: true}, planmodel.VolumeMount{Type: "bind", Source: startup.ControlDirectory, Target: "/etc/ioc/startup", ReadOnly: true})
	}
	return d.verifyMounts(item.Mounts, want.Volumes)
}

func runtimeValidateNetworks(networks []docker.Network) error {
	seen := map[string]bool{}
	for _, network := range networks {
		if network.Name == "" || seen[network.Name] {
			return errors.New("container has incomplete or duplicate network metadata")
		}
		seen[network.Name] = true
		for _, address := range []string{network.IPAddress, network.GlobalIPv6Address} {
			if address != "" {
				if _, err := netip.ParseAddr(address); err != nil {
					return errors.New("container has invalid network metadata")
				}
			}
		}
	}
	return nil
}

func (d *DockerRuntime) verifyMounts(actual []observation.Mount, expected []planmodel.VolumeMount) error {
	found := map[string]bool{}
	for _, mount := range actual {
		if mount.RW == nil || !filepath.IsAbs(mount.Target) {
			return errors.New("container has incomplete mount metadata")
		}
		matched := false
		for _, want := range expected {
			if mount.Target == want.Target {
				if found[want.Target] || mount.Type != want.Type || mount.Source != want.Source || *mount.RW || !want.ReadOnly {
					return fmt.Errorf("container mount %s differs from generation (type=%s, source=%s, expected=%s, read_only=%t)", want.Target, mount.Type, mount.Source, want.Source, !*mount.RW)
				}
				found[want.Target], matched = true, true
			} else if contract.PathContains(want.Target, mount.Target) || contract.PathContains(mount.Target, want.Target) {
				return errors.New("container mount shadows protected generation content")
			}
		}
		if !matched && mount.Type == "bind" && (contract.PathContains(d.Setup.OutputDirectory, mount.Source) || contract.PathContains(mount.Source, d.Setup.OutputDirectory)) {
			return errors.New("container exposes installation content outside its scoped mounts")
		}
	}
	if len(found) != len(expected) {
		return errors.New("container is missing a protected generation mount")
	}
	return nil
}

func runtimeEnvoyProcess(path string, args []string) bool {
	if path != "envoy" && path != "/usr/local/bin/envoy" && path != "/usr/bin/envoy" {
		return false
	}
	configs := 0
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--config-yaml" || strings.HasPrefix(arg, "--config-yaml=") {
			return false
		}
		if arg == "-c" || arg == "--config-path" {
			i++
			if i == len(args) || args[i] != "/etc/envoy/envoy.yaml" {
				return false
			}
			configs++
		} else if strings.HasPrefix(arg, "--config-path=") {
			if arg != "--config-path=/etc/envoy/envoy.yaml" {
				return false
			}
			configs++
		}
	}
	return configs == 1
}

const runtimeNamespaceFormat = `{"id":{{json .Id}},"project":{{json (index .Config.Labels "com.docker.compose.project")}},"service":{{json (index .Config.Labels "com.docker.compose.service")}},"working_dir":{{json (index .Config.Labels "com.docker.compose.project.working_dir")}},"oneoff":{{json (index .Config.Labels "com.docker.compose.oneoff")}},"state":{{json .State.Status}},"running":{{json .State.Running}},"errored":{{if .State.Error}}true{{else}}false{{end}},"started_at":{{json .State.StartedAt}},"restart_count":{{json .RestartCount}},"network_mode":{{json .HostConfig.NetworkMode}},"networks":[{{$first := true}}{{range $name, $network := .NetworkSettings.Networks}}{{if $first}}{{$first = false}}{{else}},{{end}}{"name":{{json $name}},"network_id":{{json $network.NetworkID}},"endpoint_id":{{json $network.EndpointID}},"ip_address":{{json $network.IPAddress}},"global_ipv6_address":{{json $network.GlobalIPv6Address}},"aliases":{{json $network.Aliases}}}{{end}}]}`

func dockerStartupFor(plan planmodel.HTTPPlan, service string) (planmodel.DockerStartupFence, bool) {
	if plan.Replicas == nil {
		return planmodel.DockerStartupFence{}, false
	}
	fence, ok := plan.Replicas.Startup[service]
	return fence, ok
}

type dockerRuntimeCommand = docker.Command

// ResolveReplicaMetadata reads selected startup metadata and only a boolean
// readiness-probe presence. Image environments, probe commands, build history
// and arbitrary labels never leave the engine.
// An absent local image is an observation error, never a synthetic executable.
func (d *DockerRuntime) ResolveReplicaMetadata(ctx context.Context, ids declaration.IdentityConfig, model planmodel.ComposeModel) (planmodel.ComposeModel, error) {
	if err := ids.Validate(); err != nil {
		return model, err
	}
	selected := map[string]bool{d.Setup.GatewayService: true}
	applications := map[string]bool{}
	for _, identity := range ids.Workloads {
		platform, owner, err := declaration.ParseWorkloadRef(identity.Reference)
		if err != nil || platform != "docker" || owner != d.Setup.Project {
			return model, errors.New("image startup selection is outside installation scope")
		}
		service := strings.SplitN(identity.Reference, "/service:", 2)[1]
		selected[service] = true
		applications[service] = true
		value, ok := model.Services[service]
		if !ok {
			return model, errors.New("declared application is absent")
		}
		for _, key := range []string{"SHADI_HOST_SERVICE", "SHADI_RECEIVER_SERVICE", "SHADI_MCP_HOST_SERVICE"} {
			if name := value.Environment[key]; name != "" {
				selected[name] = true
			}
		}
	}
	// Include only the declared dependency closure, including shared network
	// namespace owners. Its immutable artifacts are part of the same observation.
	visited := map[string]bool{}
	var dependencies func(string) error
	dependencies = func(name string) error {
		if visited[name] {
			return nil
		}
		visited[name] = true
		service, exists := model.Services[name]
		if !exists {
			return errors.New("declared deployment dependency is absent")
		}
		for dependency, policy := range service.DependsOn {
			if _, exists := model.Services[dependency]; !exists && policy.Required != nil && !*policy.Required {
				continue
			}
			selected[dependency] = true
			if err := dependencies(dependency); err != nil {
				return err
			}
		}
		if strings.HasPrefix(service.NetworkMode, "service:") {
			dependency := strings.TrimPrefix(service.NetworkMode, "service:")
			selected[dependency] = true
			if err := dependencies(dependency); err != nil {
				return err
			}
		}
		return nil
	}
	for _, name := range contract.SortedNames(selected) {
		if err := dependencies(name); err != nil {
			return model, err
		}
	}
	images := map[string]bool{}
	for service := range selected {
		value, ok := model.Services[service]
		if !ok || value.Image == "" || strings.HasPrefix(value.Image, "-") {
			return model, errors.New("selected component requires an explicit existing image")
		}
		images[value.Image] = true
	}
	names := contract.SortedNames(images)
	args := append([]string{"image", "inspect", "--format", observation.ImageStartupProjection}, names...)
	raw, err := d.Execute(ctx, "read selected image startup metadata", docker.ReadTimeout, args...)
	if err != nil {
		return model, err
	}
	type metadata struct {
		ID           string   `json:"id"`
		Entrypoint   []string `json:"entrypoint"`
		Command      []string `json:"command"`
		OS           string   `json:"os"`
		Architecture string   `json:"architecture"`
		Healthcheck  bool     `json:"healthcheck"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	resolved := map[string]metadata{}
	for _, name := range names {
		var item metadata
		if decoder.Decode(&item) != nil || !contract.ImageID(item.ID) || item.OS != "linux" || (item.Architecture != "amd64" && item.Architecture != "arm64") {
			return model, errors.New("selected image startup metadata is invalid or unsupported")
		}
		resolved[name] = item
	}
	if decoder.Decode(new(any)) != io.EOF {
		return model, errors.New("unexpected image startup metadata")
	}
	services := make(map[string]planmodel.ComposeService, len(model.Services))
	for name, value := range model.Services {
		services[name] = value
	}
	model.Services = services
	for service := range selected {
		value := model.Services[service]
		image := resolved[value.Image]
		if applications[service] {
			configured := image.Healthcheck
			if check := value.Healthcheck; check != nil {
				if check.Disable {
					configured = false
				} else if len(check.Test) > 0 {
					configured = (check.Test[0] == "CMD" || check.Test[0] == "CMD-SHELL") && len(check.Test) > 1
				}
			}
			if !configured {
				return model, errors.New("application " + service + " requires an enabled Docker healthcheck from its image or Compose readiness configuration")
			}
		}
		value.ImageID = image.ID
		value.ImagePlatform = image.OS + "/" + image.Architecture
		inheritCommand := value.Entrypoint == nil
		if value.Entrypoint == nil {
			value.Entrypoint = slices.Clone(image.Entrypoint)
		}
		if value.Command == nil {
			if inheritCommand {
				value.Command = slices.Clone(image.Command)
			} else {
				value.Command = []string{}
			}
		}
		model.Services[service] = value
	}
	return model, nil
}

// Watch consumes only projected nonsecret lifecycle metadata. Reconnection
// always schedules a complete resync; a silent stream cannot renew a lease.
// Periodic reconciliation independently verifies all selected instances.
func (d *DockerRuntime) Watch(ctx context.Context, changed chan<- struct{}) {
	retry := 500 * time.Millisecond
	for ctx.Err() == nil {
		streamCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		command := exec.CommandContext(streamCtx, "docker", "events", "--filter", "label=com.docker.compose.project="+d.Setup.Project, "--format", observation.EventProjection)
		environment, err := runtimeinput.Environment(d.Setup, true)
		if err != nil {
			cancel()
			return
		}
		command.Env = environment
		command.Stderr = io.Discard
		command.WaitDelay = 100 * time.Millisecond
		output, err := command.StdoutPipe()
		if err == nil {
			err = command.Start()
		}
		if err == nil {
			scanner := bufio.NewScanner(output)
			scanner.Buffer(make([]byte, 4096), 65536)
			for scanner.Scan() {
				if observation.ScopedEvent(scanner.Bytes(), d.Setup.Project) {
					observation.NotifyChange(changed)
				}
			}
			cancel()
			_ = command.Wait()
		} else {
			cancel()
		}
		if ctx.Err() != nil {
			return
		}
		observation.NotifyChange(changed)
		timer := time.NewTimer(retry)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if retry < 5*time.Second {
			retry *= 2
			if retry > 5*time.Second {
				retry = 5 * time.Second
			}
		}
	}
}

func WaitDockerReconcile(ctx context.Context, changed <-chan struct{}) bool {
	// Jitter avoids synchronous full observations across independent MAS.
	timer := time.NewTimer(time.Duration(float64(5*time.Second) * (0.8 + mathrand.Float64()*0.4)))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	case <-changed:
		coalesce := time.NewTimer(250 * time.Millisecond)
		defer coalesce.Stop()
		for {
			select {
			case <-ctx.Done():
				return false
			case <-changed:
			case <-coalesce.C:
				return true
			}
		}
	}
}

// EngineIdentity reads only a nonsecret daemon identifier through the trusted
// process transport. Owner configuration cannot redirect this control client.
func (d *DockerRuntime) EngineIdentity(ctx context.Context) (string, error) {
	raw, err := d.ExecutePlatform(ctx, "read daemon identity", docker.ReadTimeout, "info", "--format", "{{json .ID}}")
	if err != nil {
		return "", errors.New("Docker daemon identity unavailable")
	}
	var identity string
	if json.Unmarshal(raw, &identity) != nil || !ValidDaemonIdentity(identity) {
		return "", errors.New("Docker daemon identity invalid")
	}
	return identity, nil
}

func ValidDaemonIdentity(identity string) bool {
	return identity != "" && len(identity) <= 1024 && identity == strings.TrimSpace(identity) && !strings.ContainsAny(identity, "\x00\r\n")
}

func (d *DockerRuntime) replicaComposeFiles(plan planmodel.HTTPPlan) []string {
	var files []string
	if plan.Replicas != nil {
		for _, file := range plan.Replicas.ComposeFiles {
			files = append(files, filepath.Join(filepath.Dir(d.overridePath(plan)), file))
		}
	}
	return files
}
func (d *DockerRuntime) appliedComposeFiles(plan planmodel.HTTPPlan) []string {
	files := make([]string, 0, len(d.Setup.Files)+1)
	for _, file := range d.Setup.Files {
		files = append(files, d.resolvePath(file))
	}
	files = append(files, d.replicaComposeFiles(plan)...)
	return append(files, d.overridePath(plan))
}
