// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package native

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
)

type Observer struct{ client.Reader }

func ValidatePod(pod corev1.Pod, owner types.UID, crName, id, role, image string) error {
	if pod.UID == "" || pod.DeletionTimestamp != nil || !kube.PodReady(pod) || pod.Spec.HostNetwork || pod.Spec.HostPID || pod.Spec.HostIPC || pod.Spec.ShareProcessNamespace != nil && *pod.Spec.ShareProcessNamespace || pod.Spec.AutomountServiceAccountToken == nil || *pod.Spec.AutomountServiceAccountToken || len(pod.Spec.Containers) != 1 || len(pod.Spec.EphemeralContainers) > 0 || pod.Annotations["openshell.ai/sandbox-id"] != id || pod.Labels["openshell.ai/boundary-pair"] != id || pod.Labels["openshell.ai/boundary-role"] != role {
		return errors.New("native sandbox Pod identity or readiness mismatch")
	}
	matched := false
	for _, ref := range pod.OwnerReferences {
		if ref.Kind == "Sandbox" && strings.HasPrefix(ref.APIVersion, "agents.x-k8s.io/") && ref.UID == owner && ref.Name == crName {
			matched = true
		}
	}
	if !matched {
		return errors.New("native sandbox Pod owner mismatch")
	}
	c := pod.Spec.Containers[0]
	sc := c.SecurityContext
	if c.Image != image || sc == nil || sc.Privileged != nil && *sc.Privileged || sc.AllowPrivilegeEscalation == nil || *sc.AllowPrivilegeEscalation || sc.RunAsNonRoot == nil || !*sc.RunAsNonRoot || sc.Capabilities == nil || !slices.Contains(sc.Capabilities.Drop, corev1.Capability("ALL")) || len(sc.Capabilities.Add) > 0 {
		return errors.New("native sandbox Pod image or containment mismatch")
	}
	for _, v := range pod.Spec.Volumes {
		if v.HostPath != nil {
			return errors.New("native sandbox has host mount")
		}
	}
	if len(pod.Status.ContainerStatuses) != 1 {
		return errors.New("native sandbox process unavailable")
	}
	s := pod.Status.ContainerStatuses[0]
	if s.Name != c.Name || !s.Ready || s.RestartCount != 0 || s.ContainerID == "" || s.ImageID == "" || s.State.Running == nil {
		return errors.New("native sandbox process instance mismatch")
	}
	return nil
}

func (r *Observer) SandboxResource(ctx context.Context, namespace, name string) (*unstructured.Unstructured, error) {
	for _, version := range []string{"v1beta1", "v1alpha1"} {
		cr := kube.Object(schema.GroupVersionKind{Group: "agents.x-k8s.io", Version: version, Kind: "Sandbox"}, namespace, "default--"+name)
		err := r.Get(ctx, client.ObjectKeyFromObject(cr), cr)
		if err == nil {
			return cr, nil
		}
		if !meta.IsNoMatchError(err) && !apierrors.IsNotFound(err) {
			return nil, err
		}
	}
	return nil, errors.New("Agent Sandbox resource unavailable")
}

