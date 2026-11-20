// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"context"
	"fmt"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

type controlEndpoint struct {
	owner, host, path string
	port, targetPort  int
}

func controlAddress(raw string) (controlEndpoint, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return controlEndpoint{}, common.DiagnosticError("operational endpoint requires inspected HTTP without credentials, query or fragment")
	}
	port := 80
	if u.Port() != "" {
		port, err = strconv.Atoi(u.Port())
		if err != nil || port < 1 || port > 65535 {
			return controlEndpoint{}, common.DiagnosticError("invalid operational endpoint port")
		}
	}
	return controlEndpoint{host: u.Hostname(), path: strings.TrimRight(u.EscapedPath(), "/"), port: port}, nil
}

// Public NOA ingress is a routing-only integration, not an A2A business grant.
// Resolve its configured native Service, retaining a certificate-bound receiver
// control. An arbitrary external destination cannot become an ingress exception.
func resolveIngressTarget(services map[string]corev1.Service, deps map[string]*appsv1.Deployment) func(string, string) (controlEndpoint, error) {
	return func(raw, ns string) (controlEndpoint, error) {
		target, err := controlAddress(raw)
		if err != nil {
			return target, err
		}
		name := strings.TrimSuffix(target.host, ".")
		for _, suffix := range []string{"." + ns + ".svc.cluster.local", "." + ns + ".svc", "." + ns} {
			if strings.HasSuffix(name, suffix) {
				name = strings.TrimSuffix(name, suffix)
				break
			}
		}
		service, ok := services[name]
		if !ok || len(service.Spec.Selector) == 0 || service.Spec.ExternalName != "" {
			return target, common.DiagnosticError("ingress control requires a selected local Service")
		}
		for name, dep := range deps {
			if labels.SelectorFromSet(service.Spec.Selector).Matches(labels.Set(dep.Spec.Template.Labels)) {
				if target.owner != "" {
					return target, common.DiagnosticError("ingress control has ambiguous workload owner")
				}
				target.owner = name
			}
		}
		if target.owner == "" {
			return target, common.DiagnosticError("ingress control workload owner is absent")
		}
		for _, p := range service.Spec.Ports {
			if int(p.Port) == target.port && (p.Protocol == "" || p.Protocol == corev1.ProtocolTCP) {
				target.targetPort = int(p.TargetPort.IntVal)
				if p.TargetPort.StrVal != "" {
					for _, c := range deps[target.owner].Spec.Template.Spec.Containers {
						for _, cp := range c.Ports {
							if cp.Name == p.TargetPort.StrVal {
								target.targetPort = int(cp.ContainerPort)
							}
						}
					}
				}
				if target.targetPort == 0 && p.TargetPort.StrVal == "" {
					target.targetPort = target.port
				}
			}
		}
		if target.targetPort == 0 {
			return target, common.DiagnosticError("ingress control Service port is absent")
		}
		target.host = name + "." + ns + ".svc.cluster.local"
		return target, nil
	}
}

func addControl(direction *envoy.DirectionSpec, control envoy.ControlRoute) {
	for _, prior := range direction.ControlRoutes {
		if prior == control {
			return
		}
	}
	direction.ControlRoutes = append(direction.ControlRoutes, control)
}

func (r *Discovery) addOperationalControls(ctx context.Context, ns string, deps map[string]*appsv1.Deployment, specs map[string]envoy.SidecarSpec, ingress func(string, string) (controlEndpoint, error)) error {
	for name, spec := range specs {
		dep := deps[name]
		if err := addPublicIngress(dep, spec.Mediation.Inbound); err != nil {
			return err
		}
		settings, err := r.Settings(ctx, dep)
		if err != nil {
			return err
		}
		if raw := settings["OTLP_HTTP_ENDPOINT"]; raw != "" {
			t, err := controlAddress(raw)
			if err != nil {
				return err
			}
			host := t.host
			// Istio uses the canonical registry cluster for a local Service, including
			// when the application's original URL uses a short name.
			if !strings.Contains(host, ".") {
				host += "." + ns + ".svc.cluster.local"
			}
			for _, signal := range []string{"traces", "logs", "metrics"} {
				addControl(spec.Mediation.Outbound, envoy.ControlRoute{Method: "POST", Path: t.path + "/v1/" + signal, UpstreamCluster: fmt.Sprintf("outbound|%d||%s", t.port, host)})
			}
		}
		if raw := settings["NOA_MODERATOR_URL"]; raw != "" {
			t, err := ingress(raw, ns)
			if err != nil {
				return err
			}
			receiver, ok := specs[t.owner]
			if !ok {
				return common.DiagnosticError("NOA ingress target must be a declared workload")
			}
			sa := dep.Spec.Template.Spec.ServiceAccountName
			if sa == "" {
				sa = "default"
			}
			// The client appends endpoints to its configured base URL.
			base := t.path
			for _, entry := range []struct{ method, path string }{{"POST", base + "/ask"}, {"GET", base + "/ready"}} {
				addControl(spec.Mediation.Outbound, envoy.ControlRoute{Method: entry.method, Path: entry.path, UpstreamCluster: fmt.Sprintf("outbound|%d||%s", t.port, t.host)})
				addControl(receiver.Mediation.Inbound, envoy.ControlRoute{Method: entry.method, Path: entry.path, UpstreamCluster: fmt.Sprintf("inbound|%d||", t.targetPort), SourceURISAN: "spiffe://cluster.local/ns/" + ns + "/sa/" + sa})
			}
		}
		for _, c := range dep.Spec.Template.Spec.Containers {
			for _, probe := range []*corev1.Probe{c.StartupProbe, c.ReadinessProbe, c.LivenessProbe} {
				if probe == nil || probe.HTTPGet == nil || probe.HTTPGet.Host != "" || probe.HTTPGet.Scheme == corev1.URISchemeHTTPS {
					continue
				}
				port := int(probe.HTTPGet.Port.IntVal)
				if probe.HTTPGet.Port.StrVal != "" {
					for _, p := range c.Ports {
						if p.Name == probe.HTTPGet.Port.StrVal {
							port = int(p.ContainerPort)
						}
					}
				}
				path := probe.HTTPGet.Path
				if path == "" {
					path = "/"
				}
				if port > 0 {
					addControl(spec.Mediation.Inbound, envoy.ControlRoute{Method: "GET", Path: path, UpstreamCluster: fmt.Sprintf("inbound|%d||", port)})
				}
			}
		}
	}
	// Several sources and the receiver's own probes contribute to the same
	// table. Canonical ordering keeps its digest stable across map iteration.
	for _, spec := range specs {
		for _, direction := range []*envoy.DirectionSpec{spec.Mediation.Inbound, spec.Mediation.Outbound} {
			slices.SortFunc(direction.ControlRoutes, func(a, b envoy.ControlRoute) int {
				for _, pair := range [][2]string{{a.Method, b.Method}, {a.Path, b.Path}, {a.UpstreamCluster, b.UpstreamCluster}, {a.SourceURISAN, b.SourceURISAN}} {
					if c := strings.Compare(pair[0], pair[1]); c != 0 {
						return c
					}
				}
				return 0
			})
		}
	}

	return nil
}
