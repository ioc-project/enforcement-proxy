// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Command adaptersetup prepares disposable protocol-test material through the
// production SHADi planner/materializer. It is never packaged as a controller.
package main

import (
	"encoding/json"
	"flag"
	"log"
	"os"
	"path/filepath"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
)

func fixturePlan(output, epoch, identityBinary string) (reconciler.HTTPPlan, reconciler.SHADiOptions, error) {
	ids := reconciler.IdentityConfig{Workspace: "default", MASID: "fixture-mas"}
	model := reconciler.ComposeModel{Name: "protocol-test", Services: map[string]reconciler.ComposeService{"enforcement-shadi-verifier": {}}}
	connections := map[string]string{}
	for _, name := range []string{"fixture-source", "inbound-allow", "block", "outage"} {
		app := name + "-app"
		ids.Workloads = append(ids.Workloads, reconciler.WorkloadIdentity{Reference: "compose:protocol-test/service:" + app, Kind: reconciler.AgentResource, AgentID: name})
		model.Services[app] = reconciler.ComposeService{Environment: map[string]string{"SHADI_HOST_SERVICE": name}}
		host := reconciler.ComposeService{Environment: map[string]string{"HOST_ROLE": "http-executor", "HOST_EXECUTOR_URL": "http://" + app + ":8080/agent-execute"}}
		if name == "fixture-source" {
			host.Environment = map[string]string{"HOST_ROLE": "ingress"}
		} else {
			connections[name] = "http://" + app + ":8080/agent-execute"
		}
		model.Services[name] = host
	}
	raw, _ := json.Marshal(connections)
	source := model.Services["fixture-source-app"]
	source.Environment["A2A_HTTP_URLS"] = string(raw)
	model.Services["fixture-source-app"] = source
	opts := reconciler.SHADiOptions{Installation: "protocol-test", Epoch: epoch, OutputDirectory: output, VerifierService: "enforcement-shadi-verifier", VerifierHost: "enforcement-shadi-verifier", ListenerPort: 8443, IdentityBinary: identityBinary, QualifiedIPC: true}
	// The isolated protocol driver owns the sender's private Unix socket directly.
	// This does not claim physical workload/controller qualification.
	plan, err := reconciler.BuildSHADiPlan(ids, model, opts)
	return plan, opts, err
}
func main() {
	output := flag.String("output", "/output", "disposable material root")
	epoch := flag.String("epoch", "", "unique test activation epoch")
	identity := flag.String("identity-binary", "/usr/local/bin/ioc-shadi-identity", "real pinned DID implementation")
	flag.Parse()
	if *epoch == "" {
		log.Fatal("unique epoch required")
	}
	plan, opts, err := fixturePlan(*output, *epoch, *identity)
	if err != nil {
		log.Fatal(err)
	}
	material, err := reconciler.MaterializeSHADiPlan(plan, opts)
	if err != nil {
		log.Fatal(err)
	}
	if err = json.NewEncoder(os.Stdout).Encode(map[string]string{"directory": filepath.Dir(material.OverridePath), "generation": plan.Generation, "epoch": *epoch}); err != nil {
		log.Fatal(err)
	}
}
