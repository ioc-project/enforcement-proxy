// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package plan

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan/startup"
	"gopkg.in/yaml.v3"
)

// ReplicaExpansion is internal physical association produced only after the
// original public canonical identity document has passed strict validation.
// It never adds an independently declared logical member or a synthetic ID.
// Changing the startup protocol must invalidate active desired input before
// new immutable scripts or readiness receipts can be installed.
const DockerStartupIntegrationRevision = "posix-pidns-nonce-v4-source-inheritance"

const ReplicaProcessDirectory = "/ioc-startup/process"

const ReplicaProcessTmpfsOptions = "rw,nosuid,nodev,noexec,size=4096,mode=1777"

type ReplicaExpansion struct {
	ComposeFiles     []string
	EnvoyContainment *DockerEnvoyContainment
	Model            ComposeModel
	ReplicaSources   map[string]string
	HostSources      map[string]string
	Slots            map[string][]ReplicaSlot
	Startup          map[string]DockerStartupFence
	Services         map[string]map[string]any
	Files            map[string][]byte
	OriginalServices []string
	Volumes          map[string]any
}

type ReplicaSlot struct {
	Service, Original string
	Index             int
}

type ReplicaOptions struct {
	ComposeFiles                                                    []string
	Bootstrap, Installation, Epoch, OutputDirectory, GatewayService string
	EnvoyContainment                                                bool
	GatewayHost                                                     string
	EnvoyTrustedIngressPeers                                        map[string][]string
}

func validateReplicaStartupMountSources(service ComposeService) error {
	targets := []string{}
	for _, mount := range service.Volumes {
		targets = append(targets, mount.Target)
	}
	for _, mount := range service.Tmpfs {
		target, _, _ := strings.Cut(mount, ":")
		targets = append(targets, target)
	}
	for _, target := range targets {
		for _, reserved := range []string{"/ioc-startup", "/etc/ioc/startup", "/etc/hostname", "/proc"} {
			if contract.PathContains(target, reserved) || contract.PathContains(reserved, target) {
				return errors.New("owner mount shadows a protected startup identity source")
			}
		}
	}
	return nil
}

func replicaServiceName(installation, original string, index int) string {
	return "ioc-" + contract.ShortHash(installation + "|" + original)[:12] + "-" + strconv.Itoa(index+1)
}

func ReplicaCount(service ComposeService) (int, error) {
	count := 1
	if service.Scale != nil {
		count = *service.Scale
	}
	if service.Deploy.Replicas != nil {
		if service.Scale != nil && *service.Scale != *service.Deploy.Replicas {
			return 0, errors.New("conflicting Compose replica counts")
		}
		count = *service.Deploy.Replicas
	}
	if count < 1 || count > 128 {
		return 0, errors.New("declared workload requires between one and 128 desired replicas")
	}
	return count, nil
}

func cloneComposeService(original ComposeService) ComposeService {
	next := original
	next.Environment = map[string]string{}
	for key, value := range original.Environment {
		next.Environment[key] = value
	}
	next.Volumes = slices.Clone(original.Volumes)
	next.Tmpfs = slices.Clone(original.Tmpfs)
	next.Networks = map[string]ComposeNetwork{}
	for key, value := range original.Networks {
		value.Aliases = slices.Clone(value.Aliases)
		next.Networks[key] = value
	}
	next.DependsOn = map[string]ComposeDependency{}
	for key, value := range original.DependsOn {
		next.DependsOn[key] = value
	}
	return next
}

func ServiceCommand(service ComposeService) ([]string, error) {
	argv := append(slices.Clone(service.Entrypoint), service.Command...)
	if len(argv) == 0 || len(argv) > 128 {
		return nil, errors.New("qualified startup requires the actual image entrypoint and command")
	}
	total := 0
	for _, argument := range argv {
		total += len(argument)
		if strings.ContainsRune(argument, 0) || len(argument) > 65536 {
			return nil, errors.New("invalid startup argument")
		}
	}
	if argv[0] == "" || total > 256*1024 {
		return nil, errors.New("invalid or oversized startup command")
	}
	return argv, nil
}

