// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package docker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker/inspection"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
)

const (
	ReadTimeout         = 3 * time.Second
	MaxOutput           = 4 * 1024 * 1024
	maxDockerContainers = 4096
)

// Runner is the read-command boundary. Implementations must honor context
// cancellation; production uses CommandRunner with bounded subprocess I/O.
type Runner interface {
	Run(context.Context, ...string) ([]byte, error)
}

// CommandRunner executes Docker directly, with no shell expansion, a
// three-second maximum lifetime, bounded stdout and discarded stderr.
type CommandRunner struct{}

func (CommandRunner) Run(ctx context.Context, args ...string) ([]byte, error) {
	if ctx == nil {
		return nil, errors.New("Docker command requires context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	commandCtx, cancel := context.WithTimeout(ctx, ReadTimeout)
	defer cancel()
	output := dockerCommandOutput{cancel: cancel}
	command := exec.CommandContext(commandCtx, "docker", args...)
	command.Stdout = &output
	command.Stderr = io.Discard
	command.WaitDelay = 100 * time.Millisecond
	err := command.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if output.exceeded {
		return nil, errors.New("Docker command output exceeds limit")
	}
	if commandCtx.Err() != nil {
		return nil, commandCtx.Err()
	}
	if err != nil {
		return nil, errors.New("Docker command failed")
	}
	return output.buffer.Bytes(), nil
}

type dockerCommandOutput struct {
	buffer   bytes.Buffer
	cancel   context.CancelFunc
	exceeded bool
}

func (output *dockerCommandOutput) Write(data []byte) (int, error) {
	remaining := MaxOutput - output.buffer.Len()
	if len(data) > remaining {
		output.exceeded = true
		output.cancel()
		return 0, errors.New("Docker command output exceeds limit")
	}
	return output.buffer.Write(data)
}

// Snapshot is complete scoped observation, not proof of caller admission,
// credential ownership, registry membership or physical workload qualification.
type Snapshot struct {
	Binding     declaration.Binding `json:"binding"`
	Workloads   []Workload          `json:"workloads"`
	Fingerprint string              `json:"fingerprint"`
}

type Workload struct {
	Reference  string      `json:"workload_ref"`
	OwnerUID   string      `json:"owner_uid"`
	Containers []Container `json:"containers"`
}

// Inventory joins exact declared Compose services to the actual engine.
// Replicas of each declared service must have consistent Compose provenance;
// different services may use different generation overlays. Unused services and
// one-off jobs never become bound workloads. The engine and
// its administrative labels are installation inputs, not application assertions.
func Inventory(ctx context.Context, runner Runner, scope declaration.Scope, config declaration.IdentityConfig) (Snapshot, error) {
	if ctx == nil || runner == nil {
		return Snapshot{}, errors.New("Docker inventory requires context and runner")
	}
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	if err := config.Validate(); err != nil {
		return Snapshot{}, err
	}
	if !declaration.ValidIdentity(scope.Installation) || scope.Platform != "docker" {
		return Snapshot{}, errors.New("Docker inventory requires installation and docker platform scope")
	}
	if _, _, err := declaration.ParseWorkloadRef("compose:" + scope.Owner + "/service:scope-check"); err != nil {
		return Snapshot{}, errors.New("Docker inventory requires an exact Compose project")
	}
	declared := make(map[string]bool, len(config.Workloads))
	for _, workload := range config.Workloads {
		platform, owner, _ := declaration.ParseWorkloadRef(workload.Reference)
		if platform != scope.Platform || owner != scope.Owner {
			return Snapshot{}, errors.New("declared workload is outside Docker inventory scope")
		}
		declared[workload.Reference] = true
	}
	ctx, cancel := context.WithTimeout(ctx, ReadTimeout)
	defer cancel()
	output, err := dockerRead(ctx, runner, "container", "ls", "--all", "--no-trunc", "--filter", "label=com.docker.compose.project="+scope.Owner, "--format", "{{.ID}}")
	if err != nil {
		return Snapshot{}, err
	}
	ids := strings.Fields(string(output))
	if len(ids) > maxDockerContainers {
		return Snapshot{}, errors.New("Docker inventory exceeds container limit")
	}
	expected := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !contract.ContainerID.MatchString(id) || expected[id] {
			return Snapshot{}, errors.New("Docker list returned invalid or duplicate container IDs")
		}
		expected[id] = true
	}
	slices.Sort(ids)
	var inspected []inspection.Record
	if len(ids) > 0 {
		args := append([]string{"container", "inspect", "--format", inspection.Projection}, ids...)
		output, err = dockerRead(ctx, runner, args...)
		if err != nil {
			return Snapshot{}, err
		}
		decoder := json.NewDecoder(bytes.NewReader(output))
		decoder.DisallowUnknownFields()
		for {
			var item inspection.Record
			if err := decoder.Decode(&item); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				return Snapshot{}, errors.New("Docker inspect returned malformed selected metadata")
			}
			if !expected[item.ID] {
				return Snapshot{}, errors.New("Docker inspect returned an unexpected or duplicate container ID")
			}
			delete(expected, item.ID)
			inspected = append(inspected, item)
		}
		if len(expected) != 0 {
			return Snapshot{}, errors.New("Docker inspect returned incomplete container inventory")
		}
	}
	groups := map[string]*Workload{}
	provenanceByService := map[string][2]string{}
	for _, item := range inspected {
		if err := validateDockerInspection(item, scope); err != nil {
			return Snapshot{}, err
		}
		reference := "compose:" + scope.Owner + "/service:" + item.Service
		if strings.EqualFold(item.Oneoff, "true") || !declared[reference] {
			continue
		}
		if groups[reference] == nil {
			provenanceByService[reference] = [2]string{item.WorkingDir, item.ConfigFiles}
			provenance, _ := json.Marshal([]string{scope.Installation, scope.Owner, item.Service, item.WorkingDir, item.ConfigFiles})
			digest := sha256.Sum256(provenance)
			groups[reference] = &Workload{Reference: reference, OwnerUID: "compose:" + hex.EncodeToString(digest[:])}
		} else if provenanceByService[reference] != [2]string{item.WorkingDir, item.ConfigFiles} {
			return Snapshot{}, errors.New("declared Compose service has ambiguous replica configuration provenance")
		}
		container := item.Container
		for i := range container.Networks {
			network := &container.Networks[i]
			// Normalize equivalent engine representations without retaining input aliases.
			network.Aliases = append([]string{}, network.Aliases...)
			slices.Sort(network.Aliases)
			network.Aliases = slices.Compact(network.Aliases)
		}
		slices.SortFunc(container.Networks, func(a, b Network) int { return strings.Compare(a.Name, b.Name) })
		groups[reference].Containers = append(groups[reference].Containers, container)
	}
	snapshot := Snapshot{Workloads: make([]Workload, 0, len(groups))}
	observed := make([]declaration.ObservedWorkload, 0, len(groups))
	for _, group := range groups {
		slices.SortFunc(group.Containers, func(a, b Container) int { return strings.Compare(a.ID, b.ID) })
		snapshot.Workloads = append(snapshot.Workloads, *group)
		observed = append(observed, declaration.ObservedWorkload{Reference: group.Reference, OwnerUID: group.OwnerUID})
	}
	slices.SortFunc(snapshot.Workloads, func(a, b Workload) int { return strings.Compare(a.Reference, b.Reference) })
	snapshot.Binding, err = declaration.Bind(config, scope, observed)
	if err != nil {
		return Snapshot{}, err
	}
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return Snapshot{}, errors.New("cannot encode Docker topology snapshot")
	}
	digest := sha256.Sum256(raw)
	snapshot.Fingerprint = hex.EncodeToString(digest[:])
	return snapshot, nil
}

