// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func boolPointer(v bool) *bool { return &v }
func shadiProjection(name, host string) (corev1.Volume, corev1.VolumeMount) {
	mode := int32(0440)
	return corev1.Volume{Name: "shadi-cred-" + hash([]byte(host))[:10], VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{DefaultMode: &mode, Sources: []corev1.VolumeProjection{{Secret: &corev1.SecretProjection{LocalObjectReference: corev1.LocalObjectReference{Name: name}}}, {ConfigMap: &corev1.ConfigMapProjection{LocalObjectReference: corev1.LocalObjectReference{Name: name}}}}}}}, corev1.VolumeMount{Name: "shadi-cred-" + hash([]byte(host))[:10], MountPath: "/credentials", ReadOnly: true}
}
func shadiContainerSecurity() *corev1.SecurityContext {
	uid := int64(65532)
	return &corev1.SecurityContext{RunAsNonRoot: boolPointer(true), RunAsUser: &uid, AllowPrivilegeEscalation: boolPointer(false), ReadOnlyRootFilesystem: boolPointer(true), Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}
}
func setSHADiEnv(container *corev1.Container, values map[string]string) {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		next := corev1.EnvVar{Name: key, Value: values[key]}
		found := false
		for i, env := range container.Env {
			if env.Name == key {
				container.Env[i] = next
				found = true
			}
		}
		if !found {
			container.Env = append(container.Env, next)
		}
	}
}
func addSHADiVolume(pod *corev1.PodSpec, volume corev1.Volume) error {
	for _, old := range pod.Volumes {
		if old.Name == volume.Name {
			if !reflect.DeepEqual(old, volume) {
				return fmt.Errorf("protected SHADi volume collision")
			}
			return nil
		}
	}
	pod.Volumes = append(pod.Volumes, volume)
	return nil
}

