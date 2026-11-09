// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// projectIdentity maps exact logical workload references onto an adapter's native
// deployment. Empty targets explicitly omit a routing-only caller. No ID, URL,
// display name or native sandbox UUID participates in this projection.
func (c DockerSetup) projectIdentity(ids IdentityConfig) (IdentityConfig, error) {
	if len(c.IdentityProjection) == 0 || len(ids.Workloads) == 0 {
		return ids, nil
	}
	if c.Adapter != "openshell" || len(c.IdentityProjection) != len(ids.Workloads) {
		return IdentityConfig{}, errors.New("identity projection must cover every declared workload")
	}
	projected := ids
	projected.Workloads = make([]WorkloadIdentity, 0, len(ids.Workloads))
	for _, item := range ids.Workloads {
		target, exists := c.IdentityProjection[item.Reference]
		platform, scope, err := parseWorkloadRef(item.Reference)
		if !exists || err != nil || platform != "docker" || scope != c.Project {
			return IdentityConfig{}, errors.New("identity projection requires exact scoped source references")
		}
		if target == "" {
			continue
		}
		platform, scope, err = parseWorkloadRef(target)
		if err != nil || platform != "docker" || scope != c.Project {
			return IdentityConfig{}, errors.New("identity projection requires exact scoped target references")
		}
		item.Reference = target
		projected.Workloads = append(projected.Workloads, item)
	}
	if len(projected.Workloads) == 0 {
		return IdentityConfig{}, errors.New("identity projection cannot omit every workload")
	}
	return projected, projected.Validate()
}

func boundedIdentityFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxIdentityBytes+1))
	if err != nil || len(raw) > maxIdentityBytes {
		return nil, errors.New("identity artifact unavailable or oversized")
	}
	return raw, nil
}

func (c DockerSetup) readIdentity() (IdentityConfig, error) {
	raw, err := boundedIdentityFile(c.IdentityFile)
	if err != nil {
		return IdentityConfig{}, errors.New("identity configuration unavailable")
	}
	ids, err := DecodeIdentity(strings.NewReader(string(raw)))
	if err != nil {
		return IdentityConfig{}, err
	}
	if c.IdentityReceipt == "" {
		return ids, nil
	}
	// The bootstrap receipt owns the identity and MAS outputs. External inputs
	// have no provisioning receipt and cannot overwrite this directory.
	receiptRaw, err := boundedIdentityFile(c.IdentityReceipt)
	if err != nil {
		return IdentityConfig{}, errors.New("owned identity receipt unavailable")
	}
	var fields map[string]json.RawMessage
	if strictJSON(receiptRaw, &fields) != nil {
		return IdentityConfig{}, errors.New("invalid owned identity receipt")
	}
	var version int
	var state, platform, scope, mas string
	var hashes map[string]string
	for name, output := range map[string]any{"version": &version, "state": &state, "platform": &platform, "scope": &scope, "mas_id": &mas, "artifact_hashes": &hashes} {
		if json.Unmarshal(fields[name], output) != nil {
			return IdentityConfig{}, errors.New("incomplete owned identity receipt")
		}
	}
	directory := filepath.Dir(c.IdentityReceipt)
	if version != 2 || state != "complete" || platform != "docker" || scope != c.Project || mas != ids.MASID || c.IdentityFile != filepath.Join(directory, "identities.json") {
		return IdentityConfig{}, errors.New("owned identity receipt does not match deployment")
	}
	for _, name := range []string{"identities.json", "mas-id"} {
		content := raw
		if name != "identities.json" {
			content, err = boundedIdentityFile(filepath.Join(directory, name))
			if err != nil {
				return IdentityConfig{}, errors.New("owned identity artifact unavailable")
			}
		}
		digest := sha256.Sum256(content)
		if hashes[name] != hex.EncodeToString(digest[:]) || name == "mas-id" && !slices.Equal(content, []byte(ids.MASID+"\n")) {
			return IdentityConfig{}, errors.New("owned identity artifact differs from provisioning receipt")
		}
	}
	return ids, nil
}
