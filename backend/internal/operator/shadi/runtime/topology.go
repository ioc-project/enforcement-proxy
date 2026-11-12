// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
)

// Read only public topology settings. Secret values never enter desired state,
// hashes, generated ConfigMaps, or diagnostics.
func (r *Runtime) Settings(ctx context.Context, dep *appsv1.Deployment) (map[string]string, error) {
	allowed := func(k string) bool {
		return kube.SupportedSettings[k] || k == "SHADI_HOST_SERVICE" || k == "SHADI_RECEIVER_SERVICE" || k == "SHADI_MCP_HOST_SERVICE" || k == "SHADI_MCP_TOOLS" || k == "SHADI_PUBLIC_INGRESS_PORT" || k == "MCP_SERVER_HOST"
	}
	result := map[string]string{}
	add := func(k, v string) error {
		if !allowed(k) {
			return nil
		}
		if old, ok := result[k]; ok && old != v {
			return fmt.Errorf("conflicting SHADi setting")
		}
		result[k] = v
		return nil
	}
	owned := map[string]bool{}
	_ = json.Unmarshal([]byte(dep.Spec.Template.Annotations[shadiContainersAnnotation]), &owned)
	for _, container := range dep.Spec.Template.Spec.Containers {
		if owned[container.Name] || container.Name == "istio-proxy" {
			continue
		}
		for _, from := range container.EnvFrom {
			if from.ConfigMapRef == nil {
				if from.SecretRef != nil {
					return nil, fmt.Errorf("opaque envFrom cannot establish topology")
				}
				continue
			}
			cm := &corev1.ConfigMap{}
			if err := r.Get(ctx, types.NamespacedName{Namespace: dep.Namespace, Name: from.ConfigMapRef.Name}, cm); err != nil {
				return nil, err
			}
			for k, v := range cm.Data {
				if err := add(from.Prefix+k, v); err != nil {
					return nil, err
				}
			}
		}
		for _, env := range container.Env {
			if !allowed(env.Name) {
				continue
			}
			value := env.Value
			if env.ValueFrom != nil {
				ref := env.ValueFrom.ConfigMapKeyRef
				if ref == nil {
					return nil, fmt.Errorf("topology requires literal or ConfigMap value")
				}
				cm := &corev1.ConfigMap{}
				if err := r.Get(ctx, types.NamespacedName{Namespace: dep.Namespace, Name: ref.Name}, cm); err != nil {
					return nil, err
				}
				var ok bool
				value, ok = cm.Data[ref.Key]
				if !ok {
					return nil, fmt.Errorf("topology ConfigMap key absent")
				}
			}
			if err := add(env.Name, value); err != nil {
				return nil, err
			}
		}
	}
	return result, nil
}

