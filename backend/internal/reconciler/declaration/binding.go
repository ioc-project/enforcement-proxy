// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package declaration

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Scope identifies the platform access boundary, not a CFN workspace UUID.
type Scope struct {
	Installation string `json:"installation"`
	Platform     string `json:"platform"`
	Owner        string `json:"owner"` // Compose project or Kubernetes namespace.
}

// ObservedWorkload describes a logical owner from trusted platform inventory.
// Replicas belong to this owner, not separate declarations with duplicate IDs.
type ObservedWorkload struct {
	Reference string
	OwnerUID  string
}

type BoundWorkload struct {
	Reference   string            `json:"workload_ref"`
	OwnerUID    string            `json:"owner_uid"`
	Kind        ResourceKind      `json:"kind"`
	ID          string            `json:"id,omitempty"`
	AgentIDs    map[string]string `json:"agent_ids,omitempty"`
	Environment map[string]string `json:"environment"`
}

// Binding is a logical association only and never proves CFN membership.
// Activation separately requires physical platform/credential qualification and
// acknowledged applied generations; the owner remains responsible for CFN IDs.
type Binding struct {
	Scope            Scope           `json:"scope"`
	Workspace        string          `json:"workspace"`
	MASID            string          `json:"mas_id"`
	IdentityRevision string          `json:"identity_revision"`
	Workloads        []BoundWorkload `json:"workloads"`
	Fingerprint      string          `json:"fingerprint,omitempty"`
}

// Bind joins only exact local workload references. Neither CFN record names nor
// runtime endpoints are used to infer logical IDs. A failed join returns no usable
// partial binding; successful output is an independent snapshot of the inputs.
func Bind(config IdentityConfig, scope Scope, inventory []ObservedWorkload) (Binding, error) {
	revision, err := config.Revision()
	if err != nil {
		return Binding{}, err
	}
	if !ValidIdentity(scope.Installation) || !ValidIdentity(scope.Owner) ||
		(scope.Platform != "docker" && scope.Platform != "kubernetes") {
		return Binding{}, errors.New("binding requires an explicit installation, platform and owner scope")
	}
	observed := make(map[string][]ObservedWorkload, len(inventory))
	for _, workload := range inventory {
		observed[workload.Reference] = append(observed[workload.Reference], workload)
	}
	bound := Binding{Scope: scope, Workspace: "default", MASID: config.MASID, IdentityRevision: revision, Workloads: make([]BoundWorkload, 0, len(config.Workloads))}
	for i, declared := range config.Workloads {
		platform, owner, err := ParseWorkloadRef(declared.Reference)
		if err != nil {
			return Binding{}, err
		}
		if platform != scope.Platform || owner != scope.Owner {
			return Binding{}, fmt.Errorf("workloads[%d]: reference is outside adopted scope", i)
		}
		matches := observed[declared.Reference]
		if len(matches) != 1 {
			return Binding{}, fmt.Errorf("workloads[%d]: expected exactly one observed logical owner", i)
		}
		if !ValidIdentity(matches[0].OwnerUID) {
			return Binding{}, fmt.Errorf("workloads[%d]: observed owner identity is required", i)
		}
		environment := map[string]string{"MAS_ID": config.MASID, "WORKSPACE": "default"}
		id := declared.AgentID
		if declared.Kind == MCPResource {
			id = declared.MCPServerID
			environment["MCP_SERVER_ID"] = id
		} else if declared.AgentIDs == nil {
			environment["AGENT_ID"] = id
		}
		bound.Workloads = append(bound.Workloads, BoundWorkload{Reference: declared.Reference, OwnerUID: matches[0].OwnerUID, Kind: declared.Kind, ID: id, AgentIDs: maps.Clone(declared.AgentIDs), Environment: environment})
	}
	slices.SortFunc(bound.Workloads, func(a, b BoundWorkload) int { return strings.Compare(a.Reference, b.Reference) })
	raw, err := json.Marshal(bound)
	if err != nil {
		return Binding{}, err
	}
	digest := sha256.Sum256(raw)
	bound.Fingerprint = hex.EncodeToString(digest[:])
	return bound, nil
}
