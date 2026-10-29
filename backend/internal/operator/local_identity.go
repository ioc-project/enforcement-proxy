package operator

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"reflect"
	"strings"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/envoy"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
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

// Administrator attestations authorize individual admitted Pod instances.
func (r *Reconciler) validateLocalApprovals(ctx context.Context, dep *appsv1.Deployment, binding envoy.LocalWorkloadBinding) error {
	sa := dep.Spec.Template.Spec.ServiceAccountName
	if sa == "" {
		sa = "default"
	}
	if !binding.Identity.Valid() || binding.Identity.Namespace != dep.Namespace || binding.Identity.DeploymentUID != string(dep.UID) || binding.Identity.ServiceAccount != sa {
		return fmt.Errorf("local binding does not match Deployment")
	}
	pods := &corev1.PodList{}
	if err := r.List(ctx, pods, client.InNamespace(dep.Namespace)); err != nil {
		return err
	}
	byUID := map[string]corev1.Pod{}
	for _, pod := range pods.Items {
		byUID[string(pod.UID)] = pod
	}
	for uid, ips := range binding.Pods {
		pod, ok := byUID[uid]
		if !ok {
			return fmt.Errorf("approved Pod does not exist")
		}
		if pod.Annotations[hashAnnotation] != binding.ConfigurationHash || pod.DeletionTimestamp != nil || pod.Spec.ServiceAccountName != sa || pod.Labels[ownerLabel] != dep.Spec.Template.Labels[ownerLabel] {
			return fmt.Errorf("approved Pod is not current workload")
		}
		if err := r.validateLocalPodOwner(ctx, pod, dep); err != nil {
			return err
		}
		if err := validateLocalPodProtection(pod); err != nil {
			return err
		}
		if err := validateAdmittedLocalArtifacts(pod, dep, r.Config.Release); err != nil {
			return err
		}
		if r.Probe == nil {
			return fmt.Errorf("local activation requires native proxy probe")
		}
		proxy, _, err := r.Probe.Check(ctx, pod, r.Config.Release)
		if err != nil || !proxy {
			return fmt.Errorf("local activation requires active qualified filter composition")
		}
		if err := validateApprovedIPs(ips, pod.Status.PodIPs); err != nil {
			return err
		}
	}
	return nil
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
	for name, path := range map[string]string{"ioc-pod": "/etc/sidecar/pod", "ioc-profile": "/etc/sidecar/profile", "ioc-plugins": "/etc/sidecar/plugins", "ioc-wasm": "/etc/sidecar/wasm"} {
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
		if expected.Image != actual.Image || !reflect.DeepEqual(expected.Command, actual.Command) || !reflect.DeepEqual(expected.Args, actual.Args) || !reflect.DeepEqual(expected.VolumeMounts, mounts) || !reflect.DeepEqual(expected.Env, actual.Env) || !reflect.DeepEqual(expected.EnvFrom, actual.EnvFrom) || !reflect.DeepEqual(expected.VolumeDevices, actual.VolumeDevices) || expected.WorkingDir != actual.WorkingDir || !reflect.DeepEqual(expected.SecurityContext, actual.SecurityContext) {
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

// Publish only intersections with the previous grants. Revocation never depends
// on Pod health, and this path cannot add a UID, IP or identity permission.
func (r *Reconciler) revokeLocalApprovals(ctx context.Context, namespace, name string, desired *envoy.LocalWorkloadBinding) error {
	cm := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name + "-profile"}, cm); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if cm.Labels[ownerLabel] != name {
		return fmt.Errorf("profile ownership conflict")
	}
	raw := cm.Data["local-workload.json"]
	if raw == "" {
		return nil
	}
	var old envoy.LocalWorkloadBinding
	if err := json.Unmarshal([]byte(raw), &old); err != nil {
		return err
	}
	retained := map[string][]string{}
	if desired != nil && desired.BindingUID == old.BindingUID && desired.Identity == old.Identity && desired.ConfigurationHash == old.ConfigurationHash {
		for uid, ips := range old.Pods {
			for _, ip := range ips {
				if contains(desired.Pods[uid], ip) {
					retained[uid] = append(retained[uid], ip)
				}
			}
		}
	}
	if reflect.DeepEqual(old.Pods, retained) {
		return nil
	}
	before := cm.DeepCopy()
	old.Pods = retained
	rendered, err := json.Marshal(old)
	if err != nil {
		return err
	}
	cm.Data["local-workload.json"] = string(rendered)
	// A stale cache read must not restore a permission removed by another update.
	return r.Patch(ctx, cm, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
}

var protectedVolumeNames = map[string]bool{
	"ioc-profile": true, "ioc-pod": true, "ioc-plugins": true, "ioc-wasm": true, "ioc-journal": true,
	"istio-envoy": true, "istio-data": true, "istio-token": true, "workload-socket": true, "credential-socket": true, "workload-certs": true,
}

func validateLocalPodProtection(pod corev1.Pod) error {
	if pod.Spec.HostNetwork || pod.Spec.HostPID || pod.Spec.HostIPC || pod.Spec.ShareProcessNamespace != nil && *pod.Spec.ShareProcessNamespace || len(pod.Spec.Containers) < 2 || len(pod.Spec.EphemeralContainers) > 0 {
		return fmt.Errorf("unsafe local Pod isolation")
	}
	for _, volume := range pod.Spec.Volumes {
		if volume.HostPath != nil {
			return fmt.Errorf("host mounts cannot protect local identity")
		}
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
func localApprovalReason(err error) string {
	switch err.Error() {
	case "admitted identity projection differs from protected template", "admitted protected volume differs from protected template":
		return "LocalProjectionMismatch"
	case "unsafe admitted proxy mount", "missing admitted proxy mount", "admitted proxy mount shadows protected path":
		return "LocalProxyMountMismatch"
	case "local activation requires native proxy probe", "local activation requires active qualified filter composition":
		return "LocalProxyUnqualified"
	case "trusted installer does not match protected template", "trusted installer volume differs from protected template", "unexpected trusted installer", "missing trusted installer", "unexpected trusted init artifact":
		return "LocalInstallerMismatch"
	case "approved Pod does not exist", "approved Pod is not current workload":
		return "LocalPodNotCurrent"
	case "approved Pod IPs mismatch", "invalid approved Pod IP":
		return "LocalPodIPMismatch"
	case "local workload mode requires administrator-qualified Istio CNI, not Pod iptables init":
		return "LocalCNIRequired"
	default:
		return "InvalidLocalIdentity"
	}
}
