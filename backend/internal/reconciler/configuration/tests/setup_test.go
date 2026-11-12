// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/configuration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
)

func TestIdentityProjectionRequiresExplicitCompleteScopedMapping(t *testing.T) {
	ids := declaration.IdentityConfig{Workspace: "default", MASID: "canonical/mas", Workloads: []declaration.WorkloadIdentity{
		{Reference: "compose:demo/service:caller", Kind: declaration.AgentResource, AgentID: "canonical/caller"},
		{Reference: "compose:demo/service:moderator", Kind: declaration.AgentResource, AgentID: "canonical/moderator"},
	}}
	setup := configuration.DockerSetup{Adapter: "openshell", Project: "demo", IdentityProjection: map[string]string{
		"compose:demo/service:caller":    "",
		"compose:demo/service:moderator": "compose:demo/service:noa",
	}}
	projected, err := setup.ProjectIdentity(ids)
	if err != nil || len(projected.Workloads) != 1 || projected.MASID != ids.MASID || projected.Workloads[0].AgentID != "canonical/moderator" || projected.Workloads[0].Reference != "compose:demo/service:noa" {
		t.Fatalf("explicit projection lost canonical identity: %#v %v", projected, err)
	}
	if ids.Workloads[1].Reference != "compose:demo/service:moderator" {
		t.Fatal("mutated canonical input")
	}
	for _, mapping := range []map[string]string{
		{"compose:demo/service:moderator": "compose:demo/service:noa"},
		{"compose:demo/service:caller": "", "compose:demo/service:moderator": "compose:foreign/service:noa"},
		{"compose:demo/service:caller": "compose:demo/service:noa", "compose:demo/service:moderator": "compose:demo/service:noa"},
	} {
		setup.IdentityProjection = mapping
		if _, err := setup.ProjectIdentity(ids); err == nil {
			t.Fatal("unsafe/incomplete projection accepted", mapping)
		}
	}
}

func TestOwnedIdentityReceiptRemainsRequiredAndRejectsDrift(t *testing.T) {
	ids, _, _ := httpFixture(t)
	dir := t.TempDir()
	config := configuration.DockerSetup{Project: "travel", IdentityFile: filepath.Join(dir, "identities.json"), IdentityReceipt: filepath.Join(dir, "provisioning-receipt.json")}
	saveIdentity(t, config.IdentityFile, ids)
	if _, err := config.ReadIdentity(); err == nil {
		t.Fatal("owned input accepted without receipt")
	}
	mas := []byte(ids.MASID + "\n")
	if err := os.WriteFile(filepath.Join(dir, "mas-id"), mas, 0600); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(config.IdentityFile)
	hashes := map[string]string{}
	for name, content := range map[string][]byte{"identities.json": raw, "mas-id": mas} {
		sum := sha256.Sum256(content)
		hashes[name] = hex.EncodeToString(sum[:])
	}
	receipt := map[string]any{"version": 2, "state": "complete", "platform": "docker", "scope": config.Project, "mas_id": ids.MASID, "artifact_hashes": hashes}
	writeReceipt := func() {
		t.Helper()
		b, _ := json.Marshal(receipt)
		if err := os.WriteFile(config.IdentityReceipt, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeReceipt()
	if _, err := config.ReadIdentity(); err != nil {
		t.Fatal(err)
	}
	receipt["state"] = "created"
	writeReceipt()
	if _, err := config.ReadIdentity(); err == nil {
		t.Fatal("incomplete provisioning accepted")
	}
	receipt["state"] = "complete"
	writeReceipt()
	ids.MASID = "changed-mas"
	saveIdentity(t, config.IdentityFile, ids)
	if _, err := config.ReadIdentity(); err == nil {
		t.Fatal("owned artifact drift accepted")
	}
}