func (r *Runtime) Model(ctx context.Context, namespace string, ids reconciler.IdentityConfig, binding string) (reconciler.ComposeModel, map[string]*appsv1.Deployment, map[string]reconciler.WorkloadIdentity, error) {
	model := reconciler.ComposeModel{Name: namespace, Services: map[string]reconciler.ComposeService{binding + "-verifier": {Environment: map[string]string{}}}}
	deps := map[string]*appsv1.Deployment{}
	members := map[string]reconciler.WorkloadIdentity{}
	for _, member := range ids.Workloads {
		name, err := kube.WorkloadName(member.Reference, namespace)
		if err != nil {
			return model, nil, nil, err
		}
		dep := &appsv1.Deployment{}
		if err := r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, dep); err != nil {
			return model, nil, nil, err
		}
		if dep.UID == "" || dep.DeletionTimestamp != nil {
			return model, nil, nil, fmt.Errorf("workload owner unavailable")
		}
		deps[name] = dep
		members[name] = member
		settings, err := r.Settings(ctx, dep)
		if err != nil {
			return model, nil, nil, err
		}
		model.Services[name] = reconciler.ComposeService{Environment: settings, NetworkMode: "pod:" + string(dep.UID)}
	}
	policies := &networkingv1.NetworkPolicyList{}
	if err := r.List(ctx, policies, client.InNamespace(namespace)); err != nil {
		return model, nil, nil, err
	}
	for _, policy := range policies.Items {
		if policy.Labels[kube.OwnerLabel] == binding || len(policy.Spec.Ingress) == 0 {
			continue
		}
		selector, err := metav1.LabelSelectorAsSelector(&policy.Spec.PodSelector)
		if err != nil {
			return model, nil, nil, err
		}
		for _, dep := range deps {
			if selector.Matches(labels.Set(dep.Spec.Template.Labels)) {
				return model, nil, nil, fmt.Errorf("foreign ingress policy could expose an unmediated backend")
			}
		}
	}
	services := &corev1.ServiceList{}
	if err := r.List(ctx, services, client.InNamespace(namespace)); err != nil {
		return model, nil, nil, err
	}
	// A Service selector must identify exactly one declared physical owner. Names
	// select only local resources; they never match CFN display names.
	resolve := func(raw string) (string, int, string, error) {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return "", 0, "", fmt.Errorf("supported local HTTP endpoint required")
		}
		serviceName := strings.TrimSuffix(u.Hostname(), ".")
		for _, suffix := range []string{"." + namespace + ".svc.cluster.local", "." + namespace + ".svc", "." + namespace} {
			serviceName = strings.TrimSuffix(serviceName, suffix)
		}
		if strings.Contains(serviceName, ".") {
			return "", 0, "", fmt.Errorf("cross-scope SHADi endpoint")
		}
		var service *corev1.Service
		for i := range services.Items {
			if services.Items[i].Name == serviceName {
				service = &services.Items[i]
			}
		}
		if service == nil || len(service.Spec.Selector) == 0 || service.Spec.ExternalName != "" {
			return "", 0, "", fmt.Errorf("selected local Service required")
		}
		owner := ""
		for name, dep := range deps {
			if labels.SelectorFromSet(service.Spec.Selector).Matches(labels.Set(dep.Spec.Template.Labels)) {
				if owner != "" {
					return "", 0, "", fmt.Errorf("ambiguous Service owner")
				}
				owner = name
			}
		}
		if owner == "" {
			return "", 0, "", fmt.Errorf("Service owner is not declared")
		}
		port := 80
		if u.Port() != "" {
			port, err = strconv.Atoi(u.Port())
			if err != nil {
				return "", 0, "", err
			}
		}
		target := 0
		for _, p := range service.Spec.Ports {
			if int(p.Port) != port {
				continue
			}
			if p.Protocol != "" && p.Protocol != corev1.ProtocolTCP {
				return "", 0, "", fmt.Errorf("only TCP HTTP ports supported")
			}
			target = int(p.TargetPort.IntVal)
			if p.TargetPort.StrVal != "" {
				for _, c := range deps[owner].Spec.Template.Spec.Containers {
					for _, cp := range c.Ports {
						if cp.Name == p.TargetPort.StrVal {
							target = int(cp.ContainerPort)
						}
					}
				}
			}
			if target == 0 {
				target = port
			}
		}
		if target < 1 || target > 65535 {
			return "", 0, "", fmt.Errorf("Service target port absent")
		}
		slices := &discoveryv1.EndpointSliceList{}
		if err := r.List(ctx, slices, client.InNamespace(namespace), client.MatchingLabels{discoveryv1.LabelServiceName: service.Name}); err != nil {
			return "", 0, "", err
		}
		for _, slice := range slices.Items {
			for _, endpoint := range slice.Endpoints {
				if endpoint.TargetRef == nil || endpoint.TargetRef.Kind != "Pod" || endpoint.TargetRef.Namespace != "" && endpoint.TargetRef.Namespace != namespace {
					return "", 0, "", fmt.Errorf("unqualified Service endpoint")
				}
				pod := &corev1.Pod{}
				if err := r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: endpoint.TargetRef.Name}, pod); err != nil {
					return "", 0, "", err
				}
				if endpoint.TargetRef.UID != "" && endpoint.TargetRef.UID != pod.UID {
					return "", 0, "", fmt.Errorf("replaced Service endpoint")
				}
				if err := kube.ValidatePodOwner(ctx, r, *pod, deps[owner]); err != nil {
					return "", 0, "", err
				}
				for _, ip := range endpoint.Addresses {
					found := false
					for _, actual := range pod.Status.PodIPs {
						if ip == actual.IP {
							found = true
						}
					}
					if !found {
						return "", 0, "", fmt.Errorf("Service endpoint address differs")
					}
				}
			}
		}
		return owner, target, u.EscapedPath(), nil
	}
	// Synthesize only host recipes selected by the application's declared IPC and
	// executor integration. Private emptyDir mounts are verified again on live Pods.
	for name, app := range model.Services {
		if deps[name] == nil {
			continue
		}
		add := func(host, role string, port int) error {
			if !kube.SafeName(host) || host == name || model.Services[host].Environment != nil {
				return fmt.Errorf("host service collision")
			}
			env := map[string]string{"SHADI_LISTEN_PORT": strconv.Itoa(port)}
			if role == "client" || role == "server" {
				env["MCP_ROLE"] = role
			} else {
				env["HOST_ROLE"] = role
			}
			volume := "shadi-" + common.Hash([]byte(host))[:12]
			target := "/run/host"
			if role == "client" {
				target = "/run/mcp"
			}
			h := reconciler.ComposeService{Environment: env, NetworkMode: app.NetworkMode}
			if role == "ingress" || role == "client" {
				h.Volumes = []reconciler.VolumeMount{{Type: "volume", Source: volume, Target: "/run/host"}}
				app.Volumes = append(app.Volumes, reconciler.VolumeMount{Type: "volume", Source: volume, Target: target})
			}
			model.Services[host] = h
			return nil
		}
		if host := app.Environment["SHADI_HOST_SERVICE"]; host != "" {
			role := "http-executor"
			if app.Environment["A2A_HTTP_URLS"] != "" || app.Environment["SHADI_RECEIVER_SERVICE"] != "" {
				role = "ingress"
			}
			if err := add(host, role, 46357); err != nil {
				return model, nil, nil, err
			}
		}
		if host := app.Environment["SHADI_RECEIVER_SERVICE"]; host != "" {
			if err := add(host, "http-executor", 46358); err != nil {
				return model, nil, nil, err
			}
		}
		if host := app.Environment["SHADI_MCP_HOST_SERVICE"]; host != "" {
			role := "client"
			if members[name].Kind == reconciler.MCPResource {
				role = "server"
			}
			if err := add(host, role, 46357); err != nil {
				return model, nil, nil, err
			}
		}
		model.Services[name] = app
	}
	for name := range deps {
		app := model.Services[name]
		if raw := app.Environment["A2A_HTTP_URLS"]; raw != "" {
			var peers map[string]string
			if json.Unmarshal([]byte(raw), &peers) != nil {
				return model, nil, nil, fmt.Errorf("invalid A2A connection map")
			}
			for alias, raw := range peers {
				owner, port, path, err := resolve(raw)
				if err != nil {
					return model, nil, nil, err
				}
				if members[owner].Kind != reconciler.AgentResource {
					return model, nil, nil, fmt.Errorf("A2A destination is not an agent")
				}
				endpoint := "http://" + owner + ":" + strconv.Itoa(port) + path
				peers[alias] = endpoint
				target := model.Services[owner]
				host := target.Environment["SHADI_RECEIVER_SERVICE"]
				if host == "" {
					host = target.Environment["SHADI_HOST_SERVICE"]
				}
				h := model.Services[host]
				if h.Environment == nil {
					return model, nil, nil, fmt.Errorf("destination executor absent")
				}
				h.Environment["HOST_EXECUTOR_URL"] = endpoint
				model.Services[host] = h
			}
			raw, _ := json.Marshal(peers)
			app.Environment["A2A_HTTP_URLS"] = string(raw)
		}
		if raw := app.Environment["MCP_SERVER_URL"]; raw != "" && members[name].Kind == reconciler.AgentResource {
			owner, port, path, err := resolve(raw)
			if err != nil {
				return model, nil, nil, err
			}
			if members[owner].Kind != reconciler.MCPResource {
				return model, nil, nil, fmt.Errorf("MCP destination has wrong kind")
			}
			app.Environment["MCP_SERVER_URL"] = "http://" + owner + ":" + strconv.Itoa(port) + path
		}
		model.Services[name] = app
	}
	return model, deps, members, nil
}
