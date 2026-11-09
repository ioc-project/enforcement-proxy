// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	"fmt"
	"net/netip"
	"reflect"
	"strings"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/envoy"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/yaml"
)

func parsedLocalRouteIdentity(spec envoy.SidecarSpec) (*envoy.WorkloadIdentity, error) {
	var identity *envoy.WorkloadIdentity
	if spec.Mediation == nil || spec.Mediation.Outbound == nil {
		return nil, nil
	}
	for _, route := range spec.Mediation.Outbound.Routes {
		if route.SourceMode == "istio_local_workload" {
			if identity != nil && *identity != *route.LocalWorkload {
				return nil, fmt.Errorf("local routes must bind one workload")
			}
			identity = route.LocalWorkload
		}
	}
	return identity, nil
}

func (r *Reconciler) validateLocalPodOwner(ctx context.Context, pod corev1.Pod, dep *appsv1.Deployment) error {
	owner := pod.GetOwnerReferences()
	if len(owner) != 1 || owner[0].Controller == nil || !*owner[0].Controller || owner[0].Kind != "ReplicaSet" {
		return fmt.Errorf("approved Pod owner is not ReplicaSet")
	}
	rs := &appsv1.ReplicaSet{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: pod.Namespace, Name: owner[0].Name}, rs); err != nil {
		return err
	}
	owners := rs.GetOwnerReferences()
	if rs.UID != owner[0].UID || len(owners) != 1 || owners[0].UID != dep.UID || owners[0].Kind != "Deployment" || owners[0].Controller == nil || !*owners[0].Controller {
		return fmt.Errorf("approved Pod belongs to another Deployment")
	}
	return nil
}

func volumeIndex(volumes []corev1.Volume) map[string]corev1.Volume {
	out := map[string]corev1.Volume{}
	for _, v := range volumes {
		out[v.Name] = v
	}
	return out
}

func validateAdmittedLocalArtifacts(pod corev1.Pod, dep *appsv1.Deployment, release Release) error {
	if err := validateProxyInjectionOwner(dep.Spec.Template.Spec); err != nil {
		return err
	}
	if err := validateQualifiedRedirectAnnotations(dep.Spec.Template.Annotations); err != nil {
		return err
	}
	if err := validateQualifiedRedirectAnnotations(pod.Annotations); err != nil {
		return err
	}
	volumes := volumeIndex(pod.Spec.Volumes)
	expectedVolumes := volumeIndex(dep.Spec.Template.Spec.Volumes)
	// The UID/hash/namespace files must be kubelet facts, not asserted files.
	if !ownedVolume(pod.Spec.Volumes, localIdentityVolume()) {
		return fmt.Errorf("admitted identity projection differs from protected template")
	}
	proxy := corev1.Container{}
	for _, c := range pod.Spec.Containers {
		if c.Name == "istio-proxy" {
			proxy = c
		}
	}
	if proxy.Image != release.ProxyImage {
		return fmt.Errorf("unexpected proxy artifact")
	}
	paths := map[string]string{"ioc-pod": "/etc/sidecar/pod", "ioc-profile": "/etc/sidecar/profile", "ioc-plugins": "/etc/sidecar/plugins", "ioc-wasm": "/etc/sidecar/wasm"}
	if _, exists := expectedVolumes["ioc-api"]; exists {
		paths["ioc-api"] = "/etc/sidecar/api"
	}
	for name, path := range paths {
		expected, ok := expectedVolumes[name]
		if !ok || !ownedVolume(pod.Spec.Volumes, expected) {
			return fmt.Errorf("admitted protected volume differs from protected template")
		}
		found := false
		for _, mount := range proxy.VolumeMounts {
			if mount.Name == name {
				if mount.MountPath != path || !mount.ReadOnly || mount.SubPath != "" || mount.SubPathExpr != "" || mount.MountPropagation != nil && *mount.MountPropagation != corev1.MountPropagationNone {
					return fmt.Errorf("unsafe admitted proxy mount")
				}
				found = true
			} else if mount.MountPath == path || strings.HasPrefix(path, strings.TrimRight(mount.MountPath, "/")+"/") || strings.HasPrefix(mount.MountPath, path+"/") {
				return fmt.Errorf("admitted proxy mount shadows protected path")
			}
		}
		if !found {
			return fmt.Errorf("missing admitted proxy mount")
		}
	}
	expectedInstallers := map[string]corev1.Container{}
	for _, c := range dep.Spec.Template.Spec.InitContainers {
		expectedInstallers[c.Name] = c
	}
	seen := map[string]bool{}
	for _, actual := range pod.Spec.InitContainers {
		if actual.Name == "istio-init" {
			return fmt.Errorf("local workload mode requires administrator-qualified Istio CNI, not Pod iptables init")
		}
		if actual.Name != "ioc-go-install" && actual.Name != "ioc-wasm-install" {
			continue
		}
		expected, ok := expectedInstallers[actual.Name]
		if !ok {
			return fmt.Errorf("unexpected trusted installer")
		}
		mounts := []corev1.VolumeMount{}
		for _, mount := range actual.VolumeMounts {
			if strings.HasPrefix(mount.Name, "kube-api-access-") && mount.MountPath == "/var/run/secrets/kubernetes.io/serviceaccount" && mount.ReadOnly {
				continue
			}
			mounts = append(mounts, mount)
		}
		if !reflect.DeepEqual(expected.RestartPolicy, actual.RestartPolicy) || !reflect.DeepEqual(expected.Lifecycle, actual.Lifecycle) || !reflect.DeepEqual(expected.ReadinessProbe, actual.ReadinessProbe) || !reflect.DeepEqual(expected.LivenessProbe, actual.LivenessProbe) || !reflect.DeepEqual(expected.StartupProbe, actual.StartupProbe) || expected.Image != actual.Image || !reflect.DeepEqual(expected.Command, actual.Command) || !reflect.DeepEqual(expected.Args, actual.Args) || !reflect.DeepEqual(expected.VolumeMounts, mounts) || !reflect.DeepEqual(expected.Env, actual.Env) || !reflect.DeepEqual(expected.EnvFrom, actual.EnvFrom) || !reflect.DeepEqual(expected.VolumeDevices, actual.VolumeDevices) || expected.WorkingDir != actual.WorkingDir || !reflect.DeepEqual(expected.SecurityContext, actual.SecurityContext) {
			return fmt.Errorf("trusted installer does not match protected template")
		}
		for _, mount := range mounts {
			expected, ok := expectedVolumes[mount.Name]
			if _, exists := volumes[mount.Name]; !ok || !exists || !ownedVolume(pod.Spec.Volumes, expected) {
				return fmt.Errorf("trusted installer volume differs from protected template")
			}
		}
		if actual.Name == "ioc-go-install" && actual.Image != release.GoImage || actual.Name == "ioc-wasm-install" && actual.Image != release.WasmImage {
			return fmt.Errorf("unexpected trusted init artifact")
		}
		seen[actual.Name] = true
	}
	for _, name := range []string{"ioc-go-install", "ioc-wasm-install"} {
		if !seen[name] {
			return fmt.Errorf("missing trusted installer")
		}
	}
	return nil
}

