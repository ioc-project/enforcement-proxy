// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package kube

import (
	"encoding/json"
	"fmt"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard"
	"reflect"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"

	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
)

// Application IDs are rollout-owned values. Connection destinations stay intact.
type identityEnvironment struct {
	Before  map[string]map[string]*corev1.EnvVar `json:"before"`
	Applied map[string]map[string]corev1.EnvVar  `json:"applied"`
}

func PatchEnvironment(dep *appsv1.Deployment, identity reconciler.WorkloadIdentity, mas string) error {
	ledger := identityEnvironment{Before: map[string]map[string]*corev1.EnvVar{}, Applied: map[string]map[string]corev1.EnvVar{}}
	if raw := dep.Spec.Template.Annotations[IdentityEnvironmentAnnotation]; raw != "" {
		if json.Unmarshal([]byte(raw), &ledger) != nil || ledger.Before == nil || ledger.Applied == nil {
			return common.DiagnosticError("invalid identity environment ownership ledger")
		}
	}
	values := map[string]string{"MAS_ID": mas, "WORKSPACE": "default", "AGENT_ID": "", "MCP_SERVER_ID": ""}
	if identity.Kind == reconciler.AgentResource {
		values["AGENT_ID"] = identity.AgentID
	} else {
		values["MCP_SERVER_ID"] = identity.MCPServerID
	}
	for i := range dep.Spec.Template.Spec.Containers {
		container := &dep.Spec.Template.Spec.Containers[i]
		if container.Name == "istio-proxy" || container.Name == nodeguard.HelperName {
			continue
		}
		if ledger.Before[container.Name] == nil {
			ledger.Before[container.Name] = map[string]*corev1.EnvVar{}
		}
		if ledger.Applied[container.Name] == nil {
			ledger.Applied[container.Name] = map[string]corev1.EnvVar{}
		}
		for key, value := range values {
			index := -1
			for j, item := range container.Env {
				if item.Name == key {
					if index != -1 {
						return common.DiagnosticError("duplicate canonical environment variable")
					}
					index = j
				}
			}
			if previous, owned := ledger.Applied[container.Name][key]; owned {
				if index < 0 || !reflect.DeepEqual(container.Env[index], previous) {
					return common.DiagnosticError("owned canonical identity environment changed")
				}
			} else {
				var before *corev1.EnvVar
				if index >= 0 {
					copy := container.Env[index]
					before = &copy
				}
				ledger.Before[container.Name][key] = before
			}
			next := corev1.EnvVar{Name: key, Value: value}
			if index >= 0 {
				container.Env[index] = next
			} else {
				container.Env = append(container.Env, next)
			}
			ledger.Applied[container.Name][key] = next
		}
	}
	raw, _ := json.Marshal(ledger)
	if dep.Spec.Template.Annotations == nil {
		dep.Spec.Template.Annotations = map[string]string{}
	}
	dep.Spec.Template.Annotations[IdentityEnvironmentAnnotation] = string(raw)
	return nil
}

func ValidateAdmission(pod corev1.Pod, dep appsv1.Deployment, identity reconciler.WorkloadIdentity, mas string) error {
	actualSA, expectedSA := pod.Spec.ServiceAccountName, dep.Spec.Template.Spec.ServiceAccountName
	if actualSA == "" {
		actualSA = "default"
	}
	if expectedSA == "" {
		expectedSA = "default"
	}
	if actualSA != expectedSA {
		return fmt.Errorf("admitted ServiceAccount differs from the protected template")
	}
	if pod.Spec.AutomountServiceAccountToken == nil || *pod.Spec.AutomountServiceAccountToken {
		return fmt.Errorf("automatic service account token mount is not protected")
	}
	expected := dep.DeepCopy()
	if err := PatchEnvironment(expected, identity, mas); err != nil {
		return err
	}
	for _, app := range expected.Spec.Template.Spec.Containers {
		if app.Name == "istio-proxy" || app.Name == nodeguard.HelperName {
			continue
		}
		found := false
		for _, actual := range pod.Spec.Containers {
			if actual.Name != app.Name {
				continue
			}
			found = true
			for _, wanted := range app.Env {
				if wanted.Name != "MAS_ID" && wanted.Name != "WORKSPACE" && wanted.Name != "AGENT_ID" && wanted.Name != "MCP_SERVER_ID" {
					continue
				}
				matched := false
				count := 0
				for _, item := range actual.Env {
					if item.Name == wanted.Name {
						count++
						if reflect.DeepEqual(item, wanted) {
							matched = true
						}
					}
				}
				if !matched || count != 1 {
					return fmt.Errorf("admitted canonical identity differs from template")
				}
			}
		}
		if !found {
			return fmt.Errorf("admitted application is absent")
		}
	}
	return nil
}
