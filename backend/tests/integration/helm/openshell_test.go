// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package helm_test

import (
	"path/filepath"

	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"io"

	"bytes"

	"k8s.io/apimachinery/pkg/util/yaml"
	"os/exec"
)

func renderOpenShellHelm(t *testing.T, extra ...string) ([]*unstructured.Unstructured, error) {
	t.Helper()
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm unavailable")
	}
	chart := filepath.Join("..", "..", "..", "..", "deployments", "helm", "ioc-enforcement-proxy")
	args := []string{"template", "qualification", chart, "--namespace", "control", "-f", filepath.Join(chart, "tests", "operator-values.yaml")}
	args = append(args, extra...)
	output, err := exec.Command("helm", args...).CombinedOutput()
	if err != nil {
		return nil, &helmRenderError{string(output)}
	}
	decoder := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(output), 4096)
	objects := []*unstructured.Unstructured{}
	for {
		obj := &unstructured.Unstructured{}
		err := decoder.Decode(&obj.Object)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if obj.GetKind() != "" {
			objects = append(objects, obj)
		}
	}
	return objects, nil
}

type helmRenderError struct{ message string }

func (e *helmRenderError) Error() string { return e.message }
func TestOpenShellHelmRequiresExplicitPrerequisites(t *testing.T) {
	_, err := renderOpenShellHelm(t, "--set", "openshell.enabled=true")
	if err == nil || !strings.Contains(err.Error(), "CNI") {
		t.Fatalf("unqualified CNI accepted: %v", err)
	}
	_, err = renderOpenShellHelm(t, "--set", "openshell.enabled=true", "--set", "openshell.cniQualified=true", "--set", "openshell.agentSandboxInstalled=true")
	if err == nil || !strings.Contains(err.Error(), "OPENSHELL_CLIENT_IMAGE") {
		t.Fatalf("mutable client image accepted: %v", err)
	}
}
func TestOpenShellHelmScopesOfficialDriverRBAC(t *testing.T) {
	digest := "@sha256:" + strings.Repeat("a", 64)
	objects, err := renderOpenShellHelm(t, "--set", "openshell.enabled=true", "--set", "openshell.cniQualified=true", "--set", "openshell.agentSandboxInstalled=true", "--set-string", "operator.runtime.OPENSHELL_CLIENT_IMAGE=registry/client"+digest, "--set-string", "operator.runtime.OPENSHELL_MIDDLEWARE_IMAGE=registry/middleware"+digest)
	if err != nil {
		t.Fatal(err)
	}
	clusterFound, roleFound, accountFound := false, false, false
	for _, obj := range objects {
		if obj.GetKind() == "ClusterRole" && strings.Contains(obj.GetName(), "openshell") {
			clusterFound = true
			rules, _, _ := unstructured.NestedSlice(obj.Object, "rules")
			seen := map[string]bool{}
			for _, raw := range rules {
				rule := raw.(map[string]interface{})
				for _, value := range rule["resources"].([]interface{}) {
					seen[value.(string)] = true
				}
			}
			if !seen["tokenreviews"] || !seen["nodes"] || !seen["namespaces"] || seen["sandboxes"] || seen["secrets"] {
				t.Fatalf("incorrect cluster permissions: %v", seen)
			}
		}
		if obj.GetKind() == "Role" && strings.Contains(obj.GetName(), "openshell") {
			roleFound = true
			if obj.GetNamespace() != "agents" {
				t.Fatal("gateway Role escaped namespace")
			}
			rules, _, _ := unstructured.NestedSlice(obj.Object, "rules")
			for _, raw := range rules {
				for _, value := range raw.(map[string]interface{})["resources"].([]interface{}) {
					if value == "nodes" || value == "tokenreviews" || value == "namespaces" {
						t.Fatal("cluster API permission in Role")
					}
				}
			}
		}
		if obj.GetKind() == "ServiceAccount" && strings.HasSuffix(obj.GetName(), "openshell-gateway") {
			accountFound = true
			if obj.GetNamespace() != "agents" {
				t.Fatal("gateway account outside selected namespace")
			}
		}
	}
	if !clusterFound || !roleFound || !accountFound {
		t.Fatalf("missing native RBAC: %v %v %v", clusterFound, roleFound, accountFound)
	}
}
