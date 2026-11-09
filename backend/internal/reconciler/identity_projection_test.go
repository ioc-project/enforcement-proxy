// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestDeploymentCompilesCanonicalSourceProjectionAndOwnedReceipt(t *testing.T) {
	path, owner, _ := deploymentContextFixture(t)
	receipt := filepath.Join(filepath.Dir(owner), "provisioning-receipt.json")
	settings := fmt.Sprintf(`RUNTIME_ADAPTER=openshell
RUNTIME_IDENTITY_FILE=identities.yaml
RUNTIME_IDENTITY_RECEIPT=%s
RUNTIME_IDENTITY_PROJECTION='{"compose:travel/service:logical":"compose:travel/service:worker"}'
OPENSHELL_GATEWAY=test
OPENSHELL_GATEWAY_ENDPOINT=https://host.docker.internal:18820
OPENSHELL_GATEWAY_ID=gateway
OPENSHELL_CLI_CONFIG_DIRECTORY=/trust/cli
OPENSHELL_GATEWAY_PUBLIC_KEY_FILE=/trust/public.pem
OPENSHELL_MIDDLEWARE_TLS_DIRECTORY=/trust/tls
`, receipt)
	if err := os.WriteFile(owner, []byte(settings), 0600); err != nil {
		t.Fatal(err)
	}
	configs, _, err := dockerSetupSnapshot(path)
	if err != nil || len(configs) != 1 {
		t.Fatalf("generated OpenShell context rejected: %v", err)
	}
	if configs[0].IdentityReceipt != receipt || configs[0].IdentityProjection["compose:travel/service:logical"] != "compose:travel/service:worker" || configs[0].IdentityFile != filepath.Join(filepath.Dir(owner), "identities.yaml") {
		t.Fatal("canonical source, projection or receipt lost in compilation")
	}
}

func TestIdentityProjectionRequiresExplicitCompleteScopedMapping(t *testing.T) {
	ids := IdentityConfig{Workspace: "default", MASID: "canonical/mas", Workloads: []WorkloadIdentity{
		{Reference: "compose:demo/service:caller", Kind: AgentResource, AgentID: "canonical/caller"},
		{Reference: "compose:demo/service:moderator", Kind: AgentResource, AgentID: "canonical/moderator"},
	}}
	setup := DockerSetup{Adapter: "openshell", Project: "demo", IdentityProjection: map[string]string{
		"compose:demo/service:caller":    "",
		"compose:demo/service:moderator": "compose:demo/service:noa",
	}}
	projected, err := setup.projectIdentity(ids)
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
		if _, err := setup.projectIdentity(ids); err == nil {
			t.Fatal("unsafe/incomplete projection accepted", mapping)
		}
	}
}

func TestOpenShellControllerWatchesCanonicalProjectionAndFencesPhysicalReplacement(t *testing.T) {
	ids, model, opts, policy := openShellFixture(t)
	mapping := map[string]string{}
	for index, item := range ids.Workloads {
		canonicalRef := item.Reference + "-canonical"
		mapping[canonicalRef] = item.Reference
		ids.Workloads[index].Reference = canonicalRef
	}
	callerRef := "compose:" + model.Name + "/service:browser"
	mapping[callerRef] = ""
	ids.Workloads = append(ids.Workloads, WorkloadIdentity{Reference: callerRef, Kind: AgentResource, AgentID: "external/browser"})
	config := DockerSetup{Version: 1, Bootstrap: "posix", Adapter: "openshell", Installation: opts.Installation, Project: model.Name, ProjectDirectory: t.TempDir(), Files: []string{"/compose.yaml"}, IdentityFile: filepath.Join(t.TempDir(), "identities.yaml"), IdentityProjection: mapping, OutputDirectory: opts.OutputDirectory, GatewayService: opts.GatewayService, GatewayHost: opts.GatewayHost, ListenerPort: opts.ListenerPort, OpenShell: &policy}
	saveIdentity(t, config.IdentityFile, ids)
	f := &fakeDockerPlatform{model: model, digest: "model", physical: "native-uuid-generation-one"}
	c, err := openDockerController(config, f)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	f.beforeApply = func() {
		if !readControl(t, c).Revoked {
			t.Fatal("mutation before revocation")
		}
	}
	ctx := context.Background()
	if err := c.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	first := readControl(t, c)
	if len(f.lastPlan.OpenShell.Sandboxes) != 3 {
		t.Fatal("browser caller received a sandbox")
	}
	for _, workload := range f.lastPlan.OpenShell.Sandboxes {
		if mapping[workload.WorkloadRef] != "compose:"+model.Name+"/service:"+workload.Service {
			t.Fatal("plan lost original canonical workload reference")
		}
	}
	ids.Workloads[len(ids.Workloads)-1].AgentID = "external/new-browser"
	saveIdentity(t, config.IdentityFile, ids)
	if err := c.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if second := readControl(t, c); second.Revoked || second.Generation == first.Generation {
		t.Fatal("ignored caller changed without revoking canonical revision")
	}
	ids.Workloads[0].AgentID = "external/new-member"
	saveIdentity(t, config.IdentityFile, ids)
	if err := c.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	f.physical = "native-uuid-generation-two"
	if c.Reconcile(ctx) == nil || !readControl(t, c).Revoked {
		t.Fatal("changed native UUID renewed old lease")
	}
	if err := c.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if readControl(t, c).Revoked {
		t.Fatal("fresh physical qualification did not recover")
	}
	if err := os.WriteFile(config.IdentityFile, []byte("mas_id: incomplete\n"), 0600); err != nil {
		t.Fatal(err)
	}
	mutations := f.applies
	if c.Reconcile(ctx) == nil || !readControl(t, c).Revoked || f.applies != mutations {
		t.Fatal("invalid YAML mutated deployment or retained grant")
	}
}

func TestOwnedIdentityReceiptRemainsRequiredAndRejectsDrift(t *testing.T) {
	ids, _, _ := httpFixture(t)
	dir := t.TempDir()
	config := DockerSetup{Project: "travel", IdentityFile: filepath.Join(dir, "identities.json"), IdentityReceipt: filepath.Join(dir, "provisioning-receipt.json")}
	saveIdentity(t, config.IdentityFile, ids)
	if _, err := config.readIdentity(); err == nil {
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
	if _, err := config.readIdentity(); err != nil {
		t.Fatal(err)
	}
	receipt["state"] = "created"
	writeReceipt()
	if _, err := config.readIdentity(); err == nil {
		t.Fatal("incomplete provisioning accepted")
	}
	receipt["state"] = "complete"
	writeReceipt()
	ids.MASID = "changed-mas"
	saveIdentity(t, config.IdentityFile, ids)
	if _, err := config.readIdentity(); err == nil {
		t.Fatal("owned artifact drift accepted")
	}
}
