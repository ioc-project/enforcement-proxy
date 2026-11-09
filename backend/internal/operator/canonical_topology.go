// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var supportedSettings = map[string]bool{"A2A_HTTP_URLS": true, "MCP_SERVER_URL": true, "MCP_CONTROL_URL": true, "OPENAI_BASE_URL": true, "AI_GATEWAY_BASE_URL": true, "SHADI_HOST_CONFIG": true, "MCP_SERVER_HOST": true, "MCP_SERVER_PORT": true, "MCP_INGRESS_PORT": true}

func deploymentReference(namespace, name string) string {
	return "kubernetes:" + namespace + "/Deployment:" + name
}
func canonicalWorkloadName(reference, namespace string) (string, error) {
	prefix := "kubernetes:" + namespace + "/Deployment:"
	if !strings.HasPrefix(reference, prefix) || !safeName(strings.TrimPrefix(reference, prefix)) {
		return "", diagnosticError("workload_ref must select a Deployment in the configured namespace")
	}
	return strings.TrimPrefix(reference, prefix), nil
}

// Only documented, non-secret deployment connection fields enter discovery.
func (r *Reconciler) deploymentSettings(ctx context.Context, dep *appsv1.Deployment) (map[string]string, error) {
	out := map[string]string{}
	set := func(key, value string) error {
		if !supportedSettings[key] {
			return nil
		}
		if old, ok := out[key]; ok && old != value {
			return diagnosticError("application containers have conflicting connection settings")
		}
		out[key] = value
		return nil
	}
	for _, c := range dep.Spec.Template.Spec.Containers {
		if c.Name == "istio-proxy" {
			continue
		}
		for _, from := range c.EnvFrom {
			if from.SecretRef != nil {
				return nil, diagnosticError("secret envFrom cannot establish public connection topology")
			}
			if from.ConfigMapRef == nil {
				continue
			}
			cm := &corev1.ConfigMap{}
			if err := r.Get(ctx, types.NamespacedName{Namespace: dep.Namespace, Name: from.ConfigMapRef.Name}, cm); err != nil {
				return nil, err
			}
			for key, value := range cm.Data {
				if err := set(from.Prefix+key, value); err != nil {
					return nil, err
				}
			}
		}
		for _, env := range c.Env {
			if !supportedSettings[env.Name] {
				continue
			}
			value := env.Value
			if env.ValueFrom != nil {
				if env.ValueFrom.ConfigMapKeyRef == nil {
					return nil, diagnosticError("connection setting requires literal or ConfigMap value")
				}
				ref := env.ValueFrom.ConfigMapKeyRef
				cm := &corev1.ConfigMap{}
				if err := r.Get(ctx, types.NamespacedName{Namespace: dep.Namespace, Name: ref.Name}, cm); err != nil {
					return nil, err
				}
				var ok bool
				value, ok = cm.Data[ref.Key]
				if !ok {
					return nil, diagnosticError("connection ConfigMap key is absent")
				}
			}
			if err := set(env.Name, value); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func (r *Reconciler) buildCanonicalProfiles(ctx context.Context, namespace string, ids reconciler.IdentityConfig) (map[string]string, map[string]reconciler.WorkloadIdentity, error) {
	profiles, members, _, err := r.buildCanonicalTopology(ctx, namespace, ids)
	return profiles, members, err
}
func (r *Reconciler) buildCanonicalTopology(ctx context.Context, namespace string, ids reconciler.IdentityConfig) (map[string]string, map[string]reconciler.WorkloadIdentity, map[string][]string, error) {
	unsupported := map[string][]string{}
	if err := ids.Validate(); err != nil {
		return nil, nil, nil, err
	}
	deps := &appsv1.DeploymentList{}
	if err := r.List(ctx, deps, client.InNamespace(namespace)); err != nil {
		return nil, nil, nil, err
	}
	byName := map[string]*appsv1.Deployment{}
	inventory := []reconciler.ObservedWorkload{}
	for i := range deps.Items {
		dep := &deps.Items[i]
		if dep.DeletionTimestamp != nil {
			continue
		}
		byName[dep.Name] = dep
		inventory = append(inventory, reconciler.ObservedWorkload{Reference: deploymentReference(namespace, dep.Name), OwnerUID: string(dep.UID)})
	}
	installation := r.Config.Installation
	if installation == "" {
		installation = "offline-profile-validation"
	}
	if _, err := reconciler.Bind(ids, reconciler.Scope{Installation: installation, Platform: "kubernetes", Owner: namespace}, inventory); err != nil {
		return nil, nil, nil, err
	}
	members := map[string]reconciler.WorkloadIdentity{}
	specs := map[string]envoy.SidecarSpec{}
	for _, identity := range ids.Workloads {
		name, err := canonicalWorkloadName(identity.Reference, namespace)
		if err != nil {
			return nil, nil, nil, err
		}
		members[name] = identity
		specs[name] = envoy.SidecarSpec{Mediation: &envoy.MediationSpec{Inbound: &envoy.DirectionSpec{Routes: []envoy.Route{}}, Outbound: &envoy.DirectionSpec{Routes: []envoy.Route{}}}}
	}
	services := &corev1.ServiceList{}
	if err := r.List(ctx, services, client.InNamespace(namespace)); err != nil {
		return nil, nil, nil, err
	}
	serviceByName := map[string]corev1.Service{}
	for _, service := range services.Items {
		serviceByName[service.Name] = service
	}
	external := map[string]string{}
	for _, item := range ids.ExternalDestinations {
		external[item.Setting] = item.AgentID
	}
	type target struct {
		dep              string
		host, path       string
		port, targetPort int
	}
	resolve := func(raw string, kind reconciler.ResourceKind) (target, error) {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Hostname() == "" {
			return target{}, diagnosticError("transparent HTTP discovery requires an HTTP Service endpoint without credentials, query or fragment")
		}
		host := u.Hostname()
		name := strings.TrimSuffix(host, ".")
		suffix := "." + namespace + ".svc.cluster.local"
		if strings.HasSuffix(name, suffix) {
			name = strings.TrimSuffix(name, suffix)
		} else if strings.HasSuffix(name, "."+namespace+".svc") {
			name = strings.TrimSuffix(name, "."+namespace+".svc")
		} else if strings.HasSuffix(name, "."+namespace) {
			name = strings.TrimSuffix(name, "."+namespace)
		} else if strings.Contains(name, ".") {
			return target{}, diagnosticError("connection Service is outside the configured namespace")
		}
		service, ok := serviceByName[name]
		if !ok || len(service.Spec.Selector) == 0 || service.Spec.ExternalName != "" {
			return target{}, diagnosticError("connection requires a selected local Service")
		}
		var owner string
		for depName, dep := range byName {
			if labels.SelectorFromSet(service.Spec.Selector).Matches(labels.Set(dep.Spec.Template.Labels)) {
				if owner != "" {
					return target{}, diagnosticError("Service selector matches multiple workload owners")
				}
				owner = depName
			}
		}
		member, ok := members[owner]
		if !ok || member.Kind != kind {
			return target{}, diagnosticError("Service owner has no compatible canonical declaration")
		}
		port := 80
		if u.Port() != "" {
			port, err = strconv.Atoi(u.Port())
			if err != nil {
				return target{}, diagnosticError("invalid connection port")
			}
		}
		targetPort := 0
		selectedPortName := ""
		for _, p := range service.Spec.Ports {
			if int(p.Port) != port {
				continue
			}
			selectedPortName = p.Name
			if p.Protocol != "" && p.Protocol != corev1.ProtocolTCP {
				return target{}, diagnosticError("only TCP Service ports support HTTP mediation")
			}
			targetPort = int(p.TargetPort.IntVal)
			if targetPort == 0 && p.TargetPort.StrVal != "" {
				for _, c := range byName[owner].Spec.Template.Spec.Containers {
					for _, cp := range c.Ports {
						if cp.Name == p.TargetPort.StrVal {
							targetPort = int(cp.ContainerPort)
						}
					}
				}
			}
			if targetPort == 0 {
				if p.TargetPort.StrVal != "" {
					return target{}, diagnosticError("named Service target port is absent from the workload")
				}
				targetPort = port
			}
		}
		if targetPort == 0 {
			return target{}, diagnosticError("connection port is absent from Service")
		}
		if kind == reconciler.MCPResource {
			integration, err := r.mcpLoopbackIntegration(ctx, byName[owner])
			if err != nil {
				return target{}, err
			}
			if integration != nil && (targetPort != integration.ListenerPort || port != integration.BackendPort) {
				return target{}, diagnosticError("loopback MCP Service must preserve public port 8001 and target protected ingress 8002")
			}
		}
		slices := &discoveryv1.EndpointSliceList{}
		if err := r.List(ctx, slices, client.InNamespace(namespace), client.MatchingLabels{discoveryv1.LabelServiceName: name}); err != nil {
			return target{}, err
		}
		for _, slice := range slices.Items {
			if len(slice.Endpoints) > 0 && !validEndpointSlicePort(slice, selectedPortName, targetPort) {
				return target{}, diagnosticError("EndpointSlice port differs from the selected Service target")
			}
			for _, endpoint := range slice.Endpoints {
				if endpoint.TargetRef == nil || endpoint.TargetRef.Kind != "Pod" || endpoint.TargetRef.Namespace != "" && endpoint.TargetRef.Namespace != namespace {
					return target{}, diagnosticError("EndpointSlice does not identify a local Pod")
				}
				pod := &corev1.Pod{}
				if err := r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: endpoint.TargetRef.Name}, pod); err != nil {
					return target{}, err
				}
				podIPs := map[string]bool{}
				for _, ip := range pod.Status.PodIPs {
					podIPs[ip.IP] = true
				}
				for _, ip := range endpoint.Addresses {
					if !podIPs[ip] {
						return target{}, diagnosticError("EndpointSlice address differs from actual Pod addresses")
					}
				}
				if endpoint.TargetRef.UID != "" && endpoint.TargetRef.UID != pod.UID {
					return target{}, diagnosticError("EndpointSlice references a replaced Pod")
				}
				if err := r.validateLocalPodOwner(ctx, *pod, byName[owner]); err != nil {
					return target{}, diagnosticError("EndpointSlice owner differs from declared Service workload")
				}
			}
		}
		return target{dep: owner, host: name + suffix, path: strings.TrimRight(u.EscapedPath(), "/"), port: port, targetPort: targetPort}, nil
	}
	names := make([]string, 0, len(members))
	for name := range members {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		member := members[name]
		if member.Kind != reconciler.AgentResource {
			continue
		}
		dep := byName[name]
		settings, err := r.deploymentSettings(ctx, dep)
		if err != nil {
			return nil, nil, nil, err
		}
		sa := dep.Spec.Template.Spec.ServiceAccountName
		if sa == "" {
			sa = "default"
		}
		local := &envoy.WorkloadIdentity{MASID: ids.MASID, SourceAgentID: member.AgentID, Namespace: namespace, ServiceAccount: sa, DeploymentUID: string(dep.UID)}
		add := func(t target, destination, protocol, item, activity, path string, methods []string) {
			route := envoy.Route{Path: path, MASID: ids.MASID, SourceAgentID: member.AgentID, DestinationAgentID: destination, Protocol: protocol, ItemKind: item, OperatingModel: "white-box", ActivityProfile: "external", ActivityContext: activity, UpstreamCluster: fmt.Sprintf("outbound|%d||%s", t.port, t.host), SourceMode: "istio_local_workload", LocalWorkload: local, JSONRPCMethods: methods}
			specs[name].Mediation.Outbound.Routes = append(specs[name].Mediation.Outbound.Routes, route)
			if t.dep != "" {
				route.SourceMode = ""
				route.LocalWorkload = nil
				route.SourceURISAN = "spiffe://cluster.local/ns/" + namespace + "/sa/" + sa
				route.UpstreamCluster = fmt.Sprintf("inbound|%d||", t.targetPort)
				specs[t.dep].Mediation.Inbound.Routes = append(specs[t.dep].Mediation.Inbound.Routes, route)
			}
		}
		if raw := settings["A2A_HTTP_URLS"]; raw != "" {
			var peers map[string]string
			if json.Unmarshal([]byte(raw), &peers) != nil || peers == nil {
				return nil, nil, nil, diagnosticError("A2A_HTTP_URLS must contain a string map")
			}
			aliases := make([]string, 0, len(peers))
			for alias := range peers {
				aliases = append(aliases, alias)
			}
			sort.Strings(aliases)
			for _, alias := range aliases {
				t, err := resolve(peers[alias], reconciler.AgentResource)
				if err != nil {
					return nil, nil, nil, err
				}
				for _, method := range []string{"message:send", "message:stream"} {
					add(t, members[t.dep].AgentID, "a2a", "l9_message", "a2a_observe", t.path+"/"+method, nil)
				}
			}
		}
		if raw := settings["MCP_SERVER_URL"]; raw != "" {
			t, err := resolve(raw, reconciler.MCPResource)
			if err != nil {
				return nil, nil, nil, err
			}
			path := t.path
			if path == "" {
				path = "/"
			}
			add(t, members[t.dep].MCPServerID, "mcp", "tool_call", "mcp_observe", path, []string{"tools/call"})
			if control := settings["MCP_CONTROL_URL"]; control != "" && control != raw {
				return nil, nil, nil, diagnosticError("distinct MCP control endpoints require a qualified integration")
			}
		}
		for _, setting := range []string{"OPENAI_BASE_URL", "AI_GATEWAY_BASE_URL"} {
			if raw := settings[setting]; raw != "" {
				u, err := url.Parse(raw)
				if err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" {
					unsupported[name] = append(unsupported[name], "OpaqueHTTPSProvider:"+setting)
					continue
				}
				if err != nil || u.Scheme != "http" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
					return nil, nil, nil, diagnosticError("provider endpoint is malformed or unsupported")
				}
				id := external[setting]
				if id == "" {
					return nil, nil, nil, diagnosticError("external provider requires an explicit canonical destination ID")
				}
				port := 80
				if u.Port() != "" {
					port, err = strconv.Atoi(u.Port())
					if err != nil || port < 1 || port > 65535 {
						return nil, nil, nil, diagnosticError("invalid provider port")
					}
				}
				add(target{host: u.Hostname(), port: port}, id, "llm", "l9_message", "http", strings.TrimRight(u.EscapedPath(), "/")+"/chat/completions", nil)
			}
		}
	}
	profiles := map[string]string{}
	mediated := 0
	for name, spec := range specs {
		count := len(spec.Mediation.Inbound.Routes) + len(spec.Mediation.Outbound.Routes)
		mediated += count
		// Identity propagation also applies to route-free declared members. Keep
		// their lack of mediated coverage explicit through qualification and status.
		if count == 0 {
			unsupported[name] = append(unsupported[name], "NoSupportedMediatedConnection")
		}
		for _, direction := range []struct {
			name   string
			routes []envoy.Route
		}{{"inbound", spec.Mediation.Inbound.Routes}, {"outbound", spec.Mediation.Outbound.Routes}} {
			if err := (envoy.RouteTable{Direction: direction.name, Routes: direction.routes}).Validate(); err != nil {
				return nil, nil, nil, diagnosticError("generated route topology is ambiguous or unsupported")
			}
		}
		raw, err := json.Marshal(spec)
		if err != nil {
			return nil, nil, nil, err
		}
		profiles[name] = string(raw)
	}
	if len(members) > 0 && mediated == 0 {
		return nil, nil, nil, diagnosticError("deployment has no supported declared connections")
	}
	return profiles, members, unsupported, nil
}

func matchDeploymentSelector(dep *appsv1.Deployment, pod corev1.Pod) bool {
	selector, err := metav1.LabelSelectorAsSelector(dep.Spec.Selector)
	return err == nil && selector.Matches(labels.Set(pod.Labels))
}

func validEndpointSlicePort(slice discoveryv1.EndpointSlice, name string, targetPort int) bool {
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