// ExpandDockerReplicas preserves the public logical declarations. Named clone
// services are internal physical slots and inherit application configuration
// directly from the owner's Compose files, including protected env_file values.
func ExpandDockerReplicas(ids declaration.IdentityConfig, model ComposeModel, opts ReplicaOptions) (*ReplicaExpansion, error) {
	if err := ids.Validate(); err != nil {
		return nil, err
	}
	if opts.Bootstrap != "posix" || !contract.Component(opts.Installation) || opts.Epoch == "" || !contract.ServiceName(opts.GatewayService) {
		return nil, errors.New("explicit qualified posix bootstrap and installation scope required")
	}
	exp := &ReplicaExpansion{Model: ComposeModel{Name: model.Name, Services: map[string]ComposeService{}, Networks: map[string]ComposeNetworkDefinition{}}, ReplicaSources: map[string]string{}, HostSources: map[string]string{}, Slots: map[string][]ReplicaSlot{}, Startup: map[string]DockerStartupFence{}, Services: map[string]map[string]any{}, Files: map[string][]byte{}, Volumes: map[string]any{}}
	for name, service := range model.Services {
		exp.Model.Services[name] = cloneComposeService(service)
	}
	for name, definition := range model.Networks {
		exp.Model.Networks[name] = definition
	}
	owners := map[string]int{}
	hostOwners := map[string]string{}
	for _, identity := range ids.Workloads {
		platform, project, err := declaration.ParseWorkloadRef(identity.Reference)
		if err != nil || platform != "docker" || project != model.Name {
			return nil, errors.New("replica reference is outside the declared project")
		}
		name := strings.SplitN(identity.Reference, "/service:", 2)[1]
		original, ok := model.Services[name]
		if !ok {
			return nil, errors.New("replica owner service is absent")
		}
		count, err := ReplicaCount(original)
		if err != nil {
			return nil, err
		}
		if count > 1 && original.NetworkMode != "" && !opts.EnvoyContainment {
			return nil, errors.New("scaled workloads require independent replica namespaces; a shared external network namespace is unsupported")
		}
		if count > 1 && replicaStaticAddress(original) {
			return nil, errors.New("scaled workloads cannot retain fixed IP addresses; independent replica endpoints are required")
		}
		owners[name] = count
		for _, setting := range []string{"SHADI_HOST_SERVICE", "SHADI_RECEIVER_SERVICE", "SHADI_MCP_HOST_SERVICE"} {
			if host := original.Environment[setting]; host != "" {
				if !contract.ServiceName(host) || host == name || host == opts.GatewayService {
					return nil, errors.New("invalid scoped trusted host association")
				}
				if prior, exists := hostOwners[host]; exists && prior != name {
					return nil, errors.New("trusted host belongs to multiple logical workloads")
				}
				if _, ok := model.Services[host]; !ok {
					return nil, errors.New("trusted host service is absent")
				}
				hostOwners[host] = name
			}
		}
	}
	if gateway, exists := model.Services[opts.GatewayService]; exists {
		count, err := ReplicaCount(gateway)
		if err != nil || count != 1 {
			return nil, errors.New("one adapter gateway instance is required per MAS")
		}
	}
	for host, owner := range hostOwners {
		service := model.Services[host]
		if owners[owner] > 1 && service.NetworkMode != "" && service.NetworkMode != "service:"+owner {
			return nil, errors.New("scaled trusted hosts require their own replica workload namespace")
		}
		if owners[owner] > 1 && replicaStaticAddress(service) {
			return nil, errors.New("scaled trusted hosts cannot retain fixed IP addresses")
		}

		if service.Scale != nil || service.Deploy.Replicas != nil {
			count, err := ReplicaCount(service)
			if err != nil || count != owners[owner] {
				return nil, errors.New("trusted host replicas must match their declared application owner")
			}
		}
	}
	if _, exists := owners[opts.GatewayService]; exists {
		return nil, errors.New("adapter component cannot independently claim an application identity")
	}
	for host := range hostOwners {
		if _, exists := owners[host]; exists {
			return nil, errors.New("trusted host cannot claim an independent application identity")
		}
	}
	// Build the complete slot map before rewiring dependencies or shared IPC.
	for _, original := range contract.SortedNames(owners) {
		count := owners[original]
		for index := 0; index < count; index++ {
			service := original
			if count > 1 || opts.EnvoyContainment {
				service = replicaServiceName(opts.Installation, original, index)
				if _, collision := model.Services[service]; collision {
					return nil, errors.New("managed replica service name collision")
				}
				exp.ReplicaSources[service] = original
			}
			exp.Slots[original] = append(exp.Slots[original], ReplicaSlot{Service: service, Original: original, Index: index})
		}
		if count > 1 || opts.EnvoyContainment {
			exp.OriginalServices = append(exp.OriginalServices, original)
		}
	}
	for _, host := range contract.SortedNames(hostOwners) {
		owner := hostOwners[host]
		for _, appSlot := range exp.Slots[owner] {
			service := host
			if len(exp.Slots[owner]) > 1 {
				service = replicaServiceName(opts.Installation, host, appSlot.Index)
				if _, collision := model.Services[service]; collision {
					return nil, errors.New("managed host replica service name collision")
				}
				exp.HostSources[service] = host
			}
			exp.Slots[host] = append(exp.Slots[host], ReplicaSlot{Service: service, Original: host, Index: appSlot.Index})
		}
		if len(exp.Slots[owner]) > 1 {
			exp.OriginalServices = append(exp.OriginalServices, host)
		}
	}
	all := map[string][]ReplicaSlot{}
	for name, slots := range exp.Slots {
		all[name] = slots
	}
	all[opts.GatewayService] = []ReplicaSlot{{Service: opts.GatewayService, Original: opts.GatewayService, Index: 0}}
	ipc := map[string]map[int]map[string]string{}
	for original, slots := range exp.Slots {
		if _, app := owners[original]; !app {
			continue
		}
		ipc[original] = map[int]map[string]string{}
		for _, slot := range slots {
			ipc[original][slot.Index] = map[string]string{}

			for _, volume := range model.Services[original].Volumes {
				if volume.Type == "volume" && (volume.Target == "/run/host" || volume.Target == "/run/mcp") {
					name := "ioc-ipc-" + contract.ShortHash(opts.Installation + "|" + original + "|" + strconv.Itoa(slot.Index) + "|" + volume.Source)[:20]
					ipc[original][slot.Index][volume.Source] = name
					exp.Volumes[name] = map[string]any{"driver": "local", "driver_opts": map[string]string{"type": "tmpfs", "device": "tmpfs", "o": "uid=65532,gid=65532,mode=1777"}}
				}
			}
		}
	}
	for _, original := range contract.SortedNames(all) {
		base, exists := model.Services[original]
		if !exists {
			return nil, errors.New("selected adapter service is absent")
		}
		for _, slot := range all[original] {
			next := cloneComposeService(base)
			if err := validateReplicaStartupMountSources(next); err != nil {
				return nil, err
			}
			one := 1
			next.Scale = &one
			next.Deploy.Replicas = &one
			if next.ImageID == "" || !strings.HasPrefix(next.ImageID, "sha256:") || len(next.ImageID) != 71 {
				return nil, errors.New("selected service requires actual resolved image metadata")
			}
			argv, err := ServiceCommand(next)
			if err != nil {
				return nil, err
			}
			spec := map[string]any{"scale": 1, "deploy": map[string]any{"replicas": 1}, "image": next.ImageID, "hostname": ""}
			if slot.Service != original {
				spec["extends"] = map[string]any{"service": original}
				spec["container_name"] = model.Name + "-" + slot.Service
				next.ContainerName = model.Name + "-" + slot.Service
				next.Networks = replicaNetworks(next.Networks, original, next.NetworkMode)
				if next.NetworkMode == "" {
					spec["networks"] = next.Networks
				}
				if slot.Index > 0 {
					spec["ports"] = composeReplace{Value: []any{}}
				}
			}
			owner := original
			if parent, host := hostOwners[original]; host {
				owner = parent
			}
			private := ipc[owner][slot.Index]
			privateMounts := []VolumeMount{}
			for i, mount := range next.Volumes {
				if source := private[mount.Source]; source != "" {
					mount.Source = source
					next.Volumes[i] = mount
					privateMounts = append(privateMounts, mount)
				}
			}

			if base.NativePathsResolved {
				envFiles := base.EnvFiles
				if envFiles == nil {
					envFiles = []json.RawMessage{}
				}
				spec["env_file"] = composeReplace{Value: envFiles}
				labelFiles := base.LabelFiles
				if labelFiles == nil {
					labelFiles = []string{}
				}
				spec["label_file"] = composeReplace{Value: labelFiles}
				mounts := []any{}
				for _, raw := range base.NativeVolumes {
					var mount map[string]any
					if err := json.Unmarshal(raw, &mount); err != nil {
						return nil, errors.New("invalid normalized owner mount")
					}
					for _, replacement := range privateMounts {
						if mount["target"] == replacement.Target {
							mount["source"] = replacement.Source
						}
					}
					mounts = append(mounts, mount)
				}
				// Use the full normalized mount list so relative source paths
				// retain native project-directory semantics and all mount options.
				spec["volumes"] = mounts
			} else if len(privateMounts) > 0 {
				spec["volumes"] = privateMounts
			}

			controlledEnv := map[string]string{}
			if _, app := owners[original]; app {
				for _, setting := range []string{"SHADI_HOST_SERVICE", "SHADI_RECEIVER_SERVICE", "SHADI_MCP_HOST_SERVICE"} {
					if host := base.Environment[setting]; host != "" {
						cloned := exp.Slots[host][slot.Index].Service
						next.Environment[setting] = cloned
						controlledEnv[setting] = cloned
					}
				}
			} else if hostOwners[original] != "" {
				// Logical transport aliases/DIDs stay stable across the owning replicas;
				// physical certificate SANs and startup receipts remain distinct.
				alias := base.Environment["SHADI_LOCAL_AGENT"]
				if alias == "" {
					alias = original
				}
				next.Environment["SHADI_LOCAL_AGENT"] = alias
				controlledEnv["SHADI_LOCAL_AGENT"] = alias
				if raw := next.Environment["HOST_EXECUTOR_URL"]; raw != "" {
					rewritten, err := replicaExecutorURL(raw, owner, exp.Slots[owner][slot.Index].Service)
					if err != nil {
						return nil, err
					}
					next.Environment["HOST_EXECUTOR_URL"] = rewritten
					controlledEnv["HOST_EXECUTOR_URL"] = rewritten
				}
			}
			if len(controlledEnv) > 0 {
				spec["environment"] = controlledEnv
			}
			dependencies := map[string]ComposeDependency{}
			for target, dependency := range base.DependsOn {
				slots, managed := all[target]
				if !managed {
					dependencies[target] = dependency
					continue
				}
				dependency.Condition = "service_started"
				for _, targetSlot := range slots {
					if targetSlot.Service != slot.Service {
						dependencies[targetSlot.Service] = dependency
					}
				}
			}
			if strings.HasPrefix(next.NetworkMode, "service:") {
				target := strings.TrimPrefix(next.NetworkMode, "service:")
				if slots, ok := all[target]; ok {
					index := slot.Index
					if index >= len(slots) {
						index = 0
					}
					next.NetworkMode = "service:" + slots[index].Service
					spec["network_mode"] = next.NetworkMode
				}
			}
			next.DependsOn = dependencies
			spec["depends_on"] = composeReplace{Value: dependencies}
			exp.Model.Services[slot.Service] = next
			exp.Services[slot.Service] = spec
			exp.Startup[slot.Service] = DockerStartupFence{Service: slot.Service, Epoch: opts.Epoch, Argv: argv}
		}
		if len(all[original]) > 1 || opts.EnvoyContainment && owners[original] > 0 {
			exp.Services[original] = map[string]any{"scale": 0, "deploy": map[string]any{"replicas": 0}, "profiles": composeReplace{Value: []string{"ioc-original-disabled"}}}
		}
	}
	disabled := map[string]bool{}
	for _, name := range exp.OriginalServices {
		disabled[name] = true
	}
	for name, service := range model.Services {
		if service.ImageID == "" || disabled[name] {
			continue
		}
		if _, managed := exp.Services[name]; !managed {
			exp.Services[name] = map[string]any{"image": service.ImageID}
		}
	}
	if opts.EnvoyContainment {
		if err := prepareDockerEnvoyContainment(exp, model, opts); err != nil {
			return nil, err
		}
	}
	if err := prepareReplicaInheritance(exp, opts.ComposeFiles); err != nil {
		return nil, err
	}
	slices.Sort(exp.OriginalServices)
	return exp, nil
}

