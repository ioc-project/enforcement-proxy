// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package native

import (
	"encoding/json"
	"errors"
)

type Binding struct {
	WorkloadRef string `json:"workload_ref"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Service     string `json:"service"`
	InstanceID  string `json:"instance_id,omitempty"`
	StartedAt   int64  `json:"started_at,omitempty"`
	Physical    string `json:"physical,omitempty"`
}

type Sandbox struct {
	ID, Name, Workspace, Phase string
	Labels                     map[string]string `json:"labels"`
	Annotations                map[string]string `json:"annotations"`
	MainProcessInstanceID      string            `json:"main_process_instance_id"`
	MainProcessStartedAt       int64             `json:"main_process_started_at_ms"`
	RestartCount               uint64            `json:"restart_count"`
	RestartPolicy              string            `json:"restart_policy"`
	PolicySource               string            `json:"policy_source"`
	Policy                     json.RawMessage   `json:"policy"`
	Revision                   uint64            `json:"revision"`
	Admission                  struct {
		State         string `json:"state"`
		PolicyVersion uint64 `json:"policy_version"`
	} `json:"configuration_admission"`
}

// Kubernetes label values are limited to 63 characters. The receipt retains
// the full generation hash; the native ownership label uses its bounded prefix.
func GenerationLabelValue(generation string) string {
	return generation[:min(len(generation), 63)]
}

func (s Sandbox) Owned(want Binding, owner, generation string) error {
	if !UUID.MatchString(s.ID) || s.ID != want.ID || s.Name != want.Name || s.Workspace != "default" || s.Labels[OwnerLabel] != owner || s.Labels[GenerationLabel] != GenerationLabelValue(generation) || s.Labels[WorkloadLabel] != want.Service {
		return errors.New("OpenShell sandbox ownership mismatch")
	}
	return nil
}
