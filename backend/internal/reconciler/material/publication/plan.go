// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package publication

import (
	"errors"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
)

func ValidatePlan(plan planmodel.HTTPPlan, opts planmodel.EnvoyOptions) error {
	if !filepath.IsAbs(opts.OutputDirectory) || opts.OutputDirectory == string(filepath.Separator) || filepath.Clean(opts.OutputDirectory) != opts.OutputDirectory || !contract.Component(plan.Generation) || opts.Installation == "" || opts.Epoch == "" || !contract.Host(opts.GatewayHost) || len(plan.SourceSANs) == 0 {
		return errors.New("materialization requires an absolute output directory and complete safe identity")
	}
	for service := range plan.Workloads {
		if !contract.Component(service) {
			return errors.New("materialization requires safe workload names")
		}
	}
	for service, san := range plan.SourceSANs {
		_, exists := plan.Workloads[service]
		u, err := url.Parse(san)
		if !exists || !contract.Component(service) || err != nil || u.Scheme != "spiffe" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
			return errors.New("materialization requires exact workload URI identities")
		}
	}
	if plan.Replicas != nil {
		for name := range plan.Replicas.Files {
			parts := strings.Split(name, "/")
			if !planmodel.ReplicaComposeArtifact(name) && (len(parts) != 3 || parts[0] != "startup" || !contract.Component(parts[1]) || parts[2] != "start.sh") {
				return errors.New("invalid startup artifact path")
			}
		}
	}
	for _, raw := range Artifacts(plan) {
		if len(raw) == 0 || len(raw) > 16<<20 {
			return errors.New("materialization artifact is empty or oversized")
		}
	}
	return nil
}

func Artifacts(plan planmodel.HTTPPlan) map[string][]byte {
	files := map[string][]byte{"envoy/envoy.yaml": plan.EnvoyConfig, "envoy/sidecar-spec.yaml": plan.SidecarConfig, "compose.override.json": plan.ComposeOverride}
	if plan.Replicas != nil {
		for name, raw := range plan.Replicas.Files {
			files[name] = raw
		}
	}
	return files
}
