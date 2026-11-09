// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"fmt"
	"strings"
	"testing"
)

func TestOpenShellMCPRequiresSingleReplica(t *testing.T) {
	for _, field := range []string{"scale", "deploy.replicas", "both"} {
		for _, count := range []int{1, 2} {
			t.Run(fmt.Sprintf("%s/%d", field, count), func(t *testing.T) {
				ids, model, opts, policy := openShellFixture(t)
				service := model.Services["toolbox"]
				if field != "deploy.replicas" {
					service.Scale = &count
				}
				if field != "scale" {
					service.Deploy.Replicas = &count
				}
				model.Services["toolbox"] = service
				plan, err := BuildOpenShellPlan(ids, model, opts, policy)
				if count == 1 {
					if err != nil {
						t.Fatal(err)
					}
					if _, ok := plan.OpenShell.Sandboxes["toolbox-0"]; !ok {
						t.Fatal("single MCP replica missing")
					}
				} else if err == nil || !strings.Contains(err.Error(), "MCP service toolbox requires exactly one replica") || plan.OpenShell != nil {
					t.Fatalf("stateful MCP replicas must fail planning before provisioning: %v", err)
				}
			})
		}
	}
}