func canonicalSHADiTemplate(dep *appsv1.Deployment, identity reconciler.WorkloadIdentity, mas, binding string, plan reconciler.HTTPPlan, images map[string]string) (*appsv1.Deployment, error) {
	next := dep.DeepCopy()
	pod := &next.Spec.Template.Spec
	if pod.HostNetwork || pod.HostPID || pod.HostIPC || pod.ShareProcessNamespace != nil && *pod.ShareProcessNamespace {
		return nil, fmt.Errorf("shared host/process namespace not supported")
	}
	for _, v := range pod.Volumes {
		if v.HostPath != nil {
			return nil, fmt.Errorf("host mounts not supported")
		}
	}
	if next.Spec.Template.Annotations == nil {
		next.Spec.Template.Annotations = map[string]string{}
	}
	prior := map[string]bool{}
	if raw := next.Spec.Template.Annotations[shadiContainersAnnotation]; raw != "" && json.Unmarshal([]byte(raw), &prior) != nil {
		return nil, fmt.Errorf("invalid owned host ledger")
	}
	// Credential projections from an older immutable generation are replaced only
	// after the old binding has been revoked by the caller.
	volumes := pod.Volumes[:0]
	for _, v := range pod.Volumes {
		if !strings.HasPrefix(v.Name, "shadi-cred-") {
			volumes = append(volumes, v)
		}
	}
	pod.Volumes = volumes
	apps := []corev1.Container{}
	for _, container := range pod.Containers {
		if prior[container.Name] {
			continue
		}
		if container.Name == "istio-proxy" {
			return nil, fmt.Errorf("SHADi workload must not share an independently managed Istio adapter")
		}
		if container.SecurityContext != nil && container.SecurityContext.Privileged != nil && *container.SecurityContext.Privileged {
			return nil, fmt.Errorf("privileged application cannot protect host credentials")
		}
		apps = append(apps, container)
	}
	pod.Containers = apps
	inits := pod.InitContainers[:0]
	for _, init := range pod.InitContainers {
		owned := false
		for host := range prior {
			if init.Name == shadiInitName(host) {
				owned = true
			}
		}
		if !owned {
			inits = append(inits, init)
		}
	}
	pod.InitContainers = inits
	for _, init := range pod.InitContainers {
		guard := identity.Kind == reconciler.MCPResource && digestImage.MatchString(images["MCP_GUARD_IMAGE"]) && validMCPGuard(init, images["MCP_GUARD_IMAGE"])
		if init.SecurityContext != nil && (init.SecurityContext.Privileged != nil && *init.SecurityContext.Privileged || init.SecurityContext.Capabilities != nil && len(init.SecurityContext.Capabilities.Add) > 0) && !guard {
			return nil, fmt.Errorf("unqualified privileged initializer")
		}
		for _, mount := range init.VolumeMounts {
			if strings.HasPrefix(mount.Name, "shadi-cred-") || mount.Name == "ioc-api" {
				return nil, fmt.Errorf("foreign initializer cannot mount trusted credentials")
			}
		}
	}
	if err := patchCanonicalEnvironment(next, identity, mas); err != nil {
		return nil, err
	}
	owned := map[string]bool{}
	for _, key := range shadiHostKeys(plan) {
		h := plan.SHADi.Hosts[key]
		if h.Workload != dep.Name {
			continue
		}
		for _, app := range pod.Containers {
			if app.Name == key {
				return nil, fmt.Errorf("trusted host container name already used")
			}
		}
		owned[key] = true
		image := images["SHADI_HOST_IMAGE"]
		if h.Role == "client" || h.Role == "server" {
			image = images["SHADI_MCP_HOST_IMAGE"]
		}
		container := corev1.Container{Name: key, Image: image, ImagePullPolicy: corev1.PullIfNotPresent, SecurityContext: shadiContainerSecurity(), TerminationMessagePath: "/dev/termination-log", TerminationMessagePolicy: corev1.TerminationMessageReadFile}
		env := map[string]string{"MAS_ID": mas, "WORKSPACE": "default"}
		if identity.Kind == reconciler.AgentResource {
			env["AGENT_ID"] = identity.AgentID
		} else {
			env["MCP_SERVER_ID"] = identity.MCPServerID
		}
		if h.Role == "client" || h.Role == "server" {
			env["MCP_ROLE"] = h.Role
		} else {
			env["HOST_ROLE"] = h.Role
			if h.Executor != "" {
				env["HOST_EXECUTOR_URL"] = h.Executor
			}
		}
		setSHADiEnv(&container, env)
		volume, mount := shadiProjection(shadiDirectoryName(binding, plan.Generation, key), key)
		volume.VolumeSource = corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}
		pod.Volumes = append(pod.Volumes, volume)
		initializer := corev1.Container{Name: shadiInitName(key), Image: image, ImagePullPolicy: corev1.PullIfNotPresent, Command: []string{"python3", "-c", shadiCredentialWait}, SecurityContext: shadiContainerSecurity(), TerminationMessagePath: "/dev/termination-log", TerminationMessagePolicy: corev1.TerminationMessageReadFile, VolumeMounts: []corev1.VolumeMount{{Name: volume.Name, MountPath: "/credentials"}}}
		pod.InitContainers = append(pod.InitContainers, initializer)
		container.VolumeMounts = append(container.VolumeMounts, mount, corev1.VolumeMount{Name: "ioc-api", MountPath: "/etc/sidecar/api", ReadOnly: true}, corev1.VolumeMount{Name: "ioc-pod", MountPath: "/etc/sidecar/pod", ReadOnly: true})
		temp := corev1.Volume{Name: "shadi-tmp-" + hash([]byte(key))[:10], VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}
		if err := addSHADiVolume(pod, temp); err != nil {
			return nil, err
		}
		container.VolumeMounts = append(container.VolumeMounts, corev1.VolumeMount{Name: temp.Name, MountPath: "/tmp"})
		if h.Role == "ingress" || h.Role == "client" {
			volume := corev1.Volume{Name: "shadi-" + hash([]byte(key))[:12], VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}
			if err := addSHADiVolume(pod, volume); err != nil {
				return nil, err
			}
			container.VolumeMounts = append(container.VolumeMounts, corev1.VolumeMount{Name: volume.Name, MountPath: "/run/host"})
			target := "/run/host"
			if h.Role == "client" {
				target = "/run/mcp"
			}
			for i := range pod.Containers {
				found := false
				for _, m := range pod.Containers[i].VolumeMounts {
					if m.MountPath == target {
						if m.Name != volume.Name {
							return nil, fmt.Errorf("application IPC path collision")
						}
						found = true
					}
				}
				if !found {
					pod.Containers[i].VolumeMounts = append(pod.Containers[i].VolumeMounts, corev1.VolumeMount{Name: volume.Name, MountPath: target})
				}
			}
		}
		if h.Role == "ingress" {
			container.ReadinessProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"python3", "-c", "from pathlib import Path; assert Path('/tmp/ready').is_file()"}}}, PeriodSeconds: 2, TimeoutSeconds: 1, SuccessThreshold: 1, FailureThreshold: 3}
		} else if h.Role == "client" {
			container.ReadinessProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"python3", "-c", "from pathlib import Path; assert Path('/run/host/mcp.sock').is_socket()"}}}, PeriodSeconds: 2, TimeoutSeconds: 1, SuccessThreshold: 1, FailureThreshold: 3}
		} else {
			port := h.ListenPort
			if port == 0 {
				port = 46357
			}
			container.ReadinessProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromInt(port)}}, PeriodSeconds: 2, TimeoutSeconds: 1, SuccessThreshold: 1, FailureThreshold: 3}
		}
		pod.Containers = append(pod.Containers, container)
	}
	for i := range pod.Containers {
		if !owned[pod.Containers[i].Name] {
			setSHADiEnv(&pod.Containers[i], plan.Workloads[dep.Name].Environment)
		}
	}
	raw, _ := json.Marshal(owned)
	next.Spec.Template.Annotations[shadiContainersAnnotation] = string(raw)
	next.Spec.Template.Annotations[hashAnnotation] = plan.Generation
	next.Spec.Template.Annotations["sidecar.istio.io/inject"] = "false"
	if next.Spec.Template.Labels == nil {
		next.Spec.Template.Labels = map[string]string{}
	}
	if owner := next.Spec.Template.Labels[ownerLabel]; owner != "" && owner != binding {
		return nil, fmt.Errorf("workload already bound")
	}
	next.Spec.Template.Labels[ownerLabel] = binding
	if pod.ServiceAccountName == "" || pod.ServiceAccountName == "default" {
		pod.ServiceAccountName = binding + "-" + hash([]byte(dep.Name))[:8]
	}
	for _, volume := range canonicalSHADiAPIVolumes() {
		if err := addSHADiVolume(pod, volume); err != nil {
			return nil, err
		}
	}
	pod.AutomountServiceAccountToken = boolPointer(false)
	group := int64(65532)
	if pod.SecurityContext == nil {
		pod.SecurityContext = &corev1.PodSecurityContext{}
	}
	if pod.SecurityContext.FSGroup != nil && *pod.SecurityContext.FSGroup != group {
		return nil, fmt.Errorf("incompatible credential group")
	}
	pod.SecurityContext.FSGroup = &group
	sort.Slice(pod.Volumes, func(i, j int) bool { return pod.Volumes[i].Name < pod.Volumes[j].Name })
	return next, nil
}

