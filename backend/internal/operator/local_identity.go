package operator

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/envoy"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"net/netip"
	"reflect"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"
	"strings"
)

func localRouteIdentity(raw string) (*envoy.WorkloadIdentity, error) {
	var spec envoy.SidecarSpec
	if err := yaml.UnmarshalStrict([]byte(raw), &spec); err != nil {
		return nil, err
	}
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

// validateLocalApprovals consumes administrator attestations of prior deployment
// qualification. No status flag or label alone authorizes a Pod replacement.
func (r *Reconciler) validateLocalApprovals(ctx context.Context, dep *appsv1.Deployment, raw string) error {
	var binding envoy.LocalWorkloadBinding
	if json.Unmarshal([]byte(raw), &binding) != nil || !binding.Identity.Valid() {
		return fmt.Errorf("invalid local workload binding")
	}
	sa := dep.Spec.Template.Spec.ServiceAccountName
	if sa == "" {
		sa = "default"
	}
	if binding.Identity.Namespace != dep.Namespace || binding.Identity.DeploymentUID != string(dep.UID) || binding.Identity.ServiceAccount != sa {
		return fmt.Errorf("local binding does not match Deployment")
	}
	pods := &corev1.PodList{}
	if err := r.List(ctx, pods, client.InNamespace(dep.Namespace)); err != nil {
		return err
	}
	for uid, ips := range binding.Pods {
		found := false
		for _, pod := range pods.Items {
			if string(pod.UID) != uid {
				continue
			}
			found = true
			if pod.Annotations[hashAnnotation] != binding.ConfigurationHash || pod.DeletionTimestamp != nil || pod.Spec.ServiceAccountName != sa || pod.Labels[ownerLabel] != dep.Spec.Template.Labels[ownerLabel] {
				return fmt.Errorf("approved Pod is not current workload")
			}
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
			if err := validateLocalPodProtection(pod); err != nil {
				return err
			}
			for _, actual := range pod.Spec.InitContainers {
				if actual.Name == "ioc-go-install" || actual.Name == "ioc-wasm-install" {
					matched := false
					for _, expected := range dep.Spec.Template.Spec.InitContainers {
						mounts := []corev1.VolumeMount{}
						for _, mount := range actual.VolumeMounts {
							if strings.HasPrefix(mount.Name, "kube-api-access-") && mount.MountPath == "/var/run/secrets/kubernetes.io/serviceaccount" && mount.ReadOnly {
								continue
							}
							mounts = append(mounts, mount)
						}
						if expected.Name == actual.Name && expected.Image == actual.Image && reflect.DeepEqual(expected.Command, actual.Command) && reflect.DeepEqual(expected.Args, actual.Args) && reflect.DeepEqual(expected.VolumeMounts, mounts) && reflect.DeepEqual(expected.Env, actual.Env) && reflect.DeepEqual(expected.EnvFrom, actual.EnvFrom) && reflect.DeepEqual(expected.VolumeDevices, actual.VolumeDevices) && expected.WorkingDir == actual.WorkingDir && reflect.DeepEqual(expected.SecurityContext, actual.SecurityContext) {
							matched = true
							for _, mount := range mounts {
								found := false
								for _, av := range pod.Spec.Volumes {
									if av.Name != mount.Name {
										continue
									}
									for _, ev := range dep.Spec.Template.Spec.Volumes {
										if ev.Name == av.Name && reflect.DeepEqual(ev.VolumeSource, av.VolumeSource) {
											found = true
										}
									}
								}
								if !found {
									matched = false
								}
							}
						}
					}
					if !matched {
						return fmt.Errorf("trusted installer does not match protected template")
					}
				}
				if actual.Name == "istio-init" {
					return fmt.Errorf("local workload mode requires administrator-qualified Istio CNI, not Pod iptables init")
				}
			}
			for _, c := range pod.Spec.InitContainers {
				if c.Name == "ioc-go-install" && c.Image != r.Config.Release.GoImage || c.Name == "ioc-wasm-install" && c.Image != r.Config.Release.WasmImage || c.Name == "istio-init" && c.Image != r.Config.Release.ProxyImage {
					return fmt.Errorf("unexpected trusted init artifact")
				}
			}
			if r.Probe == nil {
				return fmt.Errorf("local activation requires native proxy probe")
			}
			proxy, _, err := r.Probe.Check(ctx, pod, r.Config.Release)
			if err != nil || !proxy {
				return fmt.Errorf("local activation requires active qualified filter composition")
			}
			if len(ips) == 0 || len(ips) != len(pod.Status.PodIPs) {
				return fmt.Errorf("approved Pod IPs mismatch")
			}
			seen := map[string]bool{}
			for _, ip := range ips {
				addr, err := netip.ParseAddr(ip)
				if err != nil || addr.IsUnspecified() || addr.IsLoopback() || seen[ip] {
					return fmt.Errorf("invalid approved Pod IP")
				}
				seen[ip] = true
				match := false
				for _, actual := range pod.Status.PodIPs {
					if actual.IP == ip {
						match = true
					}
				}
				if !match {
					return fmt.Errorf("approved Pod IPs mismatch")
				}
			}
		}
		if !found {
			return fmt.Errorf("approved Pod does not exist")
		}
	}
	return nil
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
	for _, c := range append(append([]corev1.Container{}, pod.Spec.Containers...), pod.Spec.InitContainers...) {
		isRegular := false
		for _, regular := range pod.Spec.Containers {
			if regular.Name == c.Name {
				isRegular = true
			}
		}
		if (c.Name == "istio-proxy" && isRegular) || (!isRegular && (c.Name == "istio-init" || c.Name == "ioc-go-install" || c.Name == "ioc-wasm-install")) {
			continue
		}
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
			for _, v := range pod.Spec.Volumes {
				if v.Name != mount.Name {
					continue
				}
				for _, protected := range pod.Spec.Volumes {
					if protected.Name == "ioc-profile" || protected.Name == "ioc-pod" || protected.Name == "ioc-plugins" || protected.Name == "ioc-wasm" || protected.Name == "ioc-journal" || protected.Name == "istio-envoy" || protected.Name == "istio-data" || protected.Name == "istio-token" || protected.Name == "workload-socket" || protected.Name == "credential-socket" || protected.Name == "workload-certs" {
						if sharesCredentialSource(v.VolumeSource, protected.VolumeSource) {
							return fmt.Errorf("application aliases protected volume")
						}
					}
				}
			}

			if mount.Name == "ioc-profile" || mount.Name == "ioc-pod" || mount.Name == "ioc-plugins" || mount.Name == "ioc-wasm" || mount.Name == "ioc-journal" || mount.Name == "istio-envoy" || mount.Name == "istio-data" || mount.Name == "istio-token" || mount.Name == "workload-socket" || mount.Name == "credential-socket" || mount.Name == "workload-certs" {
				return fmt.Errorf("application mounts protected proxy volume")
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
