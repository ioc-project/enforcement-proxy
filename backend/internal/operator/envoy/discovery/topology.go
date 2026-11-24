// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/contract"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
)

// Only documented, non-secret deployment connection fields enter discovery.
func (r *Discovery) Settings(ctx context.Context, dep *appsv1.Deployment) (map[string]string, error) {
	out := map[string]string{}
	set := func(key, value string) error {
		if !kube.SupportedSettings[key] {
			return nil
		}
		if old, ok := out[key]; ok && old != value {
			return common.DiagnosticError("application containers have conflicting connection settings")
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
				return nil, common.DiagnosticError("secret envFrom cannot establish public connection topology")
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
			if !kube.SupportedSettings[env.Name] {
				continue
			}
			value := env.Value
			if env.ValueFrom != nil {
				if env.ValueFrom.ConfigMapKeyRef == nil {
					return nil, common.DiagnosticError("connection setting requires literal or ConfigMap value")
				}
				ref := env.ValueFrom.ConfigMapKeyRef
				cm := &corev1.ConfigMap{}
				if err := r.Get(ctx, types.NamespacedName{Namespace: dep.Namespace, Name: ref.Name}, cm); err != nil {
					return nil, err
				}
				var ok bool
				value, ok = cm.Data[ref.Key]
				if !ok {
					return nil, common.DiagnosticError("connection ConfigMap key is absent")
				}
			}
			if err := set(env.Name, value); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func (r *Discovery) BuildTopology(ctx context.Context, namespace string, ids reconciler.IdentityConfig) (map[string]string, map[string]reconciler.WorkloadIdentity, map[string][]string, error) {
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
		inventory = append(inventory, reconciler.ObservedWorkload{Reference: kube.DeploymentReference(namespace, dep.Name), OwnerUID: string(dep.UID)})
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
		name, err := kube.WorkloadName(identity.Reference, namespace)
		if err != nil {
			return nil, nil, nil, err
		}
		members[name] = identity
		specs[name] = envoy.SidecarSpec{Mediation: &envoy.MediationSpec{Inbound: &envoy.DirectionSpec{Routes: []envoy.Route{}, UnmatchedAction: "deny"}, Outbound: &envoy.DirectionSpec{Routes: []envoy.Route{}, UnmatchedAction: "deny"}}}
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
			return target{}, common.DiagnosticError("transparent HTTP discovery requires an HTTP Service endpoint without credentials, query or fragment")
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
			return target{}, common.DiagnosticError("connection Service is outside the configured namespace")
		}
		service, ok := serviceByName[name]
		if !ok || len(service.Spec.Selector) == 0 || service.Spec.ExternalName != "" {
			return target{}, common.DiagnosticError("connection requires a selected local Service")
		}
		var owner string
		for depName, dep := range byName {
			if labels.SelectorFromSet(service.Spec.Selector).Matches(labels.Set(dep.Spec.Template.Labels)) {
				if owner != "" {
					return target{}, common.DiagnosticError("Service selector matches multiple workload owners")
				}
				owner = depName
			}
		}
		member, ok := members[owner]
		if !ok || member.Kind != kind {
			return target{}, common.DiagnosticError("Service owner has no compatible canonical declaration")
		}
		port := 80
		if u.Port() != "" {
			port, err = strconv.Atoi(u.Port())
			if err != nil {
				return target{}, common.DiagnosticError("invalid connection port")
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
				return target{}, common.DiagnosticError("only TCP Service ports support HTTP mediation")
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
					return target{}, common.DiagnosticError("named Service target port is absent from the workload")
				}
				targetPort = port
			}
		}
		if targetPort == 0 {
			return target{}, common.DiagnosticError("connection port is absent from Service")
		}
		if kind == reconciler.MCPResource {
			integration, err := r.Loopback(ctx, byName[owner])
			if err != nil {
				return target{}, err
			}
			if integration != nil && (targetPort != integration.ListenerPort || port != integration.BackendPort) {
				return target{}, common.DiagnosticError("loopback MCP Service must preserve public port 8001 and target protected ingress 8002")
			}
		}
		slices := &discoveryv1.EndpointSliceList{}
		if err := r.List(ctx, slices, client.InNamespace(namespace), client.MatchingLabels{discoveryv1.LabelServiceName: name}); err != nil {
			return target{}, err
		}
		for _, slice := range slices.Items {
			if len(slice.Endpoints) > 0 && !kube.ValidEndpointSlicePort(slice, selectedPortName, targetPort) {
				return target{}, common.DiagnosticError("EndpointSlice port differs from the selected Service target")
			}
			for _, endpoint := range slice.Endpoints {
				if endpoint.TargetRef == nil || endpoint.TargetRef.Kind != "Pod" || endpoint.TargetRef.Namespace != "" && endpoint.TargetRef.Namespace != namespace {
					return target{}, common.DiagnosticError("EndpointSlice does not identify a local Pod")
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
						return target{}, common.DiagnosticError("EndpointSlice address differs from actual Pod addresses")
					}
				}
				if endpoint.TargetRef.UID != "" && endpoint.TargetRef.UID != pod.UID {
					return target{}, common.DiagnosticError("EndpointSlice references a replaced Pod")
				}
				if err := kube.ValidatePodOwner(ctx, r, *pod, byName[owner]); err != nil {
					return target{}, common.DiagnosticError("EndpointSlice owner differs from declared Service workload")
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
		settings, err := r.Settings(ctx, dep)
		if err != nil {
			return nil, nil, nil, err
		}
		if _, err := contract.ParseProviderTLS(dep.Spec.Template.Annotations[contract.ProviderTLSAnnotation], settings); err != nil {
			return nil, nil, nil, err
		}
		sa := dep.Spec.Template.Spec.ServiceAccountName
		if sa == "" {
			sa = "default"
		}
		local := &envoy.WorkloadIdentity{MASID: ids.MASID, SourceAgentID: member.AgentID, Namespace: namespace, ServiceAccount: sa, DeploymentUID: string(dep.UID)}
		add := func(t target, destination, protocol, item, activity, path string, methods []string) {
			route := envoy.Route{Path: path, MASID: ids.MASID, SourceAgentID: member.AgentID, DestinationAgentID: destination, Protocol: protocol, ItemKind: item, OperatingModel: "white-box", ActivityProfile: "external", ActivityContext: activity, UpstreamCluster: fmt.Sprintf("outbound|%d||%s", t.port, t.host), SourceMode: "istio_local_workload", LocalWorkload: local, JSONRPCMethods: methods}
			if protocol == "mcp" {
				route.JSONRPCControlMethods = []string{"initialize", "notifications/initialized", "tools/list", "ping", "server/discover"}
				route.ControlHTTPMethods = []string{"GET", "DELETE"}
			}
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
				return nil, nil, nil, common.DiagnosticError("A2A_HTTP_URLS must contain a string map")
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
				return nil, nil, nil, common.DiagnosticError("distinct MCP control endpoints require a qualified integration")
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
					return nil, nil, nil, common.DiagnosticError("provider endpoint is malformed or unsupported")
				}
				id := external[setting]
				if id == "" {
					return nil, nil, nil, common.DiagnosticError("external provider requires an explicit canonical destination ID")
				}
				port := 80
				if u.Port() != "" {
					port, err = strconv.Atoi(u.Port())
					if err != nil || port < 1 || port > 65535 {
						return nil, nil, nil, common.DiagnosticError("invalid provider port")
					}
				}
				add(target{host: u.Hostname(), port: port}, id, "llm", "l9_message", "http", strings.TrimRight(u.EscapedPath(), "/")+"/chat/completions", nil)
			}
		}
	}
	if err := r.addOperationalControls(ctx, namespace, byName, specs, resolveIngressTarget(serviceByName, byName)); err != nil {
		return nil, nil, nil, err
	}
	profiles := map[string]string{}
	mediated := 0
	for name, spec := range specs {
		count := len(spec.Mediation.Inbound.Routes) + len(spec.Mediation.Outbound.Routes)
		mediated += count
		// Identity propagation also applies to route-free declared members. Keep
		// their lack of mediated coverage explicit through qualification and status.
		if count == 0 && !OperationalOnly(spec) {
			unsupported[name] = append(unsupported[name], "NoSupportedMediatedConnection")
		}
		for _, direction := range []struct {
			name string
			spec *envoy.DirectionSpec
		}{{"inbound", spec.Mediation.Inbound}, {"outbound", spec.Mediation.Outbound}} {
			if err := (envoy.RouteTable{Direction: direction.name, Routes: direction.spec.Routes, UnmatchedAction: direction.spec.UnmatchedAction, ControlRoutes: direction.spec.ControlRoutes}).Validate(); err != nil {
				return nil, nil, nil, common.DiagnosticError("generated route topology is ambiguous or unsupported")
			}
		}
		raw, err := json.Marshal(spec)
		if err != nil {
			return nil, nil, nil, err
		}
		profiles[name] = string(raw)
	}
	if len(members) > 0 && mediated == 0 {
		return nil, nil, nil, common.DiagnosticError("deployment has no supported declared connections")
	}
	return profiles, members, unsupported, nil
}

// OperationalOnly identifies an explicit contained public caller with no
// business connections. Controls never become CF-authorized business routes.
func OperationalOnly(spec envoy.SidecarSpec) bool {
	if spec.Mediation == nil || spec.Mediation.Inbound == nil || spec.Mediation.Outbound == nil {
		return false
	}
	if len(spec.Mediation.Inbound.Routes)+len(spec.Mediation.Outbound.Routes) != 0 {
		return false
	}
	// Only the explicit NOA public caller integration qualifies as operational-only.
	// Telemetry/probes alone cannot turn an arbitrary route-free member Active.
	public := false
	for _, c := range spec.Mediation.Inbound.ControlRoutes {
		if c.Method == "POST" && c.Path == "/ask" && c.SourceURISAN == "" {
			public = true
		}
	}
	if !public {
		return false
	}
	for _, ask := range spec.Mediation.Outbound.ControlRoutes {
		if ask.Method != "POST" || ask.Path != "/ask" {
			continue
		}
		for _, ready := range spec.Mediation.Outbound.ControlRoutes {
			if ready.Method == "GET" && ready.Path == "/ready" && ready.UpstreamCluster == ask.UpstreamCluster {
				return true
			}
		}
	}
	return false
}
