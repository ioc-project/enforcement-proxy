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
	"io"
	"net/netip"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	dockerReadTimeout   = 3 * time.Second
	maxDockerOutput     = 4 * 1024 * 1024
	maxDockerContainers = 4096
)

var dockerContainerID = regexp.MustCompile(`^[a-f0-9]{64}$`)

// DockerRunner is the read-command boundary. Implementations must honor context
// cancellation; production uses CommandDockerRunner with bounded subprocess I/O.
type DockerRunner interface {
	Run(context.Context, ...string) ([]byte, error)
}

// CommandDockerRunner executes Docker directly, with no shell expansion, a
// three-second maximum lifetime, bounded stdout and discarded stderr.
type CommandDockerRunner struct{}

func (CommandDockerRunner) Run(ctx context.Context, args ...string) ([]byte, error) {
	if ctx == nil {
		return nil, errors.New("Docker command requires context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	commandCtx, cancel := context.WithTimeout(ctx, dockerReadTimeout)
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
	remaining := maxDockerOutput - output.buffer.Len()
	if len(data) > remaining {
		output.exceeded = true
		output.cancel()
		return 0, errors.New("Docker command output exceeds limit")
	}
	return output.buffer.Write(data)
}

// DockerSnapshot is complete scoped observation, not proof of caller admission,
// credential ownership, registry membership or physical workload qualification.
type DockerSnapshot struct {
	Binding     Binding          `json:"binding"`
	Workloads   []DockerWorkload `json:"workloads"`
	Fingerprint string           `json:"fingerprint"`
}

type DockerWorkload struct {
	Reference  string            `json:"workload_ref"`
	OwnerUID   string            `json:"owner_uid"`
	Containers []DockerContainer `json:"containers"`
}

type DockerContainer struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	State    string          `json:"state"`
	Health   string          `json:"health"`
	Networks []DockerNetwork `json:"networks"`
}

type DockerNetwork struct {
	Name              string   `json:"name"`
	NetworkID         string   `json:"network_id"`
	EndpointID        string   `json:"endpoint_id"`
	IPAddress         string   `json:"ip_address"`
	GlobalIPv6Address string   `json:"global_ipv6_address"`
	Aliases           []string `json:"aliases"`
}

// Only these fields leave the Docker process. In particular, environment,
// complete labels, health logs and State.Error text are never requested.
const dockerInspectFormat = `{"id":{{json .Id}},"name":{{json .Name}},"state":{{json .State.Status}},"health":{{with (index .State "Health")}}{{json (index . "Status")}}{{else}}""{{end}},"errored":{{if .State.Error}}true{{else}}false{{end}},"project":{{json (index .Config.Labels "com.docker.compose.project")}},"service":{{json (index .Config.Labels "com.docker.compose.service")}},"working_dir":{{json (index .Config.Labels "com.docker.compose.project.working_dir")}},"config_files":{{json (index .Config.Labels "com.docker.compose.project.config_files")}},"oneoff":{{json (index .Config.Labels "com.docker.compose.oneoff")}},"networks":[{{$first := true}}{{range $name, $network := .NetworkSettings.Networks}}{{if $first}}{{$first = false}}{{else}},{{end}}{"name":{{json $name}},"network_id":{{json $network.NetworkID}},"endpoint_id":{{json $network.EndpointID}},"ip_address":{{json $network.IPAddress}},"global_ipv6_address":{{json $network.GlobalIPv6Address}},"aliases":{{json $network.Aliases}}}{{end}}]}`

type dockerInspection struct {
	DockerContainer
	Project     string `json:"project"`
	Service     string `json:"service"`
	WorkingDir  string `json:"working_dir"`
	ConfigFiles string `json:"config_files"`
	Oneoff      string `json:"oneoff"`
	Errored     *bool  `json:"errored"`
}

// DockerInventory joins exact declared Compose services to the actual engine.
// Replicas of each declared service must have consistent Compose provenance;
// different services may use different generation overlays. Unused services and
// one-off jobs never become bound workloads. The engine and
// its administrative labels are installation inputs, not application assertions.
func DockerInventory(ctx context.Context, runner DockerRunner, scope Scope, config IdentityConfig) (DockerSnapshot, error) {
	if ctx == nil || runner == nil {
		return DockerSnapshot{}, errors.New("Docker inventory requires context and runner")
	}
	if err := ctx.Err(); err != nil {
		return DockerSnapshot{}, err
	}
	if err := config.Validate(); err != nil {
		return DockerSnapshot{}, err
	}
	if !validIdentity(scope.Installation) || scope.Platform != "docker" {
		return DockerSnapshot{}, errors.New("Docker inventory requires installation and docker platform scope")
	}
	if _, _, err := parseWorkloadRef("compose:" + scope.Owner + "/service:scope-check"); err != nil {
		return DockerSnapshot{}, errors.New("Docker inventory requires an exact Compose project")
	}
	declared := make(map[string]bool, len(config.Workloads))
	for _, workload := range config.Workloads {
		platform, owner, _ := parseWorkloadRef(workload.Reference)
		if platform != scope.Platform || owner != scope.Owner {
			return DockerSnapshot{}, errors.New("declared workload is outside Docker inventory scope")
		}
		declared[workload.Reference] = true
	}
	ctx, cancel := context.WithTimeout(ctx, dockerReadTimeout)
	defer cancel()
	output, err := dockerRead(ctx, runner, "container", "ls", "--all", "--no-trunc", "--filter", "label=com.docker.compose.project="+scope.Owner, "--format", "{{.ID}}")
	if err != nil {
		return DockerSnapshot{}, err
	}
	ids := strings.Fields(string(output))
	if len(ids) > maxDockerContainers {
		return DockerSnapshot{}, errors.New("Docker inventory exceeds container limit")
	}
	expected := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !dockerContainerID.MatchString(id) || expected[id] {
			return DockerSnapshot{}, errors.New("Docker list returned invalid or duplicate container IDs")
		}
		expected[id] = true
	}
	slices.Sort(ids)
	var inspected []dockerInspection
	if len(ids) > 0 {
		args := append([]string{"container", "inspect", "--format", dockerInspectFormat}, ids...)
		output, err = dockerRead(ctx, runner, args...)
		if err != nil {
			return DockerSnapshot{}, err
		}
		decoder := json.NewDecoder(bytes.NewReader(output))
		decoder.DisallowUnknownFields()
		for {
			var item dockerInspection
			if err := decoder.Decode(&item); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				return DockerSnapshot{}, errors.New("Docker inspect returned malformed selected metadata")
			}
			if !expected[item.ID] {
				return DockerSnapshot{}, errors.New("Docker inspect returned an unexpected or duplicate container ID")
			}
			delete(expected, item.ID)
			inspected = append(inspected, item)
		}
		if len(expected) != 0 {
			return DockerSnapshot{}, errors.New("Docker inspect returned incomplete container inventory")
		}
	}
	groups := map[string]*DockerWorkload{}
	provenanceByService := map[string][2]string{}
	for _, item := range inspected {
		if err := validateDockerInspection(item, scope); err != nil {
			return DockerSnapshot{}, err
		}
		reference := "compose:" + scope.Owner + "/service:" + item.Service
		if strings.EqualFold(item.Oneoff, "true") || !declared[reference] {
			continue
		}
		if groups[reference] == nil {
			provenanceByService[reference] = [2]string{item.WorkingDir, item.ConfigFiles}
			provenance, _ := json.Marshal([]string{scope.Installation, scope.Owner, item.Service, item.WorkingDir, item.ConfigFiles})
			digest := sha256.Sum256(provenance)
			groups[reference] = &DockerWorkload{Reference: reference, OwnerUID: "compose:" + hex.EncodeToString(digest[:])}
		} else if provenanceByService[reference] != [2]string{item.WorkingDir, item.ConfigFiles} {
			return DockerSnapshot{}, errors.New("declared Compose service has ambiguous replica configuration provenance")
		}
		container := item.DockerContainer
		for i := range container.Networks {
			network := &container.Networks[i]
			// Normalize equivalent engine representations without retaining input aliases.
			network.Aliases = append([]string{}, network.Aliases...)
			slices.Sort(network.Aliases)
			network.Aliases = slices.Compact(network.Aliases)
		}
		slices.SortFunc(container.Networks, func(a, b DockerNetwork) int { return strings.Compare(a.Name, b.Name) })
		groups[reference].Containers = append(groups[reference].Containers, container)
	}
	snapshot := DockerSnapshot{Workloads: make([]DockerWorkload, 0, len(groups))}
	observed := make([]ObservedWorkload, 0, len(groups))
	for _, group := range groups {
		slices.SortFunc(group.Containers, func(a, b DockerContainer) int { return strings.Compare(a.ID, b.ID) })
		snapshot.Workloads = append(snapshot.Workloads, *group)
		observed = append(observed, ObservedWorkload{Reference: group.Reference, OwnerUID: group.OwnerUID})
	}
	slices.SortFunc(snapshot.Workloads, func(a, b DockerWorkload) int { return strings.Compare(a.Reference, b.Reference) })
	snapshot.Binding, err = Bind(config, scope, observed)
	if err != nil {
		return DockerSnapshot{}, err
	}
	if err := ctx.Err(); err != nil {
		return DockerSnapshot{}, err
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return DockerSnapshot{}, errors.New("cannot encode Docker topology snapshot")
	}
	digest := sha256.Sum256(raw)
	snapshot.Fingerprint = hex.EncodeToString(digest[:])
	return snapshot, nil
}

