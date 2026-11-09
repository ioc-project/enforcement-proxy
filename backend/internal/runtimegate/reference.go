// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtimegate

import "errors"

// Checker is sampled before a decision and before releasing its resulting allow.
type Checker interface{ Check() error }

// Reference is embedded in an immutable generated adapter configuration.
// Exactly one protected control source is selected.
type Reference struct {
	Path       string            `json:"path,omitempty"`
	Epoch      string            `json:"epoch,omitempty"`
	Generation string            `json:"generation,omitempty"`
	Kubernetes *KubernetesConfig `json:"kubernetes,omitempty"`
}

func (r Reference) New() (Checker, error) {
	if r.Kubernetes != nil {
		if r.Path != "" || r.Epoch != "" || r.Generation != "" {
			return nil, errors.New("activation must select one control source")
		}
		return NewKubernetes(*r.Kubernetes)
	}
	return NewFile(r.Path, r.Epoch, r.Generation)
}