func (r *Observer) Physical(ctx context.Context, namespace, gateway string, want Binding, status Sandbox, image, supervisorImage string) (string, error) {
	cr, err := r.SandboxResource(ctx, namespace, want.Name)
	if err != nil {
		return "", err
	}
	annotations := cr.GetAnnotations()
	if cr.GetUID() == "" || cr.GetDeletionTimestamp() != nil || cr.GetLabels()["openshell.ai/sandbox-id"] != want.ID || cr.GetLabels()["openshell.ai/gateway-id"] != gateway || annotations["openshell.ai/sandbox-runtime-readiness"] != "ready" || annotations["openshell.ai/sandbox-workspace"] != "default" || annotations["openshell.ai/sandbox-runtime-generation"] == "" || annotations["openshell.ai/sandbox-runtime-control-generation"] != annotations["openshell.ai/sandbox-runtime-generation"] || annotations["openshell.ai/sandbox-runtime-control-connection"] != "runtime-initiated" {
		return "", errors.New("native Agent Sandbox generation unavailable")
	}
	workloadUID, supervisorUID := annotations["openshell.ai/sandbox-runtime-workload-uid"], annotations["openshell.ai/sandbox-runtime-supervisor-uid"]
	if workloadUID == "" || supervisorUID == "" || workloadUID == supervisorUID || status.Annotations["internal.openshell.ai/compute-driver"] != "kubernetes" || status.Annotations["internal.openshell.ai/compute-runtime-identity"] != "kubernetes://"+namespace+"/"+string(cr.GetUID())+"/"+supervisorUID {
		return "", errors.New("native gateway and Kubernetes resource identities differ")
	}
	pods := &corev1.PodList{}
	if err := r.List(ctx, pods, client.InNamespace(namespace)); err != nil {
		return "", err
	}
	var workload, supervisor *corev1.Pod
	for i := range pods.Items {
		pod := &pods.Items[i]
		if string(pod.UID) == workloadUID {
			workload = pod
		}
		if string(pod.UID) == supervisorUID {
			supervisor = pod
		}
	}
	if workload == nil || supervisor == nil {
		return "", errors.New("native physical Pod pair unavailable")
	}
	if err := ValidatePod(*workload, cr.GetUID(), cr.GetName(), want.ID, "workload", image); err != nil {
		return "", err
	}
	if err := ValidatePod(*supervisor, cr.GetUID(), cr.GetName(), want.ID, "supervisor", supervisorImage); err != nil {
		return "", err
	}
	policies := &networkingv1.NetworkPolicyList{}
	if err := r.List(ctx, policies, client.InNamespace(namespace)); err != nil {
		return "", err
	}
	fence := WorkloadFenceSpec()
	control := ControlFenceSpec(want.ID)
	fenced, controlled := false, false
	// Ready/containment are checked independently above. Hash only immutable
	// process identity, not ancillary status fields populated asynchronously.
	process := func(pod *corev1.Pod) []any {
		s := pod.Status.ContainerStatuses[0]
		return []any{pod.UID, s.Name, s.ContainerID, s.ImageID, s.State.Running.StartedAt}
	}
	physical := []any{cr.GetUID(), annotations["openshell.ai/sandbox-runtime-generation"], process(workload), process(supervisor), status.MainProcessInstanceID, status.MainProcessStartedAt, status.RestartCount, status.Revision}
	fences := map[string]any{}
	for _, policy := range policies.Items {
		selector, err := metav1.LabelSelectorAsSelector(&policy.Spec.PodSelector)
		if err != nil {
			return "", err
		}
		if !selector.Matches(labels.Set(workload.Labels)) {
			continue
		}
		switch policy.Name {
		case "openshell-sandbox-workloads":
			if string(policy.UID) != annotations["openshell.ai/sandbox-runtime-network-policy-uid"] || strconv.FormatInt(policy.Generation, 10) != annotations["openshell.ai/sandbox-runtime-network-policy-generation"] || !reflect.DeepEqual(policy.Spec, fence) {
				return "", errors.New("native workload fence differs")
			}
			fenced = true
		case "os-control-" + want.ID:
			Owned := false
			for _, owner := range policy.OwnerReferences {
				if owner.Kind == "Sandbox" && owner.UID == cr.GetUID() {
					Owned = true
				}
			}
			if !Owned || string(policy.UID) != annotations["openshell.ai/sandbox-runtime-control-policy-uid"] || strconv.FormatInt(policy.Generation, 10) != annotations["openshell.ai/sandbox-runtime-control-policy-generation"] || !reflect.DeepEqual(policy.Spec, control) {
				return "", errors.New("native control fence differs")
			}
			controlled = true
		default:
			if len(policy.Spec.Ingress) > 0 || len(policy.Spec.Egress) > 0 {
				return "", errors.New("additional NetworkPolicy could bypass sandbox containment")
			}
		}
		fences[policy.Name] = []any{policy.UID, policy.Generation}
	}
	if !fenced || !controlled {
		return "", errors.New("native network fences unavailable")
	}
	physical = append(physical, fences) // JSON map keys are sorted independently of List order.
	raw, _ := json.Marshal(physical)
	return common.Hash(raw), nil
}

func WorkloadFenceSpec() networkingv1.NetworkPolicySpec {
	tcp := corev1.ProtocolTCP
	port := intstr.FromInt(5500)
	return networkingv1.NetworkPolicySpec{PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"openshell.ai/boundary-role": "workload"}}, PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress}, Ingress: []networkingv1.NetworkPolicyIngressRule{{From: []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"openshell.ai/boundary-role": "supervisor"}}}}, Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcp, Port: &port}}}}}
}

func ControlFenceSpec(id string) networkingv1.NetworkPolicySpec {
	tcp := corev1.ProtocolTCP
	port := intstr.FromInt(5500)
	peer := func(role string) networkingv1.NetworkPolicyPeer {
		return networkingv1.NetworkPolicyPeer{PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"openshell.ai/boundary-pair": id, "openshell.ai/boundary-role": role}}}
	}
	return networkingv1.NetworkPolicySpec{PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"openshell.ai/boundary-pair": id}}, PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress}, Ingress: []networkingv1.NetworkPolicyIngressRule{{From: []networkingv1.NetworkPolicyPeer{peer("workload")}, Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcp, Port: &port}}}}, Egress: []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{peer("supervisor")}, Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcp, Port: &port}}}}}
}

func PolicyReady(status Sandbox, expected []byte) error {
	if status.Phase != "Ready" || status.MainProcessInstanceID == "" || status.MainProcessStartedAt <= 0 || status.RestartCount != 0 || status.RestartPolicy != "never" || status.PolicySource != "sandbox" || status.Admission.State != "accepted" || status.Revision == 0 || status.Admission.PolicyVersion != status.Revision {
		return errors.New("native sandbox configuration or process unavailable")
	}
	if !reconciler.OpenShellPolicyMatches(expected, status.Policy) {
		return fmt.Errorf("native sandbox policy differs")
	}
	return nil
}
