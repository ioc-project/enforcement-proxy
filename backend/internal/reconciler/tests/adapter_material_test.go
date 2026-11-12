// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	openshellmiddleware "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	native "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker/openshell"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
	materializer "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/material"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
)

func TestOpenShellArtifactsDoNotLookLikeLostEnvoyPKI(t *testing.T) {
	ids, model, opts, policy := openShellFixture(t)
	if err := os.MkdirAll(opts.OutputDirectory, 0700); err != nil {
		t.Fatal(err)
	}
	native, err := reconciler.BuildOpenShellPlan(ids, model, opts, policy)
	if err != nil {
		t.Fatal(err)
	}
	first, err := reconciler.MaterializeOpenShellPlan(native, opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(opts.OutputDirectory, "pki")); !os.IsNotExist(err) {
		t.Fatal("NVIDIA must not create unused application PKI")
	}
	httpIDs, httpModel, httpOpts := httpFixture(t)
	httpOpts.OutputDirectory, httpOpts.Installation, httpOpts.Epoch = opts.OutputDirectory, opts.Installation, opts.Epoch
	http, err := reconciler.BuildHTTPPlan(httpIDs, httpModel, httpOpts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reconciler.MaterializeHTTPPlan(http, httpOpts); err != nil {
		t.Fatalf("switching from OpenShell to Envoy failed: %v", err)
	}
	if next, err := reconciler.MaterializeOpenShellPlan(native, opts); err != nil || next.OverridePath != first.OverridePath {
		t.Fatalf("returning to the same immutable NVIDIA generation failed: %v", err)
	}
	if _, err := reconciler.MaterializeHTTPPlan(http, httpOpts); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(opts.OutputDirectory, "pki", "ca.key")); err != nil {
		t.Fatal(err)
	}
	if _, err := reconciler.MaterializeHTTPPlan(http, httpOpts); err == nil {
		t.Fatal("lost Envoy PKI must still fail closed, never be regenerated")
	}
}

func TestOpenShellPlanPublicationAndRecoveryShareSizeBoundary(t *testing.T) {
	ids, model, opts, policy := openShellFixture(t)
	plan, err := reconciler.BuildOpenShellPlan(ids, model, opts, policy)
	if err != nil {
		t.Fatal(err)
	}
	// Size-only fixture: pad a serialized string to exercise the exact inclusive
	// boundary without coupling this test to route pretty-printing overhead.
	plan.OpenShell.Epoch = ""
	raw, err := json.MarshalIndent(plan.OpenShell, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	plan.OpenShell.Epoch = strings.Repeat("x", materializer.MaxOpenShellPlanBytes-len(raw))
	if _, err := reconciler.MaterializeOpenShellPlan(plan, opts); err != nil {
		t.Fatal("exact limit rejected", err)
	}
	path := filepath.Join(opts.OutputDirectory, materializer.OpenShellGenerations, plan.Generation, "plan.json")
	raw, err = os.ReadFile(path)
	if err != nil || len(raw) != materializer.MaxOpenShellPlanBytes {
		t.Fatal("fixture is not at exact boundary", err)
	}
	if err := contract.StrictJSONLimit(raw, &reconciler.OpenShellPlan{}, materializer.MaxOpenShellPlanBytes); err != nil {
		t.Fatal("published boundary plan cannot decode", err)
	}
	plan.OpenShell.Epoch += "x"
	plan.Generation = "oversized"
	if _, err := reconciler.MaterializeOpenShellPlan(plan, opts); err == nil || !strings.Contains(err.Error(), "16 MiB") {
		t.Fatal("oversized plan published", err)
	}
	if _, err := os.Stat(filepath.Join(opts.OutputDirectory, materializer.OpenShellGenerations, plan.Generation)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("oversized generation left artifacts", err)
	}
	unchanged, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(raw, unchanged) {
		t.Fatal("rejection changed prior published plan", err)
	}
}

func TestOpenShellPolicyInspectedRequiredAndTelemetrySeparate(t *testing.T) {
	routes := []openshellmiddleware.Route{{Scheme: "https", Host: "business.example", Port: 443, Method: "POST", Path: "/v1/chat/completions"}}
	telemetry := []openshellmiddleware.Route{{Scheme: "http", Host: "telemetry.example", Port: 4318, Method: "POST", Path: "/v1/traces"}}
	policy := planmodel.OpenShellPolicy(routes, telemetry, "ioc-mediation")
	stage := policy["network_middlewares"].(map[string]any)["ioc"].(map[string]any)
	if stage["name"] != "ioc" || stage["middleware"] != "ioc-mediation" || stage["on_error"] != "fail_closed" || !reflect.DeepEqual(stage["endpoints"].(map[string]any)["include"], []string{"business.example"}) {
		t.Fatal("middleware optional or telemetry selector shares business")
	}
	for key, p := range policy["network_policies"].(map[string]any) {
		if p.(map[string]any)["name"] != key {
			t.Fatal("generated policy omits canonical name")
		}
		for _, endpoint := range p.(map[string]any)["endpoints"].([]any) {
			if e := endpoint.(map[string]any); e["protocol"] != "rest" || e["enforcement"] != "enforce" {
				t.Fatal("opaque network grant")
			}
			if _, present := endpoint.(map[string]any)["tls"]; present {
				t.Fatal("authored policy must omit TLS mode to retain pinned automatic termination")
			}
		}
	}
	raw, _ := json.Marshal(policy)
	if !native.PolicyMatches(raw, openShellCanonicalPolicyFixture(t, raw)) {
		t.Fatal("generated policy rejects pinned canonical response")
	}
	policy["network_policies"].(map[string]any)["bypass"] = map[string]any{"endpoints": []any{}}
	changed, _ := json.Marshal(policy)
	if native.PolicyMatches(raw, changed) {
		t.Fatal("additional network grant accepted")
	}
}
