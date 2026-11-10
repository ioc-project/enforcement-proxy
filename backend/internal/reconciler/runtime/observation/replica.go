// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package observation

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
)

const ProcessIdentityCommand = `set -eu; IFS= read -r h < /etc/hostname; IFS= read -r s < /proc/1/stat; n=$(/bin/readlink /proc/1/ns/pid); IFS= read -r u < /ioc-startup/process/nonce; printf '%s\n%s\n%s\n%s\n' "$h" "$s" "$n" "$u"`

type StartupReceipt struct{ Epoch, Generation, Hostname, Ticks, ContainerID, PIDNamespace, Nonce string }

func ReceiptLine(receipt StartupReceipt) string {
	return strings.Join([]string{receipt.Epoch, receipt.Generation, receipt.Hostname, receipt.Ticks, receipt.ContainerID, receipt.PIDNamespace, receipt.Nonce}, " ") + "\n"
}

func ParseStartupIdentity(raw []byte, id string) (StartupReceipt, error) {
	if len(raw) > 65536 || !contract.ContainerID.MatchString(id) {
		return StartupReceipt{}, errors.New("invalid physical startup observation")
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) != 4 {
		return StartupReceipt{}, errors.New("incomplete physical process observation")
	}
	hostname := lines[0]
	if !contract.Component(hostname) {
		return StartupReceipt{}, errors.New("physical startup hostname is invalid")
	}
	namespace := lines[2]
	nonce := lines[3]
	if !validReplicaProcessNonce(nonce) {
		return StartupReceipt{}, errors.New("physical process nonce is invalid")
	}
	if !validReplicaPIDNamespace(namespace) {
		return StartupReceipt{}, errors.New("physical PID namespace is invalid")
	}
	split := strings.LastIndex(lines[1], ") ")
	if split < 2 || !strings.HasPrefix(lines[1], "1 (") {
		return StartupReceipt{}, errors.New("PID 1 process metadata is invalid")
	}
	fields := strings.Fields(lines[1][split+2:])
	if len(fields) < 20 {
		return StartupReceipt{}, errors.New("PID 1 process metadata is incomplete")
	}
	ticks, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil || ticks == 0 {
		return StartupReceipt{}, errors.New("PID 1 start time is invalid")
	}
	return StartupReceipt{Hostname: hostname, Ticks: strconv.FormatUint(ticks, 10), ContainerID: id, PIDNamespace: namespace, Nonce: nonce}, nil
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

func DependencyRequirements(exp *planmodel.ReplicaExpansion) (map[string]string, error) {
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
		for target, dependency := range DependencyEdges(service) {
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
	for _, name := range contract.SortedNames(exp.Startup) {
		for target, dependency := range DependencyEdges(exp.Model.Services[name]) {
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

type DependencyObservation struct {
	ID, ImageID, NetworkMode, Path                      string
	Args                                                []string
	StartedAt                                           time.Time
	Project, Service, WorkingDir, Oneoff, State, Health string
	Running                                             bool
	ExitCode                                            int
	Errored                                             bool
}

const DependencyFormat = `{"ID":{{json .Id}},"ImageID":{{json .Image}},"NetworkMode":{{json .HostConfig.NetworkMode}},"Path":{{json .Path}},"Args":{{json .Args}},"StartedAt":{{json .State.StartedAt}},"Project":{{json (index .Config.Labels "com.docker.compose.project")}},"Service":{{json (index .Config.Labels "com.docker.compose.service")}},"WorkingDir":{{json (index .Config.Labels "com.docker.compose.project.working_dir")}},"Oneoff":{{json (index .Config.Labels "com.docker.compose.oneoff")}},"State":{{json .State.Status}},"Running":{{json .State.Running}},"Health":{{with (index .State "Health")}}{{json (index . "Status")}}{{else}}""{{end}},"ExitCode":{{json .State.ExitCode}},"Errored":{{if .State.Error}}true{{else}}false{{end}}}`

func DependencyEdges(service planmodel.ComposeService) map[string]planmodel.ComposeDependency {
	dependencies := map[string]planmodel.ComposeDependency{}
	for name, value := range service.DependsOn {
		dependencies[name] = value
	}
	if strings.HasPrefix(service.NetworkMode, "service:") {
		target := strings.TrimPrefix(service.NetworkMode, "service:")
		if _, exists := dependencies[target]; !exists {
			dependencies[target] = planmodel.ComposeDependency{Condition: "service_started"}
		}
	}
	return dependencies
}
