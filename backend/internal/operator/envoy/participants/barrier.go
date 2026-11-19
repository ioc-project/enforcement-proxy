// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package participants

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	discovery "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/discovery"
	qualification "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/qualification"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
)

type Plan struct {
	Source   *corev1.ConfigMap
	IDs      reconciler.IdentityConfig
	Profiles map[string]string
	Members  map[string]reconciler.WorkloadIdentity
	Revision string
}

type Barrier struct {
	client.Reader
	Config common.Config
	Probe  qualification.Probe
	Plan   Plan
}

func (r *Barrier) GuardImage(ctx context.Context, dep *appsv1.Deployment) (string, error) {
	if r.Plan.Members[dep.Name].Kind != reconciler.MCPResource {
		return "", nil
	}
	integration, err := (&discovery.Discovery{Reader: r.Reader, Config: r.Config}).Loopback(ctx, dep)
	if err != nil {
		return "", err
	}
	if integration == nil {
		return "", nil
	}
	return integration.GuardImage, nil
}

// Route participants are checked from their installed artifacts and actual Pods,
// independently of whether their gate is already active. This forms a barrier
// for cyclic A2A graphs without granting a partially installed generation.
func (r *Barrier) Qualify(ctx context.Context, workload string, spec envoy.SidecarSpec) (bool, error) {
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
			for name, member := range r.Plan.Members {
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
					if json.Unmarshal([]byte(r.Plan.Profiles[name]), &next) != nil {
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
		ready, err := r.participant(ctx, participant)
		if err != nil {
			return false, err
		}
		if !ready {
			return false, nil
		}
		for _, route := range routes[participant] {
			ready, err := r.service(ctx, route, participant)
			if err != nil || !ready {
				return false, err
			}
		}
	}
	return true, nil
}

func (r *Barrier) expectedHash(ctx context.Context, workload string) (string, error) {
	runtime := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: r.Config.Namespace, Name: r.Config.RuntimeConfigMap}, runtime); err != nil {
		return "", err
	}
	if runtime.Data == nil {
		runtime.Data = map[string]string{}
	}
	runtime.Data["IOC_KUBERNETES_ACTIVATION"] = "true"
	dep := &appsv1.Deployment{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: r.Plan.Source.Data["namespace"], Name: workload}, dep); err != nil {
		return "", err
	}
	if dep.UID == "" || dep.DeletionTimestamp != nil {
		return "", fmt.Errorf("participant owner is unavailable")
	}
	if r.Plan.Members[workload].Kind == reconciler.MCPResource {
		integration, err := (&discovery.Discovery{Reader: r.Reader, Config: r.Config}).Loopback(ctx, dep)
		if err != nil {
			return "", err
		}
		if integration != nil {
			runtime.Data["IOC_MCP_LOOPBACK_GUARD"] = integration.GuardImage
		}
	}
	raw, ok := r.Plan.Profiles[workload]
	if !ok {
		return "", fmt.Errorf("participant has no generated mediated profile")
	}
	profile := string(r.Plan.Source.UID) + "\x00" + r.Plan.Revision + "\x00" + string(dep.UID) + "\x00" + raw
	providers, err := (&discovery.Discovery{Reader: r.Reader, Config: r.Config}).ProviderTLS(ctx, dep)
	if err != nil {
		return "", err
	}
	if len(providers) > 0 {
		encoded, _ := json.Marshal(providers)
		profile += "\x00" + string(encoded)
	}
	return common.ConfigurationHash(profile, runtime.Data, r.Config.Release), nil
}

func (r *Barrier) participant(ctx context.Context, workload string) (bool, error) {
	namespace := r.Plan.Source.Data["namespace"]
	name := kube.BindingName(r.Plan.Source.Name, workload)
	binding := kube.Object(kube.BindingGVK, namespace, name)
	if err := r.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	expected, err := r.expectedHash(ctx, workload)
	if err != nil {
		return false, err
	}
	actual, _, _ := unstructured.NestedString(binding.Object, "spec", "configurationHash")
	owner, _, _ := unstructured.NestedString(binding.Object, "spec", "masUID")
	if actual != expected || owner != string(r.Plan.Source.UID) || binding.GetUID() == "" {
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
	if dep.DeletionTimestamp != nil || uid != string(dep.UID) || dep.Spec.Template.Labels[kube.OwnerLabel] != name || dep.Spec.Template.Annotations[kube.HashAnnotation] != expected {
		return false, nil
	}
	if err := (&qualification.Runtime{Reader: r.Reader, Config: r.Config, Probe: r.Probe}).ValidateSelector(ctx, dep); err != nil {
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
	if profile.Labels[kube.OwnerLabel] != name || profile.Data["sidecar-spec.yaml"] != r.Plan.Profiles[workload] {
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
	expectedRules := []rbacv1.PolicyRule{{APIGroups: []string{kube.BindingGVK.Group}, Resources: []string{"mediationbindings"}, ResourceNames: []string{name}, Verbs: []string{"get"}}}
	if role.Labels[kube.OwnerLabel] != name || !reflect.DeepEqual(role.Rules, expectedRules) {
		return false, nil
	}
	roleBinding := &rbacv1.RoleBinding{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name + "-runtime"}, roleBinding); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	if roleBinding.Labels[kube.OwnerLabel] != name || roleBinding.RoleRef != (rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: role.Name}) || !reflect.DeepEqual(roleBinding.Subjects, []rbacv1.Subject{{Kind: "ServiceAccount", Name: sa, Namespace: namespace}}) {
		return false, nil
	}
	pods := &corev1.PodList{}
	if err := r.List(ctx, pods, client.InNamespace(namespace), client.MatchingLabels{kube.OwnerLabel: name}); err != nil {
		return false, err
	}
	if len(pods.Items) != int(desired) || r.Probe == nil {
		return false, nil
	}
	guard, err := r.GuardImage(ctx, dep)
	if err != nil {
		return false, err
	}
	for _, pod := range pods.Items {
		if pod.DeletionTimestamp != nil || pod.Annotations[kube.HashAnnotation] != expected || !kube.PodReady(pod) || !kube.MatchDeploymentSelector(dep, pod) || kube.ValidatePodOwner(ctx, r, pod, dep) != nil || qualification.ValidateCanonicalPodProtection(pod, dep, guard) != nil || qualification.ValidateAdmittedLocalArtifacts(pod, dep, r.Config.Release) != nil || kube.ValidateAdmission(pod, *dep, r.Plan.Members[workload], r.Plan.IDs.MASID) != nil {
			return false, nil
		}
		ips := []string{}
		for _, ip := range pod.Status.PodIPs {
			ips = append(ips, ip.IP)
		}
		if qualification.ValidateApprovedIPs(ips, pod.Status.PodIPs) != nil {
			return false, nil
		}
		proxy, _, err := r.Probe.Check(ctx, pod, r.Config.Release)
		if err != nil || !proxy {
			return false, err
		}
	}
	return true, nil
}

func (r *Barrier) service(ctx context.Context, route envoy.Route, workload string) (bool, error) {
	namespace := r.Plan.Source.Data["namespace"]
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
	if err := r.List(ctx, pods, client.InNamespace(namespace), client.MatchingLabels{kube.OwnerLabel: kube.BindingName(r.Plan.Source.Name, workload)}); err != nil {
		return false, err
	}
	actual := map[types.UID]corev1.Pod{}
	for _, pod := range pods.Items {
		actual[pod.UID] = pod
	}
	seen := map[types.UID]bool{}
	for _, slice := range slices.Items {
		if len(slice.Endpoints) > 0 && !kube.ValidEndpointSlicePort(slice, portName, targetPort) {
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
