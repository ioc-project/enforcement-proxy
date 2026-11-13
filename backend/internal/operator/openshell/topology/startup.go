// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package topology

import (
	"errors"
	"sort"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
)

// StartupGroups orders native MCP discovery dependencies by canonical identity.
// Business A2A routes do not imply startup dependencies or permit business traffic.
func (p Plan) StartupGroups() ([][]string, error) {
	owners := map[string]string{}
	for name, workload := range p.Workloads {
		if workload.Identity.Kind == reconciler.MCPResource {
			owners[workload.Identity.MCPServerID] = name
		}
	}
	workloads := map[string]planmodel.OpenShellWorkload{}
	for name, workload := range p.Workloads {
		dependencies := map[string]bool{}
		for _, route := range workload.Routes {
			if route.Protocol != "mcp" || !route.Control {
				continue
			}
			owner, ok := owners[route.DestinationAgentID]
			if !ok {
				return nil, errors.New("OpenShell MCP startup dependency is absent")
			}
			dependencies[owner] = true
		}
		item := planmodel.OpenShellWorkload{Service: name}
		for dependency := range dependencies {
			item.Dependencies = append(item.Dependencies, dependency)
		}
		sort.Strings(item.Dependencies)
		workloads[name] = item
	}
	return planmodel.OpenShellStartupGroups(workloads)
}