func replicaNetworks(original map[string]ComposeNetwork, alias, networkMode string) map[string]ComposeNetwork {
	if networkMode != "" {
		return original
	}
	next := map[string]ComposeNetwork{}
	for name, network := range original {
		network.Aliases = append(slices.Clone(network.Aliases), alias)
		slices.Sort(network.Aliases)
		network.Aliases = slices.Compact(network.Aliases)
		next[name] = network
	}
	if len(next) == 0 {
		next["default"] = ComposeNetwork{Aliases: []string{alias}}
	}
	return next
}

// composeReplace preserves the Compose override tag while emitting the same
// controller-owned artifact path. It avoids inherited ports/dependency lists.
type composeReplace struct{ Value any }

func (value composeReplace) MarshalYAML() (any, error) {
	node := &yaml.Node{}
	plain, err := normalizedComposeValue(value.Value)
	if err != nil {
		return nil, err
	}
	if err := node.Encode(plain); err != nil {
		return nil, err
	}
	node.Tag = "!override"
	return node, nil
}

func replicaExecutorURL(raw, original, physical string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Hostname() != original || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("trusted executor must select its exact declared application owner")
	}
	port := u.Port()
	u.Host = physical
	if port != "" {
		u.Host += ":" + port
	}
	return u.String(), nil
}

