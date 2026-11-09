// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// DockerRuntime executes an installation-scoped Compose plan. The controller
// owns the lock, revocation, durable receipts and retries; this executor never
// makes an activation decision or stores complete application environments.
type DockerRuntime struct {
	Setup DockerSetup
	run   dockerRuntimeExecutor
}

type dockerRuntimeCommand struct {
	Args        []string
	Directory   string
	Environment []string
}
type dockerRuntimeExecutor func(context.Context, dockerRuntimeCommand) ([]byte, error)

var runtimeEnvironmentKeys = []string{"AGENT_ID", "AI_GATEWAY_BASE_URL", "A2A_HTTP_URLS", "HTTP_CA_FILE", "HTTP_CERT_FILE", "HTTP_KEY_FILE", "MAS_ID", "MCP_CONTROL_URL", "MCP_SERVER_HOST", "MCP_SERVER_ID", "MCP_SERVER_PORT", "MCP_SERVER_URL", "OPENAI_BASE_URL", "WORKSPACE", "SHADI_LISTEN_PORT", "SHADI_HOST_SERVICE", "SHADI_RECEIVER_SERVICE", "SHADI_MCP_HOST_SERVICE", "SHADI_MCP_TOOLS", "SHADI_LOCAL_AGENT", "SHADI_PEERS", "HOST_ROLE", "HOST_EXECUTOR_URL", "MCP_ROLE", "SHADI_VERIFIER_CONFIG", "SHADI_VERIFIER_TLS_CA_FILE", "SHADI_VERIFIER_TLS_CERT_FILE", "SHADI_VERIFIER_TLS_KEY_FILE", "SHADI_VERIFIER_ADDRESS", "ENFORCEMENT_FAILURE_POSTURE"}

func (d *DockerRuntime) Model(ctx context.Context) (ComposeModel, string, error) {
	args, err := d.composeArgs("")
	if err != nil {
		return ComposeModel{}, "", err
	}
	raw, err := d.execute(ctx, "read Compose model", dockerReadTimeout, append(args, "config", "--format", "json")...)
	if err != nil {
		return ComposeModel{}, "", err
	}
	var model ComposeModel
	if json.Unmarshal(raw, &model) != nil || model.Name != d.Setup.Project || len(model.Services) == 0 {
		return ComposeModel{}, "", errors.New("Docker returned an invalid scoped Compose model")
	}
	for name, service := range model.Services {
		if !runtimeServiceName(name) {
			return ComposeModel{}, "", errors.New("Docker returned an invalid Compose service")
		}
		if name == d.Setup.GatewayService {
			service.JournalOnlyDependency = replicaJournalOnlyDependency(service)
		}
		selected := map[string]string{}
		for _, key := range runtimeEnvironmentKeys {
			if value, present := service.Environment[key]; present {
				selected[key] = value
			}
		}
		if d.Setup.Adapter == "openshell" {
			service = openShellComposeValues(service)
		} else {
			service.Environment = selected
		}
		model.Services[name] = service
	}
	digest := sha256.Sum256(raw)
	return model, hex.EncodeToString(digest[:]), nil
}

