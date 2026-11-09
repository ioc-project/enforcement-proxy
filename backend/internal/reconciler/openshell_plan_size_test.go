// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenShellRecoveryReadsLargeMaterializedPlan(t *testing.T) {
	d, state := openShellRetirementFixture(t)
	ids, model, opts, _ := openShellFixture(t)
	opts.OutputDirectory = d.Setup.OutputDirectory
	caller := model.Services["coordinator"]
	replicas := 64
	caller.Scale = &replicas
	aliases := map[string]string{}
	for i := range 40 {
		aliases[fmt.Sprintf("a%d", i)] = fmt.Sprintf("http://worker:8000/a%d", i)
	}
	raw, err := json.Marshal(aliases)
	if err != nil {
		t.Fatal(err)
	}
	caller.Environment["A2A_HTTP_URLS"] = string(raw)
	model.Services["coordinator"] = caller
	plan, err := BuildOpenShellPlan(ids, model, opts, *d.Setup.OpenShell)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := MaterializeOpenShellPlan(plan, opts); err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(filepath.Join(opts.OutputDirectory, openShellGenerations, plan.Generation, "plan.json"))
	if err != nil || len(raw) <= 1<<20 || len(raw) > maxOpenShellPlanBytes {
		t.Fatalf("unexpected replicated plan size %d: %v", len(raw), err)
	}
	t.Logf("recovering controller-generated plan: %d bytes", len(raw))
	if strictJSON(raw, &OpenShellPlan{}) == nil {
		t.Fatal("ordinary configuration limit was widened")
	}
	r, err := d.readOpenShellReceipt()
	if err != nil {
		t.Fatal(err)
	}
	r.Generation, state.generation = plan.Generation, plan.Generation
	if err := atomicControlFile(d.openShellReceiptPath(), r, 0600); err != nil {
		t.Fatal(err)
	}
	state.client = "" // The administrative container disappeared.
	if err := d.RetireOpenShell(context.Background()); err != nil {
		t.Fatal("intact published plan could not recover and retire", err)
	}
	recovered, err := d.readOpenShellReceipt()
	if err != nil || !recovered.SandboxesRetired || state.creates != 1 || recovered.ClientID != state.client || len(state.native) != 1 || state.native["unrelated-sandbox"].ID == "" {
		t.Fatal("large plan recovery lost retirement ownership", err)
	}
}

func TestOpenShellPlanPublicationAndRecoveryShareSizeBoundary(t *testing.T) {
	ids, model, opts, policy := openShellFixture(t)
	plan, err := BuildOpenShellPlan(ids, model, opts, policy)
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
	plan.OpenShell.Epoch = strings.Repeat("x", maxOpenShellPlanBytes-len(raw))
	if _, err := MaterializeOpenShellPlan(plan, opts); err != nil {
		t.Fatal("exact limit rejected", err)
	}
	path := filepath.Join(opts.OutputDirectory, openShellGenerations, plan.Generation, "plan.json")
	raw, err = os.ReadFile(path)
	if err != nil || len(raw) != maxOpenShellPlanBytes {
		t.Fatal("fixture is not at exact boundary", err)
	}
	if err := strictJSONLimit(raw, &OpenShellPlan{}, maxOpenShellPlanBytes); err != nil {
		t.Fatal("published boundary plan cannot decode", err)
	}
	plan.OpenShell.Epoch += "x"
	plan.Generation = "oversized"
	if _, err := MaterializeOpenShellPlan(plan, opts); err == nil || !strings.Contains(err.Error(), "16 MiB") {
		t.Fatal("oversized plan published", err)
	}
	if _, err := os.Stat(filepath.Join(opts.OutputDirectory, openShellGenerations, plan.Generation)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("oversized generation left artifacts", err)
	}
	unchanged, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(raw, unchanged) {
		t.Fatal("rejection changed prior published plan", err)
	}
}

func TestOpenShellRecoveryStillRejectsInvalidAndOversizedPlans(t *testing.T) {
	for _, invalid := range []string{"unknown-field", "duplicate-key", "trailing-document", "truncated", "oversized"} {
		t.Run(invalid, func(t *testing.T) {
			d, _ := openShellRetirementFixture(t)
			r, err := d.readOpenShellReceipt()
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(d.Setup.OutputDirectory, openShellGenerations, r.Generation, "plan.json")
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			switch invalid {
			case "unknown-field":
				raw = append([]byte(`{"Unknown":true,`), raw[1:]...)
			case "duplicate-key":
				raw = append([]byte(`{"ClientImage":null,`), raw[1:]...)
			case "trailing-document":
				raw = append(raw, []byte(` {}`)...)
			case "truncated":
				raw = raw[:len(raw)-1]
			}
			size := (1 << 20) + len(raw)
			if invalid == "oversized" {
				size = maxOpenShellPlanBytes + 1
			}
			raw = append(raw, bytes.Repeat([]byte{' '}, size-len(raw))...)
			if err := os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			d.run = func(context.Context, dockerRuntimeCommand) ([]byte, error) {
				t.Fatal("invalid plan reached Docker")
				return nil, nil
			}
			if _, err := d.recreateOpenShellClient(context.Background(), r); err == nil {
				t.Fatal("invalid recovery plan accepted")
			}
			retained, err := d.readOpenShellReceipt()
			if err != nil || retained.ClientID != r.ClientID || retained.SandboxesRetired {
				t.Fatal("rejection lost receipt authority", err)
			}
		})
	}
}