// The qualified mesh injects the proxy into Pods, never the owner's Deployment
// template. An owner-defined proxy can merge arbitrary execution hooks into that
// privileged transport role even while retaining the qualified image and filters.
func validateProxyInjectionOwner(spec corev1.PodSpec) error {
	for _, containers := range [][]corev1.Container{spec.Containers, spec.InitContainers} {
		for _, container := range containers {
			if container.Name == "istio-proxy" {
				return fmt.Errorf("native proxy must be supplied by qualified mesh injection")
			}
		}
	}
	return nil
}

func validateApprovedIPs(ips []string, actual []corev1.PodIP) error {
	if len(ips) == 0 || len(ips) != len(actual) {
		return fmt.Errorf("approved Pod IPs mismatch")
	}
	actualIPs := map[string]bool{}
	for _, ip := range actual {
		actualIPs[ip.IP] = true
	}
	seen := map[string]bool{}
	for _, ip := range ips {
		addr, err := netip.ParseAddr(ip)
		if err != nil || addr.IsUnspecified() || addr.IsLoopback() || seen[ip] {
			return fmt.Errorf("invalid approved Pod IP")
		}
		if !actualIPs[ip] {
			return fmt.Errorf("approved Pod IPs mismatch")
		}
		seen[ip] = true
	}
	return nil
}

var protectedVolumeNames = map[string]bool{
	"ioc-api": true, "ioc-profile": true, "ioc-pod": true, "ioc-plugins": true, "ioc-wasm": true, "ioc-journal": true,
	"istio-envoy": true, "istio-data": true, "istio-token": true, "workload-socket": true, "credential-socket": true, "workload-certs": true,
}