func dockerRead(ctx context.Context, runner DockerRunner, args ...string) ([]byte, error) {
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
	if len(output) > maxDockerOutput {
		return nil, errors.New("Docker inventory command output exceeds limit")
	}
	return output, nil
}

func validateDockerInspection(item dockerInspection, scope Scope) error {
	if item.Project != scope.Owner {
		return errors.New("Docker inspect returned a container outside the exact Compose project")
	}
	if _, _, err := parseWorkloadRef("compose:" + item.Project + "/service:" + item.Service); err != nil {
		return errors.New("Docker inspect returned an invalid Compose service")
	}
	if !validIdentity(item.WorkingDir) || !validIdentity(item.ConfigFiles) {
		return errors.New("Docker inspect lacks Compose configuration provenance")
	}
	if !strings.EqualFold(item.Oneoff, "true") && !strings.EqualFold(item.Oneoff, "false") {
		return errors.New("Docker inspect lacks explicit Compose one-off status")
	}
	if item.Errored == nil || *item.Errored {
		return errors.New("Docker inspect reports missing or failed container state")
	}
	if !validIdentity(item.Name) || !slices.Contains([]string{"created", "restarting", "running", "removing", "paused", "exited", "dead"}, item.State) ||
		!slices.Contains([]string{"", "starting", "healthy", "unhealthy"}, item.Health) || item.Networks == nil {
		return errors.New("Docker inspect returned incomplete container state")
	}
	networks := map[string]bool{}
	for _, network := range item.Networks {
		if !validIdentity(network.Name) || networks[network.Name] {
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
