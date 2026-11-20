// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package nodeguard

import (
	"encoding/json"
	"fmt"
	corev1 "k8s.io/api/core/v1"
	"slices"
)

// PodPolicy only trusts immutable artifacts selected by the node administrator.
// A Pod annotation cannot nominate an arbitrary process as trusted transport.
func PodPolicy(pod corev1.Pod, dns, transports, installers []string, guardImages ...string) (Policy, error) {
	p := Policy{Mode: pod.Annotations[ModeAnnotation]}
	if p.Mode == "envoy" {
		p.DNS = slices.Clone(dns)
	}
	if pod.UID == "" || pod.Spec.NodeName == "" || pod.Annotations[GenerationAnnotation] == "" || pod.Spec.HostNetwork || pod.Spec.HostPID || pod.Spec.HostIPC || pod.Spec.HostUsers != nil && !*pod.Spec.HostUsers || pod.Spec.ShareProcessNamespace != nil && *pod.Spec.ShareProcessNamespace {
		return p, fmt.Errorf("unsafe guarded Pod identity or namespace")
	}
	for _, v := range pod.Spec.Volumes {
		if v.HostPath != nil {
			return p, fmt.Errorf("guarded Pod cannot mount host paths")
		}
	}
	volumes := map[string]corev1.Volume{}
	for _, v := range pod.Spec.Volumes {
		volumes[v.Name] = v
	}
	protected, ipc, providerIPC := map[string]bool{}, map[string]bool{}, map[string]bool{}
	telemetryIPC := map[string]bool{}
	for _, c := range pod.Spec.Containers {
		if c.Name == "istio-proxy" || c.Name == HelperName || p.Mode == "shadi-ipc" && slices.Contains(transports, c.Image) {
			for _, m := range c.VolumeMounts {
				protected[m.Name] = true
				if p.Mode == "shadi-ipc" && m.MountPath == "/run/provider" && volumes[m.Name].EmptyDir != nil {
					providerIPC[m.Name] = true
				}
				if p.Mode == "shadi-ipc" && m.MountPath == "/run/shadi-telemetry" && volumes[m.Name].EmptyDir != nil {
					telemetryIPC[m.Name] = true
				}
				if p.Mode == "shadi-ipc" && m.MountPath == "/run/host" && volumes[m.Name].EmptyDir != nil {
					ipc[m.Name] = true
				}
			}
		}
	}
	trusted := 0
	helperCount := 0
	check := func(c corev1.Container, init bool) error {
		if init && c.Name == InitName {
			if len(guardImages) != 1 || c.Image != guardImages[0] {
				return fmt.Errorf("unqualified node startup artifact")
			}
			public := ""
			for _, variable := range c.Env {
				if variable.Name == "IOC_NODE_GUARD_PUBLIC_KEY" {
					public = variable.Value
				}
			}
			return ValidateStartup(pod, guardImages[0], public, p.Mode)
		}
		if c.Name == MCPGuardInitName {
			if !init || p.Mode != "envoy" || !slices.Contains(installers, c.Image) || !ValidMCPGuard(c, c.Image) {
				return fmt.Errorf("unqualified MCP ingress guard")
			}
			return nil
		}
		sc := c.SecurityContext
		var uid *int64
		if pod.Spec.SecurityContext != nil {
			uid = pod.Spec.SecurityContext.RunAsUser
		}
		if sc != nil && sc.RunAsUser != nil {
			uid = sc.RunAsUser
		}
		if !init && c.Name == HelperName {
			if p.Mode != "envoy" || len(guardImages) != 1 || c.Image != guardImages[0] || sc == nil || uid == nil || *uid != 0 || sc.Privileged != nil && *sc.Privileged || sc.AllowPrivilegeEscalation == nil || *sc.AllowPrivilegeEscalation || sc.ReadOnlyRootFilesystem == nil || !*sc.ReadOnlyRootFilesystem || sc.Capabilities == nil || !slices.Equal(sc.Capabilities.Add, []corev1.Capability{"NET_ADMIN"}) || !slices.Equal(sc.Capabilities.Drop, []corev1.Capability{"ALL"}) || !slices.Equal(c.Command, []string{"/usr/local/bin/ioc-node-guard", "serve"}) || len(c.Args) > 0 {
				return fmt.Errorf("unqualified kernel helper")
			}
			helperCount++
			return nil
		}
		if sc == nil || sc.Privileged != nil && *sc.Privileged || sc.AllowPrivilegeEscalation == nil || *sc.AllowPrivilegeEscalation || sc.Capabilities == nil || len(sc.Capabilities.Add) != 0 || !slices.Contains(sc.Capabilities.Drop, corev1.Capability("ALL")) || uid == nil {
			return fmt.Errorf("guarded process privileges are not explicit")
		}
		if init && *uid == 0 && slices.Contains(installers, c.Image) && (c.Name == "ioc-go-install" || c.Name == "ioc-wasm-install" || c.Name == "ioc-node-guard-install" && len(guardImages) == 1 && c.Image == guardImages[0] && slices.Equal(c.Command, []string{"/bin/cp", "/usr/local/bin/ioc-node-guard", ToolsMount + "/ioc-node-guard"})) {
			return nil
		}
		transportUID := int64(1337)
		if p.Mode == "shadi-ipc" {
			transportUID = 65532
		}
		if *uid == transportUID {
			if !slices.Contains(transports, c.Image) {
				return fmt.Errorf("unqualified transport artifact")
			}
			if p.Mode == "envoy" && c.Name != "istio-proxy" && !(init && c.Name == "istio-validation") {
				return fmt.Errorf("unexpected proxy UID process")
			}
			if !init {
				trusted++
				if p.Mode == "shadi-ipc" {
					for _, port := range c.Ports {
						if port.Protocol != "" && port.Protocol != corev1.ProtocolTCP || port.ContainerPort < 1 || port.ContainerPort > 65535 {
							return fmt.Errorf("invalid transport listener")
						}
						p.Inbound = append(p.Inbound, uint16(port.ContainerPort))
					}
				}
			}
			return nil
		}
		for _, mount := range c.VolumeMounts {
			if mount.Name == ControlVolume || mount.Name == ToolsVolume || protected[mount.Name] && !(ipc[mount.Name] && (mount.MountPath == "/run/mcp" || mount.MountPath == "/run/host") || providerIPC[mount.Name] && mount.MountPath == "/run/provider" && mount.ReadOnly || telemetryIPC[mount.Name] && mount.MountPath == "/run/shadi-telemetry" && mount.ReadOnly) {
				return fmt.Errorf("untrusted process mounts protected transport state")
			}
			v, exists := volumes[mount.Name]
			if !exists {
				return fmt.Errorf("application mount source missing")
			}
			if mount.MountPropagation != nil && *mount.MountPropagation != corev1.MountPropagationNone {
				return fmt.Errorf("application mount propagation unsupported")
			}
			raw, _ := json.Marshal(v.VolumeSource)
			var shape map[string]json.RawMessage
			_ = json.Unmarshal(raw, &shape)
			if len(shape) != 1 || v.EmptyDir == nil && v.ConfigMap == nil && v.Secret == nil && v.DownwardAPI == nil && v.Projected == nil {
				return fmt.Errorf("application mount can expose an unqualified socket")
			}
			if v.Projected != nil {
				for _, source := range v.Projected.Sources {
					if source.ServiceAccountToken != nil {
						return fmt.Errorf("application cannot mount API tokens")
					}
				}
			}
		}
		if *uid <= 0 {
			return fmt.Errorf("untrusted process can assume transport identity")
		}
		nonroot := sc.RunAsNonRoot
		if nonroot == nil && pod.Spec.SecurityContext != nil {
			nonroot = pod.Spec.SecurityContext.RunAsNonRoot
		}
		if nonroot == nil || !*nonroot {
			return fmt.Errorf("application must declare nonroot")
		}
		return nil
	}
	for _, c := range pod.Spec.Containers {
		if err := check(c, false); err != nil {
			return p, err
		}
	}
	for _, c := range pod.Spec.InitContainers {
		if err := check(c, true); err != nil {
			return p, err
		}
	}
	if len(guardImages) > 0 && p.Mode == "envoy" && helperCount != 1 {
		return p, fmt.Errorf("kernel helper missing")
	}
	if trusted == 0 || p.Mode == "envoy" && trusted != 1 {
		return p, fmt.Errorf("missing or ambiguous transport")
	}
	return p, p.Validate()
}