func (d *DockerRuntime) Apply(ctx context.Context, plan HTTPPlan, overridePath string, retired []string) error {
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
	args, err := d.composeArgs(overridePath)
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
		for _, name := range materialSortedNames(plan.Replicas.Startup) {
			for _, dir := range []string{"control", "control/startup", "control/startup/" + name} {
				if err := materialDirectory(root, dir, 0755); err != nil {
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
	_, err = d.execute(ctx, "apply Compose generation", 210*time.Second, args...)
	if err != nil {
		return err
	}
	if plan.Replicas != nil {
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
		return d.clearRetiredOpenShellReceipt()
	}
	return d.stopCompose(ctx, services)
}

func (d *DockerRuntime) stopCompose(ctx context.Context, services []string) error {
	if len(services) == 0 {
		return nil
	}
	selected := slices.Clone(services)
	for _, service := range selected {
		if !runtimeServiceName(service) {
			return errors.New("invalid scoped stop service")
		}
	}
	slices.Sort(selected)
	selected = slices.Compact(selected)
	// Clones are generated services absent from the owner's base files. Select
	// actual owned containers rather than interpreting them in an older model.
	format := `{"id":{{json .ID}},"service":{{json (.Label "com.docker.compose.service")}},"working_dir":{{json (.Label "com.docker.compose.project.working_dir")}},"oneoff":{{json (.Label "com.docker.compose.oneoff")}}}`
	raw, err := d.executePlatform(ctx, "list owned containers for retirement", dockerReadTimeout, "container", "ls", "--all", "--no-trunc", "--filter", "label=com.docker.compose.project="+d.Setup.Project, "--format", format)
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
		if item.WorkingDir != d.Setup.ProjectDirectory || !strings.EqualFold(item.Oneoff, "false") || !dockerContainerID.MatchString(item.ID) || seen[item.ID] {
			return errors.New("retirement container ownership does not match installation")
		}
		seen[item.ID] = true
		ids = append(ids, item.ID)
	}
	if len(ids) == 0 {
		return nil
	}
	slices.Sort(ids)
	_, err = d.executePlatform(ctx, "stop owned containers", 20*time.Second, append([]string{"container", "stop", "--time", "10"}, ids...)...)
	return err
}

func (d *DockerRuntime) overridePath(plan HTTPPlan) string {
	if plan.OpenShell != nil {
		return filepath.Join(d.Setup.OutputDirectory, openShellGenerations, plan.Generation, "compose.override.json")
	}
	return filepath.Join(d.Setup.OutputDirectory, "generations", plan.Generation, "compose.override.json")
}

func (d *DockerRuntime) planServices(plan HTTPPlan) ([]string, error) {
	if !materialComponent(plan.Generation) || !runtimeServiceName(d.Setup.GatewayService) || len(plan.Workloads) == 0 || !filepath.IsAbs(d.Setup.OutputDirectory) {
		return nil, errors.New("complete scoped Compose generation required")
	}
	workloads := make([]string, 0, len(plan.Workloads))
	for service, workload := range plan.Workloads {
		if !runtimeServiceName(service) || service == d.Setup.GatewayService {
			return nil, errors.New("invalid or conflicting scoped workload service")
		}
		for key := range workload.Environment {
			if !slices.Contains(runtimeEnvironmentKeys, key) {
				return nil, errors.New("workload plan contains an unsupported environment setting")
			}
		}
		workloads = append(workloads, service)
	}
	slices.Sort(workloads)
	return append([]string{d.Setup.GatewayService}, workloads...), nil
}

func runtimeServiceName(name string) bool {
	return materialComponent(name) && name[0] != '-' && name[0] != '.'
}

func (d *DockerRuntime) composeArgs(override string) ([]string, error) {
	if !runtimeServiceName(d.Setup.Project) || !filepath.IsAbs(d.Setup.ProjectDirectory) || len(d.Setup.Files) == 0 {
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

func (d *DockerRuntime) execute(ctx context.Context, operation string, timeout time.Duration, args ...string) ([]byte, error) {
	return d.executeCommand(ctx, operation, timeout, true, args...)
}

// Native platform observation/retirement uses the process's trusted Docker
// transport and exact persisted scope. It needs no application/owner env data.
func (d *DockerRuntime) executePlatform(ctx context.Context, operation string, timeout time.Duration, args ...string) ([]byte, error) {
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
	environment, err := d.commandEnvironmentWithOwner(ownerAuthority)
	if err != nil {
		return nil, err
	}
	directory := d.Setup.ProjectDirectory
	if !ownerAuthority {
		directory = string(filepath.Separator)
	}
	command := dockerRuntimeCommand{Args: args, Directory: directory, Environment: environment}
	runner := d.run
	if runner == nil {
		runner = executeDockerRuntime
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
	if len(raw) > maxDockerOutput {
		return nil, fmt.Errorf("Docker %s output exceeds limit", operation)
	}
	return raw, nil
}

func (d *DockerRuntime) commandEnvironment() ([]string, error) {
	return d.commandEnvironmentWithOwner(true)
}
func (d *DockerRuntime) commandEnvironmentWithOwner(ownerAuthority bool) ([]string, error) {
	environment := map[string]string{}
	for _, setting := range os.Environ() {
		key, value, found := strings.Cut(setting, "=")
		if found {
			environment[key] = value
		}
	}
	for key, value := range d.Setup.Environment {
		if key == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, 0) {
			return nil, errors.New("invalid Compose interpolation setting")
		}
		environment[key] = value
	}
	if ownerAuthority && d.Setup.OwnerEnvironmentFile != "" {
		if err := applyOwnerCommandEnvironment(environment, d.Setup.OwnerEnvironmentFile); err != nil {
			return nil, err
		}
	}
	// Private module credentials are consumed only by explicit BuildKit builds,
	// never by runtime Compose, engine observation, mutation or event streams.
	delete(environment, "GITHUB_TOKEN")
	result := []string{}
	for _, key := range materialSortedNames(environment) {
		result = append(result, key+"="+environment[key])
	}
	return result, nil
}

func executeDockerRuntime(ctx context.Context, input dockerRuntimeCommand) ([]byte, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	output := dockerCommandOutput{cancel: cancel}
	command := exec.CommandContext(ctx, "docker", input.Args...)
	command.Dir, command.Env = input.Directory, input.Environment
	command.Stdout, command.Stderr = &output, io.Discard
	command.WaitDelay = 100 * time.Millisecond
	if err := command.Run(); err != nil {
		return nil, errors.New("Docker process failed")
	}
	if output.exceeded {
		return nil, errors.New("Docker process output exceeds limit")
	}
	return output.buffer.Bytes(), nil
}

type runtimeMount struct {
	Type   string `json:"type"`
	Source string `json:"source"`
	Target string `json:"target"`
	RW     *bool  `json:"rw"`
}

func normalizeDesktopMounts(mounts []runtimeMount, desktop bool) {
	if !desktop {
		return
	}
	for i := range mounts {
		if mounts[i].Type == "bind" && strings.HasPrefix(mounts[i].Source, "/host_mnt/") {
			mounts[i].Source = strings.TrimPrefix(mounts[i].Source, "/host_mnt")
		}
	}
}

type runtimeInspection struct {
	ID           string          `json:"id"`
	Project      string          `json:"project"`
	Service      string          `json:"service"`
	WorkingDir   string          `json:"working_dir"`
	ConfigFiles  string          `json:"config_files"`
	Oneoff       string          `json:"oneoff"`
	State        string          `json:"state"`
	Running      *bool           `json:"running"`
	Health       string          `json:"health"`
	Errored      *bool           `json:"errored"`
	StartedAt    time.Time       `json:"started_at"`
	RestartCount int             `json:"restart_count"`
	NetworkMode  string          `json:"network_mode"`
	PIDMode      *string         `json:"pid_mode"`
	TmpfsTargets []string        `json:"tmpfs_targets"`
	StartupTmpfs *string         `json:"startup_tmpfs"`
	Networks     []DockerNetwork `json:"networks"`
	Environment  []string        `json:"environment"`
	Mounts       []runtimeMount  `json:"mounts"`
	ImageID      string          `json:"image_id"`
	Path         string          `json:"path"`
	Args         []string        `json:"args"`
}

type runtimeReceipt struct {
	Service, ID, NetworkMode string
	StartedAt                time.Time
	RestartCount             int
	Networks                 []DockerNetwork
}

func (d *DockerRuntime) Verify(ctx context.Context, plan HTTPPlan) (string, error) {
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
	return d.verifyApplied(ctx, plan)
}

func (d *DockerRuntime) verifyApplied(ctx context.Context, plan HTTPPlan) (string, error) {
	services, err := d.planServices(plan)
	if err != nil {
		return "", err
	}
	args, err := d.composeArgs(d.overridePath(plan))
	if err != nil {
		return "", err
	}
	args = append(args, "ps", "--all", "--quiet")
	raw, err := d.execute(ctx, "list applied Compose services", dockerReadTimeout, append(args, services...)...)
	if err != nil {
		return "", err
	}
	ids := strings.Fields(string(raw))
	if len(ids) != len(services) {
		return "", errors.New("Compose qualification requires exactly one instance of every selected service")
	}
	daemonOS, err := d.execute(ctx, "identify Docker mount namespace", dockerReadTimeout, "info", "--format", "{{.OperatingSystem}}")
	if err != nil {
		return "", err
	}
	desktopMounts := strings.TrimSpace(string(daemonOS)) == "Docker Desktop"
	expectedIDs := map[string]bool{}
	for _, id := range ids {
		if !dockerContainerID.MatchString(id) || expectedIDs[id] {
			return "", errors.New("Compose returned invalid or duplicate container IDs")
		}
		expectedIDs[id] = true
	}
	slices.Sort(ids)
	format := runtimeInspectFormat(d.Setup.GatewayService)
	if plan.SHADi != nil {
		format = runtimeInspectFormat(d.Setup.GatewayService, materialSortedNames(plan.SHADi.Hosts)...)
	}
	args = append([]string{"container", "inspect", "--format", format}, ids...)
	raw, err = d.execute(ctx, "inspect applied Compose services", dockerReadTimeout, args...)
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
		var item runtimeInspection
		if err := decoder.Decode(&item); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return "", errors.New("Docker returned invalid selected qualification metadata")
		}
		if !expectedIDs[item.ID] || qualified[item.Service] || !slices.Contains(services, item.Service) {
			return "", errors.New("Docker returned unexpected or duplicate scoped containers")
		}
		delete(expectedIDs, item.ID)
		normalizeDesktopMounts(item.Mounts, desktopMounts)
		if err := d.verifyContainer(item, plan); err != nil {
			return "", fmt.Errorf("qualify service %s: %w", item.Service, err)
		}
		qualified[item.Service] = true
		qualifiedIDs[item.ID] = true
		if strings.HasPrefix(item.NetworkMode, "container:") {
			owner := strings.TrimPrefix(item.NetworkMode, "container:")
			if !dockerContainerID.MatchString(owner) || owner == item.ID {
				return "", errors.New("container has an invalid shared network namespace")
			}
			namespaceIDs[owner] = true
		}
		for i := range item.Networks {
			slices.Sort(item.Networks[i].Aliases)
			item.Networks[i].Aliases = slices.Compact(item.Networks[i].Aliases)
		}
		slices.SortFunc(item.Networks, func(a, b DockerNetwork) int { return strings.Compare(a.Name, b.Name) })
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
	args := append([]string{"container", "inspect", "--format", runtimeNamespaceFormat}, materialSortedNames(expected)...)
	raw, err := d.execute(ctx, "inspect shared network namespace", dockerReadTimeout, args...)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var receipts []runtimeReceipt
	for {
		var item runtimeInspection
		if err := decoder.Decode(&item); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, errors.New("Docker returned invalid shared namespace metadata")
		}
		if !expected[item.ID] || item.Project != d.Setup.Project || item.WorkingDir != d.Setup.ProjectDirectory || !runtimeServiceName(item.Service) || !strings.EqualFold(item.Oneoff, "false") || item.State != "running" || item.Running == nil || !*item.Running || item.Errored == nil || *item.Errored || item.StartedAt.IsZero() || item.RestartCount < 0 || item.NetworkMode == "" || strings.HasPrefix(item.NetworkMode, "container:") || len(item.Networks) == 0 {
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
		slices.SortFunc(item.Networks, func(a, b DockerNetwork) int { return strings.Compare(a.Name, b.Name) })
		receipts = append(receipts, runtimeReceipt{"namespace:" + item.Service, item.ID, item.NetworkMode, item.StartedAt, item.RestartCount, item.Networks})
	}
	if len(expected) != 0 {
		return nil, errors.New("Docker returned incomplete shared namespace metadata")
	}
	return receipts, nil
}

func (d *DockerRuntime) verifyContainer(item runtimeInspection, plan HTTPPlan) error {
	configFiles := make([]string, 0, len(d.Setup.Files)+1)
	for _, file := range d.Setup.Files {
		configFiles = append(configFiles, d.resolvePath(file))
	}
	configFiles = append(configFiles, d.overridePath(plan))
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
		want.Volumes = []VolumeMount{{Type: "bind", Source: filepath.Join(d.Setup.OutputDirectory, "generations", plan.Generation, "envoy"), Target: "/etc/envoy", ReadOnly: true}, {Type: "bind", Source: filepath.Join(d.Setup.OutputDirectory, "control"), Target: "/etc/ioc/control", ReadOnly: true}}
	}
	observed := map[string]string{}
	for _, setting := range item.Environment {
		key, value, ok := strings.Cut(setting, "=")
		if _, duplicate := observed[key]; !ok || duplicate || !slices.Contains(runtimeEnvironmentKeys, key) {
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
		want.Volumes = append(slices.Clone(want.Volumes), VolumeMount{Type: "bind", Source: startup.ScriptPath, Target: "/ioc-startup/start.sh", ReadOnly: true}, VolumeMount{Type: "bind", Source: startup.ControlDirectory, Target: "/etc/ioc/startup", ReadOnly: true})
	}
	return d.verifyMounts(item.Mounts, want.Volumes)
}

func runtimeValidateNetworks(networks []DockerNetwork) error {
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

func (d *DockerRuntime) verifyMounts(actual []runtimeMount, expected []VolumeMount) error {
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
			} else if runtimePathContains(want.Target, mount.Target) || runtimePathContains(mount.Target, want.Target) {
				return errors.New("container mount shadows protected generation content")
			}
		}
		if !matched && mount.Type == "bind" && (runtimePathContains(d.Setup.OutputDirectory, mount.Source) || runtimePathContains(mount.Source, d.Setup.OutputDirectory)) {
			return errors.New("container exposes installation content outside its scoped mounts")
		}
	}
	if len(found) != len(expected) {
		return errors.New("container is missing a protected generation mount")
	}
	return nil
}

func runtimePathContains(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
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

// The Docker process itself filters environment values. Neither complete Env,
// application arguments, health logs nor arbitrary labels leave that process.
func runtimeInspectFormat(gateway string, protectedServices ...string) string {
	var selected []string
	for _, key := range runtimeEnvironmentKeys {
		selected = append(selected, "(eq (index (split . \"=\") 0) "+strconv.Quote(key)+")")
	}
	format := `{"image_id":{{json .Image}},"id":{{json .Id}},"project":{{json (index .Config.Labels "com.docker.compose.project")}},"service":{{json (index .Config.Labels "com.docker.compose.service")}},"working_dir":{{json (index .Config.Labels "com.docker.compose.project.working_dir")}},"config_files":{{json (index .Config.Labels "com.docker.compose.project.config_files")}},"oneoff":{{json (index .Config.Labels "com.docker.compose.oneoff")}},"state":{{json .State.Status}},"running":{{json .State.Running}},"health":{{with (index .State "Health")}}{{json (index . "Status")}}{{else}}""{{end}},"errored":{{if .State.Error}}true{{else}}false{{end}},"started_at":{{json .State.StartedAt}},"restart_count":{{json .RestartCount}},"network_mode":{{json .HostConfig.NetworkMode}},"pid_mode":{{json .HostConfig.PidMode}},"startup_tmpfs":{{json (index .HostConfig.Tmpfs "/ioc-startup/process")}},"tmpfs_targets":[{{$firstTmpfs := true}}{{range $target, $options := .HostConfig.Tmpfs}}{{if $firstTmpfs}}{{$firstTmpfs = false}}{{else}},{{end}}{{json $target}}{{end}}],"networks":[{{$first := true}}{{range $name, $network := .NetworkSettings.Networks}}{{if $first}}{{$first = false}}{{else}},{{end}}{"name":{{json $name}},"network_id":{{json $network.NetworkID}},"endpoint_id":{{json $network.EndpointID}},"ip_address":{{json $network.IPAddress}},"global_ipv6_address":{{json $network.GlobalIPv6Address}},"aliases":{{json $network.Aliases}}}{{end}}],"environment":[{{$firstEnv := true}}{{range .Config.Env}}{{if or ` + strings.Join(selected, " ") + `}}{{if $firstEnv}}{{$firstEnv = false}}{{else}},{{end}}{{json .}}{{end}}{{end}}],"mounts":[{{range $i,$mount := .Mounts}}{{if $i}},{{end}}{"type":{{json $mount.Type}},"source":{{json $mount.Source}},"target":{{json $mount.Destination}},"rw":{{json $mount.RW}}}{{end}}],"path":{{if eq (index .Config.Labels "com.docker.compose.service") ` + strconv.Quote(gateway) + `}}{{json .Path}}{{else}}""{{end}},"args":{{if eq (index .Config.Labels "com.docker.compose.service") ` + strconv.Quote(gateway) + `}}{{json .Args}}{{else}}[]{{end}}}`
	if len(protectedServices) > 0 {
		original := `eq (index .Config.Labels "com.docker.compose.service") ` + strconv.Quote(gateway)
		terms := []string{"(" + original + ")"}
		for _, service := range protectedServices {
			terms = append(terms, `(eq (index .Config.Labels "com.docker.compose.service") `+strconv.Quote(service)+`)`)
		}
		format = strings.ReplaceAll(format, original, "or "+strings.Join(terms, " "))
	}
	return format
}

const runtimeNamespaceFormat = `{"id":{{json .Id}},"project":{{json (index .Config.Labels "com.docker.compose.project")}},"service":{{json (index .Config.Labels "com.docker.compose.service")}},"working_dir":{{json (index .Config.Labels "com.docker.compose.project.working_dir")}},"oneoff":{{json (index .Config.Labels "com.docker.compose.oneoff")}},"state":{{json .State.Status}},"running":{{json .State.Running}},"errored":{{if .State.Error}}true{{else}}false{{end}},"started_at":{{json .State.StartedAt}},"restart_count":{{json .RestartCount}},"network_mode":{{json .HostConfig.NetworkMode}},"networks":[{{$first := true}}{{range $name, $network := .NetworkSettings.Networks}}{{if $first}}{{$first = false}}{{else}},{{end}}{"name":{{json $name}},"network_id":{{json $network.NetworkID}},"endpoint_id":{{json $network.EndpointID}},"ip_address":{{json $network.IPAddress}},"global_ipv6_address":{{json $network.GlobalIPv6Address}},"aliases":{{json $network.Aliases}}}{{end}}]}`

func dockerStartupFor(plan HTTPPlan, service string) (DockerStartupFence, bool) {
	if plan.Replicas == nil {
		return DockerStartupFence{}, false
	}
	fence, ok := plan.Replicas.Startup[service]
	return fence, ok
}