// MergeReplicaOverride adds only generated component/slot plumbing to the
// renderer's complete adapter override. Secret environment remains inherited
// from original Compose/env files, never copied into this artifact.
func MergeReplicaOverride(plan HTTPPlan, exp *ReplicaExpansion, outputDirectory string) ([]byte, error) {
	if exp == nil || len(exp.Startup) == 0 || !contract.Component(plan.Generation) || !filepath.IsAbs(outputDirectory) || filepath.Clean(outputDirectory) != outputDirectory {
		return nil, errors.New("complete replica generation and absolute output required")
	}
	var root map[string]any
	if json.Unmarshal(plan.ComposeOverride, &root) != nil {
		return nil, errors.New("adapter override must contain an object")
	}
	services, ok := root["services"].(map[string]any)
	if !ok {
		return nil, errors.New("adapter override lacks services")
	}
	for _, name := range contract.SortedNames(exp.Services) {
		recipe := exp.Services[name]
		combined := map[string]any{}
		for key, value := range recipe {
			combined[key] = value
		}
		generated, _ := services[name].(map[string]any)
		for key, value := range generated {
			switch key {
			case "environment":
				values := map[string]any{}
				switch prior := combined[key].(type) {
				case map[string]string:
					for k, v := range prior {
						values[k] = v
					}
				case map[string]any:
					for k, v := range prior {
						values[k] = v
					}
				}
				if next, ok := value.(map[string]any); ok {
					for k, v := range next {
						values[k] = v
					}
				}
				combined[key] = values
			case "volumes":
				mounts := []any{}
				switch prior := combined[key].(type) {
				case []VolumeMount:
					for _, mount := range prior {
						mounts = append(mounts, mount)
					}
				case []any:
					mounts = append(mounts, prior...)
				}
				if next, ok := value.([]any); ok {
					mounts = mergeReplicaMounts(mounts, next...)
				}
				combined[key] = mounts
			default:
				combined[key] = value
			}
		}
		if workload, exists := plan.Workloads[name]; exists {
			if controlled, ok := recipe["environment"].(map[string]string); ok {
				if workload.Environment == nil {
					workload.Environment = map[string]string{}
				}
				for key, value := range controlled {
					workload.Environment[key] = value
				}
				plan.Workloads[name] = workload
			}
		}
		services[name] = combined
	}
	for _, name := range contract.SortedNames(exp.Startup) {
		fence := exp.Startup[name]
		fence.Generation = plan.Generation
		fence.ScriptPath = filepath.Join(outputDirectory, "generations", plan.Generation, "startup", name, "start.sh")
		fence.ControlDirectory = filepath.Join(outputDirectory, "control", "startup", name)
		script, err := startup.Script(fence)
		if err != nil {
			return nil, err
		}
		exp.Files[filepath.ToSlash(filepath.Join("startup", name, "start.sh"))] = script
		exp.Startup[name] = fence
		service, ok := services[name].(map[string]any)
		if !ok {
			return nil, errors.New("selected startup service lacks its component recipe")
		}
		// Adapter readiness belongs to the generated setup. Application
		// readiness remains the owner's image/Compose probe, validated before apply.
		var health []string
		if _, application := plan.Workloads[name]; !application {
			if plan.SHADi != nil {
				health = []string{"CMD", "/ioc-shadi-verifier", "--healthcheck"}
			} else {
				health = []string{"CMD", "/usr/local/bin/envoy", "--mode", "validate", "-c", "/etc/envoy/envoy.yaml"}
			}
		} else if plan.SHADi != nil {
			if _, host := plan.SHADi.Hosts[name]; host {
				health = []string{"CMD-SHELL", "test -f /tmp/ready"}
			}
		}
		if health != nil {
			service["healthcheck"] = map[string]any{"test": composeReplace{Value: health}, "disable": false, "interval": "1s", "timeout": "3s", "retries": 20, "start_period": "5s"}
		}
		service["entrypoint"] = composeReplace{Value: []string{"/bin/sh", "/ioc-startup/start.sh"}}
		service["tmpfs"] = []string{ReplicaProcessDirectory + ":" + ReplicaProcessTmpfsOptions}
		service["command"] = composeReplace{Value: []string{}}
		volumes := []any{}
		switch prior := service["volumes"].(type) {
		case []any:
			volumes = append(volumes, prior...)
		case []VolumeMount:
			for _, m := range prior {
				volumes = append(volumes, m)
			}
		}
		volumes = mergeReplicaMounts(volumes, VolumeMount{Type: "bind", Source: fence.ScriptPath, Target: "/ioc-startup/start.sh", ReadOnly: true}, VolumeMount{Type: "bind", Source: fence.ControlDirectory, Target: "/etc/ioc/startup", ReadOnly: true})
		if exp.Model.Services[name].NativePathsResolved {
			service["volumes"] = composeReplace{Value: volumes}
		} else {
			service["volumes"] = volumes
		}
	}
	if len(exp.Volumes) > 0 {
		volumes, _ := root["volumes"].(map[string]any)
		if volumes == nil {
			volumes = map[string]any{}
		}
		for name, value := range exp.Volumes {
			if _, collision := volumes[name]; collision {
				return nil, errors.New("generated IPC volume collision")
			}
			volumes[name] = value
		}
		root["volumes"] = volumes
	}
	// External extends references can name Compose's implicit default network.
	// Declare it explicitly before Compose validates the merged physical services.
	for _, service := range exp.Model.Services {
		if _, usesDefault := service.Networks["default"]; usesDefault {
			networks, _ := root["networks"].(map[string]any)
			if networks == nil {
				networks = map[string]any{}
			}
			if _, exists := networks["default"]; !exists {
				networks["default"] = map[string]any{}
			}
			root["networks"] = networks
			break
		}
	}
	if exp.EnvoyContainment != nil {
		networks, _ := root["networks"].(map[string]any)
		if networks == nil {
			networks = map[string]any{}
		}
		for name, definition := range exp.EnvoyContainment.Networks {
			networks[name] = definition
		}
		root["networks"] = networks
	}
	plain, err := normalizedComposeValue(root)
	if err != nil {
		return nil, err
	}
	return yaml.Marshal(plain)
}