func canonicalSHADiVerifier(namespace, binding string, plan reconciler.HTTPPlan, runtime map[string]string) *appsv1.Deployment {
	replicas := int32(1)
	uid := int64(65532)
	tokenExpiration := int64(600)
	mode := int32(0440)
	labels := map[string]string{ownerLabel: binding, "ioc.cisco.com/shadi-role": "verifier"}
	container := corev1.Container{Name: "verifier", Image: runtime["SHADI_VERIFIER_IMAGE"], ImagePullPolicy: corev1.PullIfNotPresent, SecurityContext: shadiContainerSecurity(), TerminationMessagePath: "/dev/termination-log", TerminationMessagePolicy: corev1.TerminationMessageReadFile}
	values := map[string]string{}
	for key, value := range runtime {
		if strings.HasPrefix(key, "CF_ENFORCEMENT_") || strings.HasPrefix(key, "AUDIT_") || key == "MAX_MEDIATED_BODY_BYTES" || key == "ENFORCEMENT_FAILURE_POSTURE" || key == "LOG_FORMAT" || key == "LOG_LEVEL" {
			values[key] = value
		}
	}
	for key, value := range plan.SHADi.Verifier.Environment {
		values[key] = value
	}
	setSHADiEnv(&container, values)
	volume, mount := shadiProjection(shadiDirectoryName(binding, plan.Generation, "verifier"), "verifier")
	container.VolumeMounts = []corev1.VolumeMount{mount, {Name: "ioc-api", MountPath: "/etc/sidecar/api", ReadOnly: true}, {Name: "ioc-pod", MountPath: "/etc/sidecar/pod", ReadOnly: true}}
	container.ReadinessProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"/ioc-shadi-verifier", "--healthcheck"}}}, PeriodSeconds: 2, TimeoutSeconds: 2, SuccessThreshold: 1, FailureThreshold: 3}
	return &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: binding + "-verifier", Namespace: namespace, Labels: labels}, Spec: appsv1.DeploymentSpec{Replicas: &replicas, Selector: &metav1.LabelSelector{MatchLabels: labels}, Strategy: appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType}, Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels, Annotations: map[string]string{hashAnnotation: plan.Generation, "sidecar.istio.io/inject": "false"}}, Spec: corev1.PodSpec{ServiceAccountName: binding + "-verifier", AutomountServiceAccountToken: boolPointer(false), SecurityContext: &corev1.PodSecurityContext{RunAsNonRoot: boolPointer(true), RunAsUser: &uid, RunAsGroup: &uid, FSGroup: &uid}, Containers: []corev1.Container{container}, Volumes: []corev1.Volume{volume, {Name: "ioc-api", VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{DefaultMode: &mode, Sources: []corev1.VolumeProjection{{ServiceAccountToken: &corev1.ServiceAccountTokenProjection{Path: "token", ExpirationSeconds: &tokenExpiration}}, {ConfigMap: &corev1.ConfigMapProjection{LocalObjectReference: corev1.LocalObjectReference{Name: "kube-root-ca.crt"}, Items: []corev1.KeyToPath{{Key: "ca.crt", Path: "ca.crt"}}}}}}}}, {Name: "ioc-pod", VolumeSource: corev1.VolumeSource{DownwardAPI: &corev1.DownwardAPIVolumeSource{DefaultMode: &mode, Items: []corev1.DownwardAPIVolumeFile{{Path: "uid", FieldRef: &corev1.ObjectFieldSelector{APIVersion: "v1", FieldPath: "metadata.uid"}}}}}}}}}}}
}