func dockerRead(ctx context.Context, runner Runner, args ...string) ([]byte, error) {
	output, err := runner.Run(ctx, args...)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		// Runners and Docker stderr can contain arbitrary engine/application text.
		if errors.Is(err, context.Canceled) {
			return nil, context.Canceled
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, context.DeadlineExceeded
		}
		return nil, errors.New("Docker inventory command failed")
	}
	if len(output) > MaxOutput {
		return nil, errors.New("Docker inventory command output exceeds limit")
	}
	return output, nil
}

func validateDockerInspection(item inspection.Record, scope declaration.Scope) error {
	if item.Project != scope.Owner {
		return errors.New("Docker inspect returned a container outside the exact Compose project")
	}
	if _, _, err := declaration.ParseWorkloadRef("compose:" + item.Project + "/service:" + item.Service); err != nil {
		return errors.New("Docker inspect returned an invalid Compose service")
	}
	if !declaration.ValidIdentity(item.WorkingDir) || !declaration.ValidIdentity(item.ConfigFiles) {
		return errors.New("Docker inspect lacks Compose configuration provenance")
	}
	if !strings.EqualFold(item.Oneoff, "true") && !strings.EqualFold(item.Oneoff, "false") {
		return errors.New("Docker inspect lacks explicit Compose one-off status")
	}
	if item.Errored == nil || *item.Errored {
		return errors.New("Docker inspect reports missing or failed container state")
	}
	if !declaration.ValidIdentity(item.Name) || !slices.Contains([]string{"created", "restarting", "running", "removing", "paused", "exited", "dead"}, item.State) ||
		!slices.Contains([]string{"", "starting", "healthy", "unhealthy"}, item.Health) || item.Networks == nil {
		return errors.New("Docker inspect returned incomplete container state")
	}
	networks := map[string]bool{}
	for _, network := range item.Networks {
		if !declaration.ValidIdentity(network.Name) || networks[network.Name] {
			return errors.New("Docker inspect returned invalid or duplicate networks")
		}
		networks[network.Name] = true
		for _, address := range []string{network.IPAddress, network.GlobalIPv6Address} {
			if address != "" {
				if _, err := netip.ParseAddr(address); err != nil {
					return errors.New("Docker inspect returned an invalid network endpoint address")
				}
			}
		}
	}
	return nil
}

type Container = inspection.Container
type Network = inspection.Network