func normalizedComposeValue(value any) (any, error) {
	switch item := value.(type) {
	case composeReplace:
		return item, nil
	case map[string]any:
		result := map[string]any{}
		for key, value := range item {
			plain, err := normalizedComposeValue(value)
			if err != nil {
				return nil, err
			}
			result[key] = plain
		}
		return result, nil
	case []any:
		result := make([]any, len(item))
		for i, value := range item {
			plain, err := normalizedComposeValue(value)
			if err != nil {
				return nil, err
			}
			result[i] = plain
		}
		return result, nil
	default:
		raw, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		var result any
		if err := json.Unmarshal(raw, &result); err != nil {
			return nil, err
		}
		return result, nil
	}
}

func replicaStaticAddress(service ComposeService) bool {
	for _, network := range service.Networks {
		if network.IPv4Address != "" || network.IPv6Address != "" {
			return true
		}
	}
	return false
}

type DockerStartupFence = startup.Fence

// ReplicaComposeArtifact identifies reference-only native inheritance fragments.
func ReplicaComposeArtifact(name string) bool {
	if len(name) != len("replica-source-000.yaml") || !strings.HasPrefix(name, "replica-source-") || !strings.HasSuffix(name, ".yaml") {
		return false
	}
	for _, c := range name[len("replica-source-") : len("replica-source-")+3] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// Compose resolves extends before merging -f inputs. Give each native source
// its own reference-only fragment, in source order, then apply our controls last.
// Reading only the service keys prevents resolved owner values entering artifacts.
func prepareReplicaInheritance(exp *ReplicaExpansion, sources []string) error {
	if len(sources) == 0 {
		return nil
	} // Pure model callers do not publish native Compose input.
	if len(sources) > 999 {
		return errors.New("too many native Compose sources")
	}
	inherited := map[string]bool{}
	for index, source := range sources {
		if !filepath.IsAbs(source) || filepath.Clean(source) != source {
			return errors.New("absolute native Compose source required")
		}
		raw, err := os.ReadFile(source)
		if err != nil {
			return fmt.Errorf("read native Compose source: %w", err)
		}
		var document struct {
			Services map[string]yaml.Node `yaml:"services"`
			Include  yaml.Node            `yaml:"include"`
		}
		if yaml.Unmarshal(raw, &document) != nil {
			return errors.New("invalid native Compose source")
		}
		if document.Include.Kind != 0 {
			return errors.New("native Compose include is unsupported for physical replica inheritance; declare selected services in the scoped Compose files")
		}
		services := map[string]any{}
		for physical, original := range exp.ReplicaSources {
			if _, exists := document.Services[original]; exists {
				services[physical] = map[string]any{"extends": map[string]string{"file": source, "service": original}}
				inherited[physical] = true
			}
		}
		for physical, original := range exp.HostSources {
			if _, exists := document.Services[original]; exists {
				services[physical] = map[string]any{"extends": map[string]string{"file": source, "service": original}}
				inherited[physical] = true
			}
		}
		name := fmt.Sprintf("replica-source-%03d.yaml", index)
		exp.Files[name], err = yaml.Marshal(map[string]any{"services": services})
		if err != nil {
			return err
		}
		exp.ComposeFiles = append(exp.ComposeFiles, name)
	}
	for physical := range exp.ReplicaSources {
		if !inherited[physical] {
			return errors.New("physical workload lacks an authoritative native Compose source")
		}
		delete(exp.Services[physical], "extends")
	}
	for physical := range exp.HostSources {
		if !inherited[physical] {
			return errors.New("physical host lacks an authoritative native Compose source")
		}
		delete(exp.Services[physical], "extends")
	}
	return nil
}

// Compose merges volume entries by container target. Preserve that behavior when
// the final path-corrected list replaces the inherited source fragments.
func mergeReplicaMounts(prior []any, next ...any) []any {
	target := func(value any) string {
		switch mount := value.(type) {
		case VolumeMount:
			return mount.Target
		case map[string]any:
			name, _ := mount["target"].(string)
			return name
		}
		return ""
	}
	for _, mount := range next {
		found := false
		if name := target(mount); name != "" {
			for index, existing := range prior {
				if target(existing) == name {
					prior[index] = mount
					found = true
					break
				}
			}
		}
		if !found {
			prior = append(prior, mount)
		}
	}
	return prior
}
