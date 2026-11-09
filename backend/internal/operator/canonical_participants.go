// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	"encoding/json"
	"fmt"
	discoveryv1 "k8s.io/api/discovery/v1"
	"reflect"
	"strconv"
	"strings"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Route participants are checked from their installed artifacts and actual Pods,
// independently of whether their gate is already active. This forms a barrier
// for cyclic A2A graphs without granting a partially installed generation.
func (r *Reconciler) qualifyRouteParticipants(ctx context.Context, workload string, spec envoy.SidecarSpec) (bool, error) {
	if spec.Mediation == nil || spec.Mediation.Outbound == nil {
		return false, fmt.Errorf("generated outbound topology is absent")
	}
	required := map[string]bool{}
	routes := map[string][]envoy.Route{}
	visited := map[string]bool{workload: true}
	var collect func(envoy.SidecarSpec) error
	collect = func(profile envoy.SidecarSpec) error {
		if profile.Mediation == nil || profile.Mediation.Outbound == nil {
			return fmt.Errorf("participant topology is absent")
		}
		for _, route := range profile.Mediation.Outbound.Routes {
			kind := reconciler.AgentResource
			if route.Protocol == "mcp" {
				kind = reconciler.MCPResource
			}
			for name, member := range r.canonical.members {
				if member.Kind != kind {
					continue
				}
				id := member.AgentID
				if kind == reconciler.MCPResource {
					id = member.MCPServerID
				}
				if id != route.DestinationAgentID {
					continue
				}
				required[name] = true
				duplicate := false
				for _, previous := range routes[name] {
					if previous.UpstreamCluster == route.UpstreamCluster {
						duplicate = true
					}
				}
				if !duplicate {
					routes[name] = append(routes[name], route)
				}
				if !visited[name] {
					visited[name] = true
					var next envoy.SidecarSpec
					if json.Unmarshal([]byte(r.canonical.profiles[name]), &next) != nil {
						return fmt.Errorf("participant generated profile is invalid")
					}
					if err := collect(next); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}
	if err := collect(spec); err != nil {
		return false, err
	}
	for participant := range required {
		ready, err := r.qualifyCanonicalParticipant(ctx, participant)
		if err != nil {
			return false, err
		}
		if !ready {
			return false, nil
		}
		for _, route := range routes[participant] {
			ready, err := r.qualifyCanonicalService(ctx, route, participant)
			if err != nil || !ready {
				return false, err
			}
		}
	}
	return true, nil
}

func (r *Reconciler) expectedCanonicalHash(ctx context.Context, workload string) (string, error) {
	runtime := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: r.Config.Namespace, Name: r.Config.RuntimeConfigMap}, runtime); err != nil {
		return "", err
	}
	if runtime.Data == nil {
		runtime.Data = map[string]string{}
	}
	runtime.Data["IOC_KUBERNETES_ACTIVATION"] = "true"
	dep := &appsv1.Deployment{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: r.canonical.source.Data["namespace"], Name: workload}, dep); err != nil {
		return "", err
	}
	if dep.UID == "" || dep.DeletionTimestamp != nil {
		return "", fmt.Errorf("participant owner is unavailable")
	}
	if r.canonical.members[workload].Kind == reconciler.MCPResource {
		integration, err := r.mcpLoopbackIntegration(ctx, dep)
		if err != nil {
			return "", err
		}
		if integration != nil {
			runtime.Data["IOC_MCP_LOOPBACK_GUARD"] = integration.GuardImage
		}
	}
	secretVersion := ""
	if runtime.Data["AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL"] != "true" {
		name, writer := r.canonical.source.Data[workload+".journal-secret"], r.canonical.source.Data[workload+".journal-writer-uri-san"]
		if name == "" {
			name = r.canonical.source.Data["journal-secret"]
		}
		if writer == "" {
			writer = r.canonical.source.Data["journal-writer-uri-san"]
		}
		if !safeName(name) {
			return "", fmt.Errorf("participant journal credential reference is absent")
		}
		secret := &corev1.Secret{}
		if err := r.Get(ctx, types.NamespacedName{Namespace: r.canonical.source.Data["namespace"], Name: name}, secret); err != nil {
			return "", err
		}
		if err := validateJournalSecret(secret, writer, runtime.Data["AUDIT_JOURNAL_WRITER_IDENTITIES"]); err != nil {
			return "", err
		}
		secretVersion = secret.ResourceVersion
	}
	raw, ok := r.canonical.profiles[workload]
	if !ok {
		return "", fmt.Errorf("participant has no generated mediated profile")
	}
	profile := string(r.canonical.source.UID) + "\x00" + r.canonical.revision + "\x00" + string(dep.UID) + "\x00" + raw
	return configurationHash(profile, runtime.Data, r.Config.Release, secretVersion), nil
}
func (r *Reconciler) qualifyCanonicalParticipant(ctx context.Context, workload string) (bool, error) {
	namespace := r.canonical.source.Data["namespace"]
	name := BindingName(r.canonical.source.Name, workload)
	binding := Object(BindingGVK, namespace, name)
	if err := r.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	expected, err := r.expectedCanonicalHash(ctx, workload)
	if err != nil {
		return false, err
	}
	actual, _, _ := unstructured.NestedString(binding.Object, "spec", "configurationHash")
	owner, _, _ := unstructured.NestedString(binding.Object, "spec", "masUID")
	if actual != expected || owner != string(r.canonical.source.UID) || binding.GetUID() == "" {
		return false, nil
	}
	dep := &appsv1.Deployment{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: workload}, dep); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	uid, _, _ := unstructured.NestedString(binding.Object, "spec", "deploymentUID")
	if dep.DeletionTimestamp != nil || uid != string(dep.UID) || dep.Spec.Template.Labels[ownerLabel] != name || dep.Spec.Template.Annotations[hashAnnotation] != expected {
		return false, nil
	}
	if err := r.validateSelector(ctx, dep); err != nil {
		return false, err
	}
	desired := int32(1)
	if dep.Spec.Replicas != nil {
		desired = *dep.Spec.Replicas
	}
	if desired <= 0 || dep.Status.ObservedGeneration < dep.Generation || dep.Status.Replicas != desired || dep.Status.UpdatedReplicas != desired || dep.Status.ReadyReplicas != desired || (dep.Status.TerminatingReplicas != nil && *dep.Status.TerminatingReplicas != 0) {
		return false, nil
	}
	profile := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name + "-profile"}, profile); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	if profile.Labels[ownerLabel] != name || profile.Data["sidecar-spec.yaml"] != r.canonical.profiles[workload] {
		return false, nil
	}
	sa := dep.Spec.Template.Spec.ServiceAccountName
	if sa == "" || sa == "default" {
		return false, nil
	}
	role := &rbacv1.Role{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name + "-runtime"}, role); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	expectedRules := []rbacv1.PolicyRule{{APIGroups: []string{BindingGVK.Group}, Resources: []string{"mediationbindings"}, ResourceNames: []string{name}, Verbs: []string{"get"}}}
	if role.Labels[ownerLabel] != name || !reflect.DeepEqual(role.Rules, expectedRules) {
		return false, nil
	}
	roleBinding := &rbacv1.RoleBinding{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name + "-runtime"}, roleBinding); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	if roleBinding.Labels[ownerLabel] != name || roleBinding.RoleRef != (rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: role.Name}) || !reflect.DeepEqual(roleBinding.Subjects, []rbacv1.Subject{{Kind: "ServiceAccount", Name: sa, Namespace: namespace}}) {
		return false, nil
	}
	pods := &corev1.PodList{}
	if err := r.List(ctx, pods, client.InNamespace(namespace), client.MatchingLabels{ownerLabel: name}); err != nil {
		return false, err
	}
	if len(pods.Items) != int(desired) || r.Probe == nil {
		return false, nil
	}
	guard, err := r.canonicalGuardImage(ctx, dep)
	if err != nil {
		return false, err
	}
	for _, pod := range pods.Items {
		if pod.DeletionTimestamp != nil || pod.Annotations[hashAnnotation] != expected || !canonicalPodReady(pod) || !matchDeploymentSelector(dep, pod) || r.validateLocalPodOwner(ctx, pod, dep) != nil || validateCanonicalPodProtection(pod, dep, guard) != nil || validateAdmittedLocalArtifacts(pod, dep, r.Config.Release) != nil || validateCanonicalAdmission(pod, *dep, r.canonical.members[workload], r.canonical.ids.MASID) != nil {
			return false, nil
		}
		ips := []string{}
		for _, ip := range pod.Status.PodIPs {
			ips = append(ips, ip.IP)
		}
		if validateApprovedIPs(ips, pod.Status.PodIPs) != nil {
			return false, nil
		}
		proxy, _, err := r.Probe.Check(ctx, pod, r.Config.Release)
		if err != nil || !proxy {
			return false, err
		}
	}
	return true, nil
}