func (r *Reconciler) ensureSHADiNetworkPolicy(ctx context.Context, namespace, binding string) error {
	tcp := corev1.ProtocolTCP
	// Only trusted transport/verifier listeners are reachable between the selected
	// MAS Pods. HTTP executors use loopback and cannot be reached through the old
	// application Service. Egress remains the existing installation policy.
	policy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: binding, Namespace: namespace, Labels: map[string]string{ownerLabel: binding}}, Spec: networkingv1.NetworkPolicySpec{PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{ownerLabel: binding}}, PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}, Ingress: []networkingv1.NetworkPolicyIngressRule{{From: []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{ownerLabel: binding}}}}, Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcp, Port: intstrPointer(8443)}, {Protocol: &tcp, Port: intstrPointer(46357)}, {Protocol: &tcp, Port: intstrPointer(46358)}}}}}}
	return r.upsertSHADiObject(ctx, policy, binding)
}
func intstrPointer(port int) *intstr.IntOrString { value := intstr.FromInt(port); return &value }

func shadiHostKeys(plan reconciler.HTTPPlan) []string {
	keys := make([]string, 0, len(plan.SHADi.Hosts))
	for key := range plan.SHADi.Hosts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func canonicalSHADiAPIVolumes() []corev1.Volume {
	expiration := int64(600)
	mode := int32(0440)
	return []corev1.Volume{{Name: "ioc-api", VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{DefaultMode: &mode, Sources: []corev1.VolumeProjection{{ServiceAccountToken: &corev1.ServiceAccountTokenProjection{Path: "token", ExpirationSeconds: &expiration}}, {ConfigMap: &corev1.ConfigMapProjection{LocalObjectReference: corev1.LocalObjectReference{Name: "kube-root-ca.crt"}, Items: []corev1.KeyToPath{{Key: "ca.crt", Path: "ca.crt"}}}}}}}}, {Name: "ioc-pod", VolumeSource: corev1.VolumeSource{DownwardAPI: &corev1.DownwardAPIVolumeSource{DefaultMode: &mode, Items: []corev1.DownwardAPIVolumeFile{{Path: "uid", FieldRef: &corev1.ObjectFieldSelector{APIVersion: "v1", FieldPath: "metadata.uid"}}}}}}}
}

