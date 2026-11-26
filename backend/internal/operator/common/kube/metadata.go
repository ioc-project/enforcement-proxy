// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package kube

import (
	"fmt"
	"sort"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"

	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
)

func Object(gvk schema.GroupVersionKind, namespace, name string) *unstructured.Unstructured {
	o := &unstructured.Unstructured{}
	o.SetGroupVersionKind(gvk)
	o.SetNamespace(namespace)
	o.SetName(name)
	return o
}

func BindingName(mas, workload string) string {
	return "ioc-" + common.Hash([]byte(mas + "/" + workload))[:24]
}

func Contains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

func Condition(b *unstructured.Unstructured, kind string) string {
	conditions, _, _ := unstructured.NestedSlice(b.Object, "status", "conditions")
	for _, value := range conditions {
		m, ok := value.(map[string]interface{})
		if ok && m["type"] == kind {
			return fmt.Sprint(m["status"])
		}
	}
	return ""
}

func SafeName(value string) bool {
	return len(value) > 0 && len(value) <= 253 && !strings.ContainsAny(value, "/\\ \t\r\n")
}

const OwnerLabel = "ioc.cisco.com/binding"

const HashAnnotation = "ioc.cisco.com/configuration-hash"

const OwnershipAnnotation = "ioc.cisco.com/owned-template-fields"

const Finalizer = "ioc.cisco.com/mediation-protection"

const SourceAnnotation = "ioc.cisco.com/identity-source"

const InstallationAnnotation = "ioc.cisco.com/installation-owner"

func InstallationOwner(config common.Config) string {
	return config.Namespace + "/" + config.Installation
}

func OwnedByInstallation(object metav1.Object, config common.Config) bool {
	return config.Namespace != "" && config.Installation != "" &&
		object.GetAnnotations()[InstallationAnnotation] == InstallationOwner(config)
}

const IdentityEnvironmentAnnotation = "ioc.cisco.com/identity-environment"

var BindingGVK = schema.GroupVersionKind{Group: "ioc.cisco.com", Version: "v1alpha1", Kind: "MediationBinding"}

func DeploymentReference(namespace, name string) string {
	return "kubernetes:" + namespace + "/Deployment:" + name
}

func WorkloadName(reference, namespace string) (string, error) {
	prefix := "kubernetes:" + namespace + "/Deployment:"
	if !strings.HasPrefix(reference, prefix) || !SafeName(strings.TrimPrefix(reference, prefix)) {
		return "", common.DiagnosticError("workload_ref must select a Deployment in the configured namespace")
	}
	return strings.TrimPrefix(reference, prefix), nil
}

func MatchDeploymentSelector(dep *appsv1.Deployment, pod corev1.Pod) bool {
	selector, err := metav1.LabelSelectorAsSelector(dep.Spec.Selector)
	return err == nil && selector.Matches(labels.Set(pod.Labels))
}

func ValidEndpointSlicePort(slice discoveryv1.EndpointSlice, name string, targetPort int) bool {
	count := 0
	valid := true
	for _, port := range slice.Ports {
		candidate := ""
		if port.Name != nil {
			candidate = *port.Name
		}
		if candidate != name {
			continue
		}
		count++
		if port.Port == nil || int(*port.Port) != targetPort || port.Protocol != nil && *port.Protocol != corev1.ProtocolTCP {
			valid = false
		}
	}
	return count == 1 && valid
}

func PodReady(pod corev1.Pod) bool {
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue {
			return true
		}
	}
	return false
}

var SupportedSettings = map[string]bool{"OTLP_HTTP_ENDPOINT": true, "NOA_MODERATOR_URL": true, "A2A_HTTP_URLS": true, "MCP_SERVER_URL": true, "MCP_CONTROL_URL": true, "OPENAI_BASE_URL": true, "AI_GATEWAY_BASE_URL": true, "SHADI_HOST_CONFIG": true, "MCP_SERVER_HOST": true, "MCP_SERVER_PORT": true, "MCP_INGRESS_PORT": true}

func Keys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