func validateLocalPodProtection(pod corev1.Pod) error {
	if err := validateQualifiedRedirectAnnotations(pod.Annotations); err != nil {
		return err
	}
	if pod.Spec.HostNetwork || pod.Spec.HostPID || pod.Spec.HostIPC || pod.Spec.ShareProcessNamespace != nil && *pod.Spec.ShareProcessNamespace || len(pod.Spec.Containers) < 2 || len(pod.Spec.EphemeralContainers) > 0 {
		return fmt.Errorf("unsafe local Pod isolation")
	}
	for _, volume := range pod.Spec.Volumes {
		if volume.HostPath != nil {
			return fmt.Errorf("host mounts cannot protect local identity")
		}
	}
	if err := validateQualifiedRedirectIdentities(pod); err != nil {
		return err
	}
	volumes := volumeIndex(pod.Spec.Volumes)
	protected := []corev1.Volume{}
	for _, volume := range pod.Spec.Volumes {
		if protectedVolumeNames[volume.Name] {
			protected = append(protected, volume)
		}
	}
	for _, c := range pod.Spec.Containers {
		if c.Name != "istio-proxy" {
			if err := validateApplicationProtection(c, volumes, protected); err != nil {
				return err
			}
		}
	}
	for _, c := range pod.Spec.InitContainers {
		if c.Name == "istio-init" || c.Name == "ioc-go-install" || c.Name == "ioc-wasm-install" {
			continue
		}
		if err := validateApplicationProtection(c, volumes, protected); err != nil {
			return err
		}
	}
	return nil
}

func validateApplicationProtection(c corev1.Container, volumes map[string]corev1.Volume, protected []corev1.Volume) error {
	sc := c.SecurityContext
	if sc == nil || sc.Privileged != nil && *sc.Privileged || sc.AllowPrivilegeEscalation == nil || *sc.AllowPrivilegeEscalation || sc.Capabilities == nil || len(sc.Capabilities.Add) > 0 {
		return fmt.Errorf("unsafe application privileges")
	}
	dropAll := false
	for _, cap := range sc.Capabilities.Drop {
		if cap == "ALL" {
			dropAll = true
		}
	}
	if !dropAll {
		return fmt.Errorf("application must drop all capabilities")
	}
	for _, mount := range c.VolumeMounts {
		if protectedVolumeNames[mount.Name] {
			return fmt.Errorf("application mounts protected proxy volume")
		}
		v, ok := volumes[mount.Name]
		if ok && v.Projected != nil {
			for _, projection := range v.Projected.Sources {
				if projection.ServiceAccountToken != nil {
					return fmt.Errorf("application mounts a service account token")
				}
			}
		}
		if !ok {
			continue
		}
		for _, trusted := range protected {
			if sharesCredentialSource(v.VolumeSource, trusted.VolumeSource) {
				return fmt.Errorf("application aliases protected volume")
			}
		}
	}
	return nil
}

func sharesCredentialSource(a, b corev1.VolumeSource) bool {
	refs := func(v corev1.VolumeSource) map[string]bool {
		out := map[string]bool{}
		if v.ConfigMap != nil {
			out["cm:"+v.ConfigMap.Name] = true
		}
		if v.Secret != nil {
			out["secret:"+v.Secret.SecretName] = true
		}
		if v.Projected != nil {
			for _, s := range v.Projected.Sources {
				if s.ConfigMap != nil {
					out["cm:"+s.ConfigMap.Name] = true
				}
				if s.Secret != nil {
					out["secret:"+s.Secret.Name] = true
				}
			}
		}
		return out
	}
	ar, br := refs(a), refs(b)
	for key := range ar {
		if br[key] {
			return true
		}
	}
	return false
}

// Only fixed operator-owned categories may enter status; API errors can contain
// object names or admission response data and must never be reflected verbatim.

// The qualified Istio/CNI native profile programs these numeric skuid/skgid
// exclusions. A changed proxy declaration cannot redefine the kernel rules.
const qualifiedIstioProxyUID int64 = 1337
const qualifiedIstioProxyGID int64 = 1337

func effectiveDeclaredProcessIdentity(pod corev1.Pod, c corev1.Container) (*int64, *int64) {
	var uid, gid *int64
	if pod.Spec.SecurityContext != nil {
		uid, gid = pod.Spec.SecurityContext.RunAsUser, pod.Spec.SecurityContext.RunAsGroup
	}
	if c.SecurityContext != nil {
		if c.SecurityContext.RunAsUser != nil {
			uid = c.SecurityContext.RunAsUser
		}
		if c.SecurityContext.RunAsGroup != nil {
			gid = c.SecurityContext.RunAsGroup
		}
	}
	return uid, gid
}