func (r *Reconciler) ensureSHADiRuntimeAccess(ctx context.Context, dep *appsv1.Deployment, binding string) error {
	sa := dep.Spec.Template.Spec.ServiceAccountName
	if sa == "" || sa == "default" {
		return fmt.Errorf("dedicated runtime ServiceAccount required")
	}
	deployments := &appsv1.DeploymentList{}
	if err := r.List(ctx, deployments, client.InNamespace(dep.Namespace)); err != nil {
		return err
	}
	for _, other := range deployments.Items {
		if other.Name != dep.Name && other.Spec.Template.Spec.ServiceAccountName == sa {
			return fmt.Errorf("trusted runtime ServiceAccount is shared")
		}
	}
	role := &rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: binding + "-runtime", Namespace: dep.Namespace, Labels: map[string]string{ownerLabel: binding}}, Rules: []rbacv1.PolicyRule{{APIGroups: []string{BindingGVK.Group}, Resources: []string{"mediationbindings"}, ResourceNames: []string{binding}, Verbs: []string{"get"}}}}
	rb := &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: binding + "-runtime-" + hash([]byte(sa))[:8], Namespace: dep.Namespace, Labels: map[string]string{ownerLabel: binding}}, RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: role.Name}, Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Name: sa, Namespace: dep.Namespace}}}
	for _, desired := range []client.Object{role, rb} {
		existing := desired.DeepCopyObject().(client.Object)
		if err := r.Get(ctx, client.ObjectKeyFromObject(desired), existing); apierrors.IsNotFound(err) {
			if err := r.Create(ctx, desired); err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else {
			if existing.GetLabels()[ownerLabel] != binding {
				return fmt.Errorf("runtime access ownership differs")
			}
			switch value := existing.(type) {
			case *rbacv1.Role:
				if !reflect.DeepEqual(value.Rules, role.Rules) {
					return fmt.Errorf("runtime Role privileges differ")
				}
			case *rbacv1.RoleBinding:
				if !reflect.DeepEqual(value.RoleRef, rb.RoleRef) || !reflect.DeepEqual(value.Subjects, rb.Subjects) {
					return fmt.Errorf("runtime RoleBinding privileges differ")
				}
			}
		}
	}
	return nil
}

func (r *Reconciler) ensureSHADiWorkloadPolicy(ctx context.Context, dep *appsv1.Deployment, binding string) error {
	tcp := corev1.ProtocolTCP
	policy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: binding + "-workload-" + hash([]byte(dep.Name))[:8], Namespace: dep.Namespace, Labels: map[string]string{ownerLabel: binding}}, Spec: networkingv1.NetworkPolicySpec{PodSelector: *dep.Spec.Selector.DeepCopy(), PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}, Ingress: []networkingv1.NetworkPolicyIngressRule{{From: []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{ownerLabel: binding}}}}, Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcp, Port: intstrPointer(46357)}, {Protocol: &tcp, Port: intstrPointer(46358)}}}}}}
	return r.upsertSHADiObject(ctx, policy, binding)
}
