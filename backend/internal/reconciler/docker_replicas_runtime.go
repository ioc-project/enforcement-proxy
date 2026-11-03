package reconciler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const replicaProcessIdentityCommand = `set -eu; IFS= read -r h < /etc/hostname; IFS= read -r s < /proc/1/stat; n=$(/bin/readlink /proc/1/ns/pid); IFS= read -r u < /ioc-startup/process/nonce; printf '%s\n%s\n%s\n%s\n' "$h" "$s" "$n" "$u"`

type DockerStartupReceipt struct{ Epoch, Generation, Hostname, Ticks, ContainerID, PIDNamespace, Nonce string }

func replicaReceiptLine(receipt DockerStartupReceipt) string {
	return strings.Join([]string{receipt.Epoch, receipt.Generation, receipt.Hostname, receipt.Ticks, receipt.ContainerID, receipt.PIDNamespace, receipt.Nonce}, " ") + "\n"
}
func ReplicaFenceProcess(path string, args []string) bool {
	return path == "/bin/sh" && slices.Equal(args, []string{"/ioc-startup/start.sh"})
}
func ReplicaFenceMounts(plan HTTPPlan, service string) []VolumeMount {
	if plan.Replicas == nil {
		return nil
	}
	fence, ok := plan.Replicas.Startup[service]
	if !ok {
		return nil
	}
	return []VolumeMount{{Type: "bind", Source: fence.ScriptPath, Target: "/ioc-startup/start.sh", ReadOnly: true}, {Type: "bind", Source: fence.ControlDirectory, Target: "/etc/ioc/startup", ReadOnly: true}}
}

func parseReplicaProcessIdentity(raw []byte, id string) (DockerStartupReceipt, error) {
	if len(raw) > 65536 || !dockerContainerID.MatchString(id) {
		return DockerStartupReceipt{}, errors.New("invalid physical startup observation")
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) != 4 {
		return DockerStartupReceipt{}, errors.New("incomplete physical process observation")
	}
	hostname := lines[0]
	if !materialComponent(hostname) {
		return DockerStartupReceipt{}, errors.New("physical startup hostname is invalid")
	}
	namespace := lines[2]
	nonce := lines[3]
	if !validReplicaProcessNonce(nonce) {
		return DockerStartupReceipt{}, errors.New("physical process nonce is invalid")
	}
	if !validReplicaPIDNamespace(namespace) {
		return DockerStartupReceipt{}, errors.New("physical PID namespace is invalid")
	}
	split := strings.LastIndex(lines[1], ") ")
	if split < 2 || !strings.HasPrefix(lines[1], "1 (") {
		return DockerStartupReceipt{}, errors.New("PID 1 process metadata is invalid")
	}
	fields := strings.Fields(lines[1][split+2:])
	if len(fields) < 20 {
		return DockerStartupReceipt{}, errors.New("PID 1 process metadata is incomplete")
	}
	ticks, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil || ticks == 0 {
		return DockerStartupReceipt{}, errors.New("PID 1 start time is invalid")
	}
	return DockerStartupReceipt{Hostname: hostname, Ticks: strconv.FormatUint(ticks, 10), ContainerID: id, PIDNamespace: namespace, Nonce: nonce}, nil
}

// The kernel link is independent of the hostname inherited by shared network
// namespaces. Canonical decimal inodes keep the protected receipt unambiguous.
func validReplicaPIDNamespace(value string) bool {
	if !strings.HasPrefix(value, "pid:[") || !strings.HasSuffix(value, "]") {
		return false
	}
	inode := strings.TrimSuffix(strings.TrimPrefix(value, "pid:["), "]")
	number, err := strconv.ParseUint(inode, 10, 64)
	return err == nil && number > 0 && strconv.FormatUint(number, 10) == inode
}