func (r *Reconciler) qualifyCanonicalService(ctx context.Context, route envoy.Route, workload string) (bool, error) {
	namespace := r.canonical.source.Data["namespace"]
	parts := strings.Split(route.UpstreamCluster, "|")
	suffix := "." + namespace + ".svc.cluster.local"
	if len(parts) != 4 || !strings.HasSuffix(parts[3], suffix) {
		return false, fmt.Errorf("participant route is outside the scoped Service topology")
	}
	service := strings.TrimSuffix(parts[3], suffix)
	port, err := strconv.Atoi(parts[1])
	if err != nil {
		return false, fmt.Errorf("participant Service port is invalid")
	}
	selected := &corev1.Service{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: service}, selected); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	dep := &appsv1.Deployment{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: workload}, dep); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	portName := ""
	targetPort := 0
	for _, selectedPort := range selected.Spec.Ports {
		if int(selectedPort.Port) != port {
			continue
		}
		if selectedPort.Protocol != "" && selectedPort.Protocol != corev1.ProtocolTCP {
			return false, nil
		}
		portName = selectedPort.Name
		targetPort = int(selectedPort.TargetPort.IntVal)
		if selectedPort.TargetPort.StrVal != "" {
			for _, container := range dep.Spec.Template.Spec.Containers {
				for _, named := range container.Ports {
					if named.Name == selectedPort.TargetPort.StrVal {
						targetPort = int(named.ContainerPort)
					}
				}
			}
		} else if targetPort == 0 {
			targetPort = port
		}
	}
	if targetPort == 0 {
		return false, nil
	}
	slices := &discoveryv1.EndpointSliceList{}
	if err := r.List(ctx, slices, client.InNamespace(namespace), client.MatchingLabels{discoveryv1.LabelServiceName: service}); err != nil {
		return false, err
	}
	pods := &corev1.PodList{}
	if err := r.List(ctx, pods, client.InNamespace(namespace), client.MatchingLabels{ownerLabel: BindingName(r.canonical.source.Name, workload)}); err != nil {
		return false, err
	}
	actual := map[types.UID]corev1.Pod{}
	for _, pod := range pods.Items {
		actual[pod.UID] = pod
	}
	seen := map[types.UID]bool{}
	for _, slice := range slices.Items {
		if len(slice.Endpoints) > 0 && !validEndpointSlicePort(slice, portName, targetPort) {
			return false, nil
		}
		for _, endpoint := range slice.Endpoints {
			if endpoint.Conditions.Ready == nil || !*endpoint.Conditions.Ready || endpoint.Conditions.Terminating != nil && *endpoint.Conditions.Terminating {
				continue
			}
			ref := endpoint.TargetRef
			if ref == nil || ref.Kind != "Pod" || ref.Namespace != "" && ref.Namespace != namespace {
				return false, nil
			}
			pod, ok := actual[ref.UID]
			if !ok || pod.Name != ref.Name {
				return false, nil
			}
			addresses := map[string]bool{}
			for _, ip := range pod.Status.PodIPs {
				addresses[ip.IP] = true
			}
			if len(endpoint.Addresses) == 0 {
				return false, nil
			}
			for _, ip := range endpoint.Addresses {
				if !addresses[ip] {
					return false, nil
				}
			}
			seen[pod.UID] = true
		}
	}
	return len(actual) > 0 && len(seen) == len(actual), nil
}