func validateQualifiedRedirectIdentities(pod corev1.Pod) error {
	var proxy *corev1.Container
	for i := range pod.Spec.Containers {
		if pod.Spec.Containers[i].Name == "istio-proxy" {
			proxy = &pod.Spec.Containers[i]
		}
	}
	if proxy == nil {
		return fmt.Errorf("qualified native proxy missing")
	}
	uid, gid := effectiveDeclaredProcessIdentity(pod, *proxy)
	if uid == nil || gid == nil || *uid != qualifiedIstioProxyUID || *gid != qualifiedIstioProxyGID {
		return fmt.Errorf("unsupported native proxy process identity")
	}
	check := func(c corev1.Container) error {
		uid, gid := effectiveDeclaredProcessIdentity(pod, c)
		// Unknown image defaults cannot establish that the process traverses redirect.
		if uid == nil || gid == nil || *uid == qualifiedIstioProxyUID || *gid == qualifiedIstioProxyGID {
			return fmt.Errorf("application process identity cannot qualify native redirect")
		}
		return nil
	}
	for _, c := range pod.Spec.Containers {
		if c.Name != "istio-proxy" {
			if err := check(c); err != nil {
				return err
			}
		}
	}
	for _, c := range pod.Spec.InitContainers {
		// Artifact qualification independently checks the controller-owned installers.
		if c.Name == "ioc-go-install" || c.Name == "ioc-wasm-install" {
			continue
		}
		if c.Name == "istio-validation" {
			validation, skip := false, false
			for _, arg := range c.Args {
				if strings.HasPrefix(arg, "--run-validation=") || strings.HasPrefix(arg, "--skip-rule-apply=") {
					return fmt.Errorf("unsupported native CNI validation process")
				}
				validation = validation || arg == "--run-validation"
				skip = skip || arg == "--skip-rule-apply"
			}
			u, g := effectiveDeclaredProcessIdentity(pod, c)
			if c.RestartPolicy != nil || c.Image != proxy.Image || len(c.Command) != 0 || len(c.Args) == 0 || c.Args[0] != "istio-iptables" || !validation || !skip || u == nil || g == nil || *u != qualifiedIstioProxyUID || *g != qualifiedIstioProxyGID {
				return fmt.Errorf("unsupported native CNI validation process")
			}
			continue
		}
		if err := check(c); err != nil {
			return err
		}
	}
	return nil
}

// Restrict the native integration to its qualified REDIRECT/CNI interception
// settings. Filter presence alone does not prove traffic reaches those filters.
func validateQualifiedRedirectAnnotations(annotations map[string]string) error {
	allowed := map[string]map[string]bool{
		"traffic.sidecar.istio.io/includeInboundPorts":     {"*": true},
		"traffic.sidecar.istio.io/includeOutboundIPRanges": {"*": true},
		"traffic.sidecar.istio.io/excludeInboundPorts":     {"15020": true},
		"sidecar.istio.io/interceptionMode":                {"REDIRECT": true},
		"inject.istio.io/templates":                        {"sidecar": true},
	}
	for key, value := range annotations {
		if value == "" && key != "traffic.sidecar.istio.io/includeInboundPorts" && key != "traffic.sidecar.istio.io/includeOutboundIPRanges" && key != "sidecar.istio.io/interceptionMode" && key != "inject.istio.io/templates" {
			continue
		}
		if strings.HasPrefix(key, "traffic.sidecar.istio.io/") || key == "sidecar.istio.io/interceptionMode" || key == "inject.istio.io/templates" {
			if !allowed[key][value] {
				return fmt.Errorf("unsupported native redirect annotation")
			}
		}
		if key == "sidecar.istio.io/bootstrapOverride" || key == "sidecar.istio.io/discoveryAddress" {
			return fmt.Errorf("unsupported native proxy steering annotation")
		}
	}
	if raw := annotations[proxyConfigAnnotation]; raw != "" {
		var config map[string]interface{}
		if err := yaml.UnmarshalStrict([]byte(raw), &config); err != nil || config == nil {
			return fmt.Errorf("invalid native proxy configuration")
		}
		for key, value := range config {
			switch key {
			case "interceptionMode":
				if value != "REDIRECT" {
					return fmt.Errorf("unsupported native interception mode")
				}
			case "customConfigFile", "proxyBootstrapTemplatePath", "binaryPath", "configPath":
				return fmt.Errorf("unsupported native proxy bootstrap override")
			case "proxyMetadata":
				metadata, ok := value.(map[string]interface{})
				if !ok {
					return fmt.Errorf("invalid native proxy metadata")
				}
				for name := range metadata {
					if strings.HasPrefix(name, "ISTIO_META_") {
						return fmt.Errorf("unsupported native proxy steering metadata")
					}
				}
			}
		}
	}
	return nil
}