func validReplicaProcessNonce(value string) bool {
	if len(value) != 36 || value[14] != '4' || !strings.ContainsRune("89ab", rune(value[19])) {
		return false
	}
	for i, char := range value {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if char != '-' {
				return false
			}
		} else if !(char >= '0' && char <= '9' || char >= 'a' && char <= 'f') {
			return false
		}
	}
	return true
}

// StageReplicaFences releases only a fully scoped, generation-matched candidate.
// Renewal uses VerifyReplicaFences, which cannot write or refresh these receipts.
func (d *DockerRuntime) StageReplicaFences(ctx context.Context, plan HTTPPlan) error {
	if plan.Replicas == nil || len(plan.Replicas.Startup) == 0 {
		return errors.New("physical startup fences are required")
	}
	candidates, err := d.replicaCandidates(ctx, plan, false)
	if err != nil {
		return err
	}
	receipts := map[string]DockerStartupReceipt{}
	namespaces := map[string]bool{}
	for _, service := range materialSortedNames(candidates) {
		item := candidates[service]
		raw, err := d.execute(ctx, "read bound PID 1 startup metadata", dockerReadTimeout, "exec", item.ID, "/bin/sh", "-c", replicaProcessIdentityCommand)
		if err != nil {
			return err
		}
		receipt, err := parseReplicaProcessIdentity(raw, item.ID)
		if err != nil {
			return err
		}
		if namespaces[receipt.PIDNamespace] {
			return errors.New("startup candidates share a PID namespace")
		}
		namespaces[receipt.PIDNamespace] = true
		fence := plan.Replicas.Startup[service]
		receipt.Epoch = fence.Epoch
		receipt.Generation = plan.Generation
		receipts[service] = receipt
	}
	// Prove every physical candidate before releasing any process. Native MCP
	// application startup performs control discovery through its client IPC host;
	// receiver applications therefore cannot precede those client listeners.
	passive := map[string]bool{d.Setup.GatewayService: true}
	for service, workload := range plan.Workloads {
		if workload.Environment["MCP_SERVER_ID"] != "" {
			if plan.SHADi != nil {
				if _, host := plan.SHADi.Hosts[service]; host {
					continue
				}
			}
			passive[service] = true
		}
	}
	stages := []map[string]bool{passive}
	if plan.SHADi != nil {
		servers, clients, receivers := map[string]bool{}, map[string]bool{}, map[string]bool{}
		for service, host := range plan.SHADi.Hosts {
			switch host.Role {
			case "server":
				servers[service] = true
			case "client":
				clients[service] = true
			case "http-executor":
				receivers[service], receivers[host.Workload] = true, true
			}
		}
		stages = append(stages, servers, clients, receivers)
	}
	// Validate every planned phase before publishing even the first grant.
	for _, stage := range stages {
		for service := range stage {
			if _, exists := receipts[service]; !exists {
				return errors.New("startup readiness phase has no qualified physical member")
			}
		}
	}
	released := map[string]bool{}
	for _, stage := range stages {
		selected := map[string]bool{}
		for _, service := range materialSortedNames(stage) {
			if released[service] {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := d.publishReplicaReady(plan.Replicas.Startup[service], receipts[service]); err != nil {
				return err
			}
			released[service], selected[service] = true, true
		}
		if len(selected) > 0 {
			if err := d.waitReceiverStage(ctx, plan, selected, receipts); err != nil {
				return err
			}
		}
	}

	for _, service := range materialSortedNames(receipts) {
		if released[service] {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := d.publishReplicaReady(plan.Replicas.Startup[service], receipts[service]); err != nil {
			return err
		}
	}
	return nil
}

func (d *DockerRuntime) waitReceiverStage(ctx context.Context, plan HTTPPlan, selected map[string]bool, receipts map[string]DockerStartupReceipt) error {
	deadline := time.NewTimer(180 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		candidates, err := d.replicaCandidates(ctx, plan, false)
		if err != nil {
			return err
		}
		healthy := true
		for service := range selected {
			item, exists := candidates[service]
			if !exists || item.ID != receipts[service].ContainerID {
				return errors.New("receiver changed during staged startup")
			}
			healthy = healthy && item.Health == "healthy"
		}
		if healthy {
			for _, service := range materialSortedNames(selected) {
				expected := receipts[service]
				raw, err := d.execute(ctx, "verify staged receiver PID 1", dockerReadTimeout, "exec", expected.ContainerID, "/bin/sh", "-c", replicaProcessIdentityCommand)
				if err != nil {
					return err
				}
				actual, err := parseReplicaProcessIdentity(raw, expected.ContainerID)
				if err != nil || actual.Hostname != expected.Hostname || actual.Ticks != expected.Ticks || actual.PIDNamespace != expected.PIDNamespace || actual.Nonce != expected.Nonce {
					return errors.New("receiver restarted before sender release")
				}
			}
			return ctx.Err()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errors.New("adapter receivers and passive backends did not become healthy before sender startup")
		case <-ticker.C:
		}
	}
}
func (d *DockerRuntime) VerifyReplicaFences(ctx context.Context, plan HTTPPlan) error {
	if plan.Replicas == nil || len(plan.Replicas.Startup) == 0 {
		return errors.New("physical startup fences are required")
	}
	candidates, err := d.replicaCandidates(ctx, plan, true)
	if err != nil {
		return err
	}
	for _, service := range materialSortedNames(candidates) {
		item := candidates[service]
		raw, err := d.execute(ctx, "verify bound PID 1 startup metadata", dockerReadTimeout, "exec", item.ID, "/bin/sh", "-c", replicaProcessIdentityCommand)
		if err != nil {
			return err
		}
		observed, err := parseReplicaProcessIdentity(raw, item.ID)
		if err != nil {
			return err
		}
		fence := plan.Replicas.Startup[service]
		observed.Epoch = fence.Epoch
		observed.Generation = plan.Generation
		ready, err := d.readReplicaReady(fence)
		if err != nil || string(ready) != replicaReceiptLine(observed) {
			return errors.New("physical container changed since startup qualification")
		}
	}
	requirements, err := replicaAdmissionDependencyRequirements(plan.Replicas, d.Setup.GatewayService)
	if err != nil {
		return err
	}
	if len(requirements) > 0 {
		if err := d.verifyReplicaDependencies(ctx, plan, requirements); err != nil {
			return err
		}
	}
	return nil
}
func (d *DockerRuntime) WaitReplicaHealthy(ctx context.Context, plan HTTPPlan) error {
	deadline := time.NewTimer(180 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := d.replicaCandidates(ctx, plan, true); err == nil {
			return d.VerifyReplicaFences(ctx, plan)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errors.New("qualified replica generation did not become healthy")
		case <-ticker.C:
		}
	}
}

func (d *DockerRuntime) replicaCandidates(ctx context.Context, plan HTTPPlan, healthy bool) (map[string]runtimeInspection, error) {
	if plan.Replicas == nil || len(plan.Replicas.Startup) == 0 {
		return nil, errors.New("physical startup plan is absent")
	}
	services := materialSortedNames(plan.Replicas.Startup)
	args, err := d.composeArgs(d.overridePath(plan))
	if err != nil {
		return nil, err
	}
	args = append(args, "ps", "--all", "--quiet")
	raw, err := d.execute(ctx, "list startup-fenced services", dockerReadTimeout, append(args, services...)...)
	if err != nil {
		return nil, err
	}
	ids := strings.Fields(string(raw))
	if len(ids) != len(services) {
		return nil, errors.New("physical generation has the wrong replica count")
	}
	expected := map[string]bool{}
	for _, id := range ids {
		if !dockerContainerID.MatchString(id) || expected[id] {
			return nil, errors.New("invalid or duplicate physical instance ID")
		}
		expected[id] = true
	}
	daemonOS, err := d.execute(ctx, "identify startup mount namespace", dockerReadTimeout, "info", "--format", "{{.OperatingSystem}}")
	if err != nil {
		return nil, err
	}
	desktopMounts := strings.TrimSpace(string(daemonOS)) == "Docker Desktop"
	slices.Sort(ids)
	format := runtimeInspectFormat(d.Setup.GatewayService, services...)
	raw, err = d.execute(ctx, "inspect startup-fenced generation", dockerReadTimeout, append([]string{"container", "inspect", "--format", format}, ids...)...)
	if err != nil {
		return nil, err
	}
	candidates := map[string]runtimeInspection{}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	for {
		var item runtimeInspection
		if err := decoder.Decode(&item); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, errors.New("invalid physical startup metadata")
		}
		if !expected[item.ID] || candidates[item.Service].ID != "" {
			return nil, errors.New("physical startup inventory has an unexpected instance")
		}
		if _, ok := plan.Replicas.Startup[item.Service]; !ok {
			return nil, errors.New("physical startup instance is outside desired scope")
		}
		delete(expected, item.ID)
		// Docker Desktop reports bind sources in its daemon-side /host_mnt view.
		for i, mount := range item.Mounts {
			if desktopMounts && mount.Type == "bind" && strings.HasPrefix(mount.Source, "/host_mnt/") {
				item.Mounts[i].Source = strings.TrimPrefix(mount.Source, "/host_mnt")
			}
		}
		if err := d.validateReplicaCandidate(item, plan, healthy); err != nil {
			return nil, err
		}
		candidates[item.Service] = item
	}
	if len(expected) != 0 || len(candidates) != len(services) {
		return nil, errors.New("physical startup inventory is incomplete")
	}
	return candidates, nil
}

func (d *DockerRuntime) validateReplicaCandidate(item runtimeInspection, plan HTTPPlan, healthy bool) error {
	files := append(slices.Clone(d.Setup.Files), d.overridePath(plan))
	if item.Project != d.Setup.Project || item.WorkingDir != d.Setup.ProjectDirectory || !slices.Equal(strings.Split(item.ConfigFiles, ","), files) || !strings.EqualFold(item.Oneoff, "false") {
		return errors.New("startup candidate has conflicting Compose provenance")
	}
	if item.State != "running" || item.Running == nil || !*item.Running || item.Errored == nil || *item.Errored || item.StartedAt.IsZero() || item.RestartCount < 0 || item.NetworkMode == "" || healthy && item.Health != "healthy" {
		return errors.New("startup candidate is not running in its required state")
	}
	if item.PIDMode == nil || *item.PIDMode != "" {
		return errors.New("startup candidate requires a private PID namespace")
	}
	if err := verifyReplicaProcessTmpfs(item); err != nil {
		return err
	}
	if !ReplicaFenceProcess(item.Path, item.Args) {
		return errors.New("candidate does not use the qualified immutable startup fence")
	}
	if item.ImageID == "" || item.ImageID != plan.Replicas.Model.Services[item.Service].ImageID {
		return errors.New("candidate image differs from the resolved immutable artifact")
	}
	want := plan.Workloads[item.Service]
	if item.Service == d.Setup.GatewayService {
		if plan.SHADi != nil {
			want = plan.SHADi.Verifier
		} else {
			want.Volumes = []VolumeMount{{Type: "bind", Source: filepath.Join(d.Setup.OutputDirectory, "generations", plan.Generation, "envoy"), Target: "/etc/envoy", ReadOnly: true}, {Type: "bind", Source: filepath.Join(d.Setup.OutputDirectory, "control"), Target: "/etc/ioc/control", ReadOnly: true}}
		}
	}
	protected := []VolumeMount{}
	for _, mount := range want.Volumes {
		if mount.Type == "bind" && mount.ReadOnly {
			protected = append(protected, mount)
		}
	}
	protected = append(protected, ReplicaFenceMounts(plan, item.Service)...)
	if err := d.verifyMounts(item.Mounts, protected); err != nil {
		return err
	}
	observed := map[string]string{}
	for _, entry := range item.Environment {
		key, value, ok := strings.Cut(entry, "=")
		if !ok || observed[key] != "" {
			return errors.New("invalid candidate identity envelope")
		}
		observed[key] = value
	}
	for key, value := range want.Environment {
		if observed[key] != value {
			return errors.New("candidate identity differs from the declared generation")
		}
	}
	if want.Environment["AGENT_ID"] != "" && observed["MCP_SERVER_ID"] != "" || want.Environment["MCP_SERVER_ID"] != "" && observed["AGENT_ID"] != "" {
		return errors.New("candidate has conflicting identity kinds")
	}
	return runtimeValidateNetworks(item.Networks)
}

// The nonce publication directory is a daemon-created, container-private tmpfs,
// separate from both owner mounts and the controller's read-only grant directory.
func verifyReplicaProcessTmpfs(item runtimeInspection) error {
	if item.StartupTmpfs == nil || *item.StartupTmpfs != replicaProcessTmpfsOptions {
		return errors.New("startup nonce requires the qualified private tmpfs")
	}
	found := false
	for _, target := range item.TmpfsTargets {
		if target == replicaProcessDirectory {
			if found {
				return errors.New("duplicate startup nonce tmpfs")
			}
			found = true
			continue
		}
		for _, reserved := range []string{"/ioc-startup", "/etc/ioc/startup", "/etc/hostname", "/proc"} {
			if runtimePathContains(target, reserved) || runtimePathContains(reserved, target) {
				return errors.New("tmpfs shadows a protected startup identity source")
			}
		}
	}
	if !found {
		return errors.New("startup nonce private tmpfs is missing")
	}
	// Docker exposes --tmpfs in HostConfig.Tmpfs, often omitting it from
	// .Mounts. That authoritative declaration above proves a private tmpfs;
	// any additional bind/volume at its target or procfs source is rejected.
	for _, mount := range item.Mounts {
		for _, reserved := range []string{replicaProcessDirectory, "/proc", "/etc/hostname"} {
			if runtimePathContains(mount.Target, reserved) || runtimePathContains(reserved, mount.Target) {
				return errors.New("container mount shadows a startup identity source")
			}
		}
	}

	return nil
}

func (d *DockerRuntime) publishReplicaReady(fence DockerStartupFence, receipt DockerStartupReceipt) error {
	if fence.Epoch != receipt.Epoch || fence.Generation != receipt.Generation || !runtimeServiceName(fence.Service) || !materialComponent(fence.Generation) {
		return errors.New("invalid scoped startup receipt")
	}
	root, err := os.OpenRoot(d.Setup.OutputDirectory)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, dir := range []string{"control", "control/startup", "control/startup/" + fence.Service} {
		if err := materialDirectory(root, dir, 0755); err != nil {
			return err
		}
	}
	directory := filepath.Join("control", "startup", fence.Service)
	relative := filepath.Join(directory, "ready")
	temporary := filepath.Join(directory, ".ready-pending")
	if _, err := root.Lstat(temporary); err == nil {
		if err := root.Remove(temporary); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	file, err := root.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer root.Remove(temporary)
	_, writeErr := io.WriteString(file, replicaReceiptLine(receipt))
	if writeErr == nil {
		writeErr = file.Sync()
	}
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	if err := root.Rename(temporary, relative); err != nil {
		return err
	}
	return materialSyncDirectory(root, directory)
}
func (d *DockerRuntime) readReplicaReady(fence DockerStartupFence) ([]byte, error) {
	expected := filepath.Join(d.Setup.OutputDirectory, "control", "startup", fence.Service)
	if expected != fence.ControlDirectory || !runtimeServiceName(fence.Service) {
		return nil, errors.New("startup control path escapes its service scope")
	}
	root, err := os.OpenRoot(d.Setup.OutputDirectory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	file, err := root.Open(filepath.Join("control", "startup", fence.Service, "ready"))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, 4097))
	if err != nil || len(raw) > 4096 {
		return nil, fmt.Errorf("startup receipt exceeds its bound")
	}
	return raw, nil
}

// Journal delivery is best effort. Remove only the adapter's own startup edge
// to its configured journal endpoint from ongoing admission qualification. An
// application/transport dependency reaching that same service remains required.
// Initial staging still qualifies the complete dependency graph.
func replicaAdmissionDependencyRequirements(exp *ReplicaExpansion, gatewayName string) (map[string]string, error) {
	if exp == nil {
		return nil, errors.New("physical generation dependencies are absent")
	}
	gateway, exists := exp.Model.Services[gatewayName]
	if !exists {
		return nil, errors.New("adapter service is absent")
	}
	journal := gateway.JournalOnlyDependency
	if journal == "" || gateway.NetworkMode == "service:"+journal {
		return replicaDependencyRequirements(exp)
	}
	if _, declared := gateway.DependsOn[journal]; !declared {
		return replicaDependencyRequirements(exp)
	}
	next := *exp
	next.Model = exp.Model
	next.Model.Services = make(map[string]ComposeService, len(exp.Model.Services))
	for name, service := range exp.Model.Services {
		next.Model.Services[name] = service
	}
	gateway = cloneComposeService(gateway)
	delete(gateway.DependsOn, journal)
	next.Model.Services[gatewayName] = gateway
	return replicaDependencyRequirements(&next)
}

// Compute the role before the model's environment allowlist removes endpoint
// settings. Retain only a service hostname, never endpoint credentials or values.
func replicaJournalOnlyDependency(service ComposeService) string {
	journal := replicaEndpointHost(service.Environment["AUDIT_JOURNAL_ADDRESS"])
	if !runtimeServiceName(journal) {
		return ""
	}
	for key, value := range service.Environment {
		if !strings.HasPrefix(key, "AUDIT_JOURNAL_") && replicaEndpointHost(value) == journal {
			return ""
		}
	}
	return journal
}

func replicaEndpointHost(value string) string {
	if host, _, err := net.SplitHostPort(value); err == nil {
		return host
	}
	if endpoint, err := url.Parse(value); err == nil && endpoint.Hostname() != "" {
		return endpoint.Hostname()
	}
	return ""
}

func replicaDependencyRequirements(exp *ReplicaExpansion) (map[string]string, error) {
	if exp == nil {
		return nil, errors.New("physical generation dependencies are absent")
	}
	requirements := map[string]string{}
	visiting := map[string]bool{}
	done := map[string]bool{}
	disabled := map[string]bool{}
	for _, name := range exp.OriginalServices {
		disabled[name] = true
	}
	var visit func(string) error
	visit = func(name string) error {
		if _, fenced := exp.Startup[name]; fenced {
			return errors.New("an infrastructure dependency requires a fenced application")
		}
		if disabled[name] {
			return errors.New("dependency refers to a disabled original service")
		}
		if visiting[name] {
			return errors.New("Compose infrastructure dependency cycle")
		}
		if done[name] {
			return nil
		}
		service, ok := exp.Model.Services[name]
		if !ok {
			return errors.New("Compose dependency service is absent")
		}
		visiting[name] = true
		for target, dependency := range replicaDependencyEdges(service) {
			if _, ok := exp.Model.Services[target]; !ok {
				if dependency.Required != nil && !*dependency.Required {
					continue
				}
				return errors.New("required Compose dependency is absent")
			}
			if err := mergeReplicaDependencyCondition(requirements, target, dependency.Condition); err != nil {
				return err
			}
			if err := visit(target); err != nil {
				return err
			}
		}
		visiting[name] = false
		done[name] = true
		return nil
	}
	for _, name := range materialSortedNames(exp.Startup) {
		for target, dependency := range replicaDependencyEdges(exp.Model.Services[name]) {
			if _, fenced := exp.Startup[target]; fenced {
				continue
			}
			if _, ok := exp.Model.Services[target]; !ok {
				if dependency.Required != nil && !*dependency.Required {
					continue
				}
				return nil, errors.New("required Compose dependency is absent")
			}
			if err := mergeReplicaDependencyCondition(requirements, target, dependency.Condition); err != nil {
				return nil, err
			}
			if err := visit(target); err != nil {
				return nil, err
			}
		}
	}
	return requirements, nil
}
func mergeReplicaDependencyCondition(requirements map[string]string, target, condition string) error {
	if condition == "" {
		condition = "service_started"
	}
	if condition != "service_started" && condition != "service_healthy" && condition != "service_completed_successfully" {
		return errors.New("unsupported Compose dependency condition")
	}
	previous := requirements[target]
	if previous == "" || previous == "service_started" {
		requirements[target] = condition
		return nil
	}
	if condition == "service_started" || condition == previous {
		return nil
	}
	return errors.New("conflicting Compose dependency lifecycle requirements")
}

type replicaDependencyObservation struct {
	ID, ImageID, NetworkMode, Path                      string
	Args                                                []string
	StartedAt                                           time.Time
	Project, Service, WorkingDir, Oneoff, State, Health string
	Running                                             bool
	ExitCode                                            int
	Errored                                             bool
}

const replicaDependencyFormat = `{"ID":{{json .Id}},"ImageID":{{json .Image}},"NetworkMode":{{json .HostConfig.NetworkMode}},"Path":{{json .Path}},"Args":{{json .Args}},"StartedAt":{{json .State.StartedAt}},"Project":{{json (index .Config.Labels "com.docker.compose.project")}},"Service":{{json (index .Config.Labels "com.docker.compose.service")}},"WorkingDir":{{json (index .Config.Labels "com.docker.compose.project.working_dir")}},"Oneoff":{{json (index .Config.Labels "com.docker.compose.oneoff")}},"State":{{json .State.Status}},"Running":{{json .State.Running}},"Health":{{with (index .State "Health")}}{{json (index . "Status")}}{{else}}""{{end}},"ExitCode":{{json .State.ExitCode}},"Errored":{{if .State.Error}}true{{else}}false{{end}}}`

// EnsureReplicaDependencies prepares existing infrastructure before any blocked
// application is staged. It never follows a dependency back into fenced scope,
// starts a disabled original, builds an image, or broadens to project-wide up.
func (d *DockerRuntime) EnsureReplicaDependencies(ctx context.Context, plan HTTPPlan) error {
	requirements, err := replicaDependencyRequirements(plan.Replicas)
	if err != nil {
		return err
	}
	if len(requirements) == 0 {
		return nil
	}
	order := []string{}
	visited := map[string]bool{}
	var visit func(string)
	visit = func(name string) {
		if visited[name] {
			return
		}
		visited[name] = true
		for _, target := range materialSortedNames(replicaDependencyEdges(plan.Replicas.Model.Services[name])) {
			if _, needed := requirements[target]; needed {
				visit(target)
			}
		}
		order = append(order, name)
	}
	for _, name := range materialSortedNames(requirements) {
		visit(name)
	}
	timer := time.NewTimer(180 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for _, name := range order {
		args, err := d.composeArgs(d.overridePath(plan))
		if err != nil {
			return err
		}
		args = append(args, "up", "-d", "--no-deps", "--no-build", "--pull", "never", name)
		if _, err := d.execute(ctx, "prepare scoped infrastructure dependency", 210*time.Second, args...); err != nil {
			return err
		}
		one := map[string]string{name: requirements[name]}
		for {
			if err := d.verifyReplicaDependencies(ctx, plan, one); err == nil {
				break
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
				return errors.New("scoped infrastructure dependencies did not become ready")
			case <-ticker.C:
			}
		}
	}
	return d.verifyReplicaDependencies(ctx, plan, requirements)
}
func (d *DockerRuntime) verifyReplicaDependencies(ctx context.Context, plan HTTPPlan, requirements map[string]string) error {
	names := materialSortedNames(requirements)
	args, err := d.composeArgs(d.overridePath(plan))
	if err != nil {
		return err
	}
	args = append(args, "ps", "--all", "--quiet")
	raw, err := d.execute(ctx, "list scoped infrastructure dependencies", dockerReadTimeout, append(args, names...)...)
	if err != nil {
		return err
	}
	ids := strings.Fields(string(raw))
	expected := map[string]bool{}
	for _, id := range ids {
		if !dockerContainerID.MatchString(id) || expected[id] {
			return errors.New("invalid infrastructure instance inventory")
		}
		expected[id] = true
	}
	if len(ids) == 0 {
		return errors.New("infrastructure instance inventory is empty")
	}
	raw, err = d.execute(ctx, "inspect scoped infrastructure dependencies", dockerReadTimeout, append([]string{"container", "inspect", "--format", replicaDependencyFormat}, ids...)...)
	if err != nil {
		return err
	}
	observed := map[string]int{}
	observations := map[string][]replicaDependencyObservation{}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	for {
		var item replicaDependencyObservation
		if err := decoder.Decode(&item); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return errors.New("invalid infrastructure lifecycle metadata")
		}
		condition, declared := requirements[item.Service]
		if !declared || !expected[item.ID] || item.Project != d.Setup.Project || item.WorkingDir != d.Setup.ProjectDirectory || !strings.EqualFold(item.Oneoff, "false") || item.Errored || item.StartedAt.IsZero() {
			return errors.New("infrastructure instance is outside selected scope")
		}
		delete(expected, item.ID)
		ready := false
		switch condition {
		case "service_completed_successfully":
			ready = item.State == "exited" && item.ExitCode == 0
		case "service_healthy":
			ready = item.Running && item.State == "running" && item.Health == "healthy"
		case "service_started":
			ready = item.Running && item.State == "running"
		}
		if !ready {
			return errors.New("infrastructure dependency has not reached its declared state")
		}
		expectedService := plan.Replicas.Model.Services[item.Service]
		if expectedService.ImageID == "" || item.ImageID != expectedService.ImageID {
			return errors.New("infrastructure image differs from qualified artifact")
		}
		argv, err := serviceCommand(expectedService)
		if err != nil || item.Path != argv[0] || !slices.Equal(item.Args, argv[1:]) {
			return errors.New("infrastructure command differs from declared integration")
		}
		observations[item.Service] = append(observations[item.Service], item)
		observed[item.Service]++
	}
	if len(expected) != 0 {
		return errors.New("incomplete infrastructure observation")
	}
	for name := range requirements {
		count, err := replicaCount(plan.Replicas.Model.Services[name])
		if err != nil || observed[name] != count {
			return errors.New("infrastructure replica inventory differs from deployment")
		}
	}
	for name, items := range observations {
		mode := plan.Replicas.Model.Services[name].NetworkMode
		if !strings.HasPrefix(mode, "service:") {
			continue
		}
		ownerName := strings.TrimPrefix(mode, "service:")
		owners := observations[ownerName]
		if len(owners) == 0 {
			continue
		}
		if len(owners) != 1 {
			return errors.New("shared namespace owner must have one physical instance")
		}
		for _, item := range items {
			if item.NetworkMode != "container:"+owners[0].ID || item.StartedAt.IsZero() || owners[0].StartedAt.IsZero() || item.StartedAt.Before(owners[0].StartedAt) {
				return errors.New("completed namespace integration predates its actual namespace owner")
			}
		}
	}
	return nil
}

func replicaDependencyEdges(service ComposeService) map[string]ComposeDependency {
	dependencies := map[string]ComposeDependency{}
	for name, value := range service.DependsOn {
		dependencies[name] = value
	}
	if strings.HasPrefix(service.NetworkMode, "service:") {
		target := strings.TrimPrefix(service.NetworkMode, "service:")
		if _, exists := dependencies[target]; !exists {
			dependencies[target] = ComposeDependency{Condition: "service_started"}
		}
	}
	return dependencies
}
