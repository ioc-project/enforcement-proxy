// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package plan

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

type EnvoyOptions struct {
	// LocalMaterial keeps private files in the supervisor's ephemeral filesystem.
	LocalMaterial bool
	// HostGateway is an optional Docker host alias resolved inside the local gateway.
	HostGateway     string
	ReplicaSources  map[string]string
	Installation    string
	Epoch           string
	GatewayService  string
	GatewayHost     string
	ListenerPort    int
	OutputDirectory string
	Lease           time.Duration
}

const (
	DefaultRouteTimeout = 240 * time.Second
	envoyIdleDefault    = 300 * time.Second
)

type HTTPUpstream struct {
	Host      string
	Port      int
	TLS       bool
	Authority string
	Path      string
}

type HTTPRoute struct {
	envoy.Route
	Upstream HTTPUpstream
}

type HTTPControlRoute struct {
	envoy.ControlRoute
	Upstream HTTPUpstream
}

type HTTPPlan struct {
	ControlRoutes    []HTTPControlRoute
	EnvoyContainment *DockerEnvoyContainment
	OpenShell        *OpenShellPlan
	Replicas         *ReplicaExpansion
	InputFingerprint string
	Generation       string
	Routes           []HTTPRoute
	Workloads        map[string]WorkloadOverride
	SourceSANs       map[string]string
	EnvoyConfig      []byte
	SidecarConfig    []byte
	ComposeOverride  []byte
}

func parseHTTPAddress(raw string) (HTTPUpstream, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return HTTPUpstream{}, errors.New("connection must be a plain HTTP(S) endpoint without credentials, query or fragment")
	}
	port := 80
	if u.Scheme == "https" {
		port = 443
	}
	if u.Port() != "" {
		port, err = strconv.Atoi(u.Port())
		if err != nil || port < 1 || port > 65535 {
			return HTTPUpstream{}, errors.New("connection port is invalid")
		}
	}
	return HTTPUpstream{Host: u.Hostname(), Port: port, TLS: u.Scheme == "https", Authority: u.Host, Path: strings.TrimRight(u.EscapedPath(), "/")}, nil
}

// BuildHTTPPlan discovers supported A2A HTTP, MCP HTTP and OpenAI-compatible
// connections from application settings. It generates both adapter files and
// connection overrides; there is no independent handwritten route table.
func BuildHTTPPlan(ids declaration.IdentityConfig, model ComposeModel, opts EnvoyOptions) (HTTPPlan, error) {
	if err := ids.Validate(); err != nil {
		return HTTPPlan{}, err
	}
	if model.Name == "" || opts.Installation == "" || opts.Epoch == "" || opts.GatewayHost == "" || opts.ListenerPort < 1 || opts.ListenerPort > 65535 || !filepath.IsAbs(opts.OutputDirectory) {
		return HTTPPlan{}, errors.New("complete installation and gateway configuration required")
	}
	gateway, ok := model.Services[opts.GatewayService]
	if !ok {
		return HTTPPlan{}, errors.New("declared gateway service is absent")
	}
	byService := map[string]declaration.WorkloadIdentity{}
	for _, identity := range ids.Workloads {
		platform, project, err := declaration.ParseWorkloadRef(identity.Reference)
		if err != nil || platform != "docker" || project != model.Name {
			return HTTPPlan{}, errors.New("identity reference is outside the Compose project")
		}
		service := strings.SplitN(identity.Reference, "/service:", 2)[1]
		if _, exists := model.Services[service]; !exists {
			return HTTPPlan{}, errors.New("declared workload is absent from Compose model")
		}
		byService[service] = identity
	}
	sources := make(map[string]declaration.WorkloadIdentity, len(byService))
	for service, identity := range byService {
		sources[service] = identity
	}
	for clone, original := range opts.ReplicaSources {
		identity, ok := byService[original]
		if !ok || !contract.ServiceName(clone) || clone == opts.GatewayService {
			return HTTPPlan{}, errors.New("replica source is outside the validated workload declaration")
		}
		if _, ok := model.Services[clone]; !ok {
			return HTTPPlan{}, errors.New("replica source is absent from discovered deployment")
		}
		if _, conflict := byService[clone]; conflict && clone != original {
			return HTTPPlan{}, errors.New("replica source conflicts with an independently declared workload")
		}
		sources[clone] = identity
		delete(sources, original)
	}
	external := map[string]string{}
	for _, dest := range ids.ExternalDestinations {
		external[dest.Setting] = dest.AgentID
	}
	plan := HTTPPlan{Workloads: map[string]WorkloadOverride{}, SourceSANs: map[string]string{}}
	proxyBase := "https://" + net.JoinHostPort(opts.GatewayHost, strconv.Itoa(opts.ListenerPort))
	services := make([]string, 0, len(sources))
	for key := range sources {
		services = append(services, key)
	}
	slices.Sort(services)
	for _, service := range services {
		identity := sources[service]
		settings := model.Services[service].Environment
		environment := map[string]string{"MAS_ID": ids.MASID, "WORKSPACE": "default", "AGENT_ID": "", "MCP_SERVER_ID": ""}
		if identity.Kind == declaration.MCPResource {
			environment["MCP_SERVER_ID"] = identity.MCPServerID
			if settings["OTLP_HTTP_ENDPOINT"] == "" {
				plan.Workloads[service] = WorkloadOverride{Environment: environment}
				continue
			}
		} else {
			environment["AGENT_ID"] = identity.AgentID
		}
		physicalReference := identity.Reference
		if opts.ReplicaSources[service] != "" {
			physicalReference += "|instance:" + service
		}
		sourceKey := contract.ShortHash(physicalReference)
		san := "spiffe://ioc.local/" + contract.ShortHash(opts.Installation) + "/" + sourceKey
		plan.SourceSANs[service] = san
		prefix := "/ioc/" + sourceKey
		resolveLocal := func(raw string, kind declaration.ResourceKind) (HTTPUpstream, string, error) {
			upstream, err := parseHTTPAddress(raw)
			if err != nil {
				return HTTPUpstream{}, "", err
			}
			target, ok := byService[upstream.Host]
			if !ok || target.Kind != kind {
				return HTTPUpstream{}, "", errors.New("connection target has no explicit compatible workload identity")
			}
			if kind == declaration.MCPResource {
				server := model.Services[upstream.Host]
				if server.Environment["MCP_SERVER_HOST"] == "127.0.0.1" {
					if server.NetworkMode == "" || server.NetworkMode != gateway.NetworkMode {
						return HTTPUpstream{}, "", errors.New("loopback MCP is not colocated with the gateway network namespace")
					}
					upstream.Host = "127.0.0.1"
					upstream.Authority = net.JoinHostPort(upstream.Host, strconv.Itoa(upstream.Port))
				}
				return upstream, target.MCPServerID, nil
			}
			if target.AgentIDs != nil {
				return HTTPUpstream{}, "", errors.New("shared destination requires an explicit logical target")
			}
			return upstream, target.AgentID, nil
		}
		appendControl := func(path, method string, upstream HTTPUpstream) {
			cluster := "upstream-" + contract.ShortHash(fmt.Sprintf("%s|%d|%t|%s", upstream.Host, upstream.Port, upstream.TLS, upstream.Authority))
			plan.ControlRoutes = append(plan.ControlRoutes, HTTPControlRoute{ControlRoute: envoy.ControlRoute{Method: method, Path: path, UpstreamCluster: cluster, SourceURISAN: san}, Upstream: upstream})
		}
		if raw := settings["OTLP_HTTP_ENDPOINT"]; raw != "" {
			upstream, err := parseHTTPAddress(raw)
			if err != nil {
				return HTTPPlan{}, err
			}
			for _, signal := range []string{"traces", "logs", "metrics"} {
				target := upstream
				target.Path += "/v1/" + signal
				appendControl(prefix+"/telemetry/v1/"+signal, "POST", target)
			}
			environment["OTLP_HTTP_ENDPOINT"] = proxyBase + prefix + "/telemetry"
			environment["OTEL_EXPORTER_OTLP_CERTIFICATE"] = "/credentials/ca.crt"
			environment["OTEL_EXPORTER_OTLP_CLIENT_CERTIFICATE"] = "/credentials/client.crt"
			environment["OTEL_EXPORTER_OTLP_CLIENT_KEY"] = "/credentials/client.key"
		}
		environment["HTTP_CA_FILE"] = "/credentials/ca.crt"
		environment["HTTP_CERT_FILE"] = "/credentials/client.crt"
		environment["HTTP_KEY_FILE"] = "/credentials/client.key"
		if identity.Kind == declaration.MCPResource {
			plan.Workloads[service] = WorkloadOverride{Environment: environment}
			continue
		}
		if raw := settings["NOA_MODERATOR_URL"]; raw != "" {
			upstream, _, err := resolveLocal(raw, declaration.AgentResource)
			if err != nil {
				return HTTPPlan{}, err
			}
			for _, entry := range []struct{ method, path string }{{"POST", "/ask"}, {"GET", "/ready"}} {
				target := upstream
				target.Path += entry.path
				appendControl(prefix+"/ingress"+entry.path, entry.method, target)
			}
			environment["NOA_MODERATOR_URL"] = proxyBase + prefix + "/ingress"
		}
		addAgentRoutes := func(prefix, agentID string, environment map[string]string) error {
			appendRoute := func(path string, upstream HTTPUpstream, destination, protocol, item, activity string, methods []string) {
				cluster := "upstream-" + contract.ShortHash(fmt.Sprintf("%s|%d|%t|%s", upstream.Host, upstream.Port, upstream.TLS, upstream.Authority))
				plan.Routes = append(plan.Routes, HTTPRoute{Route: envoy.Route{Path: path, MASID: ids.MASID, SourceAgentID: agentID, DestinationAgentID: destination, SourceURISAN: san, UpstreamCluster: cluster, Protocol: protocol, ItemKind: item, ActivityContext: activity, OperatingModel: "white-box", JSONRPCMethods: methods}, Upstream: upstream})
			}
			if raw := settings["A2A_HTTP_URLS"]; raw != "" {
				var connections map[string]string
				if err := json.Unmarshal([]byte(raw), &connections); err != nil || connections == nil {
					return errors.New("A2A_HTTP_URLS must be a map of connection names to URLs")
				}
				aliases := make([]string, 0, len(connections))
				for alias := range connections {
					aliases = append(aliases, alias)
				}
				slices.Sort(aliases)
				overrides := map[string]string{}
				for _, alias := range aliases {
					upstream, destination, err := resolveLocal(connections[alias], declaration.AgentResource)
					if err != nil {
						return err
					}
					base := prefix + "/a2a/" + contract.ShortHash(alias)
					for _, method := range []string{"message:send", "message:stream"} {
						routeUpstream := upstream
						routeUpstream.Path += "/" + method
						appendRoute(base+"/"+method, routeUpstream, destination, "a2a", "l9_message", "a2a_observe", nil)
					}
					overrides[alias] = proxyBase + base
				}
				raw, _ := json.Marshal(overrides)
				environment["A2A_HTTP_URLS"] = string(raw)
			}
			if raw := settings["MCP_SERVER_URL"]; raw != "" {
				upstream, destination, err := resolveLocal(raw, declaration.MCPResource)
				if err != nil {
					return err
				}
				for _, entry := range []struct{ setting, path string }{{"MCP_SERVER_URL", "call"}, {"MCP_CONTROL_URL", "control"}} {
					path := prefix + "/mcp/" + entry.path
					appendRoute(path, upstream, destination, "mcp", "tool_call", "mcp_observe", []string{"tools/call"})
					last := len(plan.Routes) - 1
					plan.Routes[last].JSONRPCControlMethods = []string{"initialize", "notifications/initialized", "tools/list", "ping", "server/discover"}
					plan.Routes[last].ControlHTTPMethods = []string{"GET", "DELETE"}
					environment[entry.setting] = proxyBase + path
				}
			}
			for _, setting := range []string{"AI_GATEWAY_BASE_URL", "OPENAI_BASE_URL"} {
				if raw := settings[setting]; raw != "" {
					id := external[setting]
					if id == "" {
						return errors.New("external provider has no explicit canonical destination ID")
					}
					upstream, err := parseHTTPAddress(raw)
					if err != nil {
						return err
					}
					upstream.Path += "/chat/completions"
					base := prefix + "/llm/" + strings.ToLower(setting)
					appendRoute(base+"/chat/completions", upstream, id, "llm", "l9_message", "http", nil)
					environment[setting] = proxyBase + base
				}
			}
			return nil
		}
		if identity.AgentIDs == nil {
			if err := addAgentRoutes(prefix, identity.AgentID, environment); err != nil {
				return HTTPPlan{}, err
			}
		} else {
			// A shared owner has one certificate and no default caller. Preview
			// each logical caller separately without changing control endpoints.
			bundles := map[string]map[string]string{}
			for _, key := range slices.Sorted(maps.Keys(identity.AgentIDs)) {
				endpoints := map[string]string{}
				if err := addAgentRoutes(prefix+"/agents/"+key, identity.AgentIDs[key], endpoints); err != nil {
					return HTTPPlan{}, err
				}
				for setting := range endpoints {
					environment[setting] = ""
				}
				endpoints["AGENT_ID"] = identity.AgentIDs[key]
				bundles[key] = endpoints
			}
			encoded, err := json.Marshal(bundles)
			if err != nil {
				return HTTPPlan{}, err
			}
			environment["IOC_AGENT_ROUTES"] = string(encoded)
		}
		plan.Workloads[service] = WorkloadOverride{Environment: environment}
	}
	if len(plan.Routes) == 0 {
		return HTTPPlan{}, errors.New("deployment has no supported declared outgoing connections")
	}
	slices.SortFunc(plan.Routes, func(a, b HTTPRoute) int { return strings.Compare(a.Path, b.Path) })
	canonical, _ := json.Marshal(struct {
		Epoch, Installation, Gateway string
		Port                         int
		Routes                       []HTTPRoute
		Controls                     []HTTPControlRoute
		Policy                       string
		Workloads                    map[string]WorkloadOverride
	}{opts.Epoch, opts.Installation, opts.GatewayHost, opts.ListenerPort, plan.Routes, plan.ControlRoutes, "protected-http-v2-informational-response-fence", plan.Workloads})
	plan.Generation = contract.ShortHash(string(canonical))
	input, _ := json.Marshal(struct {
		Installation, Gateway string
		Port                  int
		Routes                []HTTPRoute
		Controls              []HTTPControlRoute
		Policy                string
		Workloads             map[string]WorkloadOverride
	}{opts.Installation, opts.GatewayHost, opts.ListenerPort, plan.Routes, plan.ControlRoutes, "protected-http-v2-informational-response-fence", plan.Workloads})
	plan.InputFingerprint = contract.ShortHash(string(input))
	// Fence credentials from a previous physical/identity generation. This
	// physical fence is deliberately outside the logical input fingerprint.
	for service, san := range plan.SourceSANs {
		plan.SourceSANs[service] = san + "/" + contract.ShortHash(opts.Epoch)
	}
	for i := range plan.Routes {
		plan.Routes[i].SourceURISAN += "/" + contract.ShortHash(opts.Epoch)
	}
	for i := range plan.ControlRoutes {
		plan.ControlRoutes[i].SourceURISAN += "/" + contract.ShortHash(opts.Epoch)
	}
	generationRoot := filepath.Join(opts.OutputDirectory, "generations", plan.Generation)
	for service, item := range plan.Workloads {
		if _, ok := plan.SourceSANs[service]; ok {
			item.Volumes = []VolumeMount{{"bind", filepath.Join(generationRoot, "workloads", service), "/credentials", true}}
			plan.Workloads[service] = item
		}
	}
	overrides := map[string]WorkloadOverride{}
	for service, item := range plan.Workloads {
		overrides[service] = item
	}
	overrides[opts.GatewayService] = WorkloadOverride{Volumes: []VolumeMount{{"bind", filepath.Join(generationRoot, "envoy"), "/etc/envoy", true}, {"bind", filepath.Join(opts.OutputDirectory, "control"), "/etc/ioc/control", true}}}
	plan.ComposeOverride, _ = json.MarshalIndent(map[string]any{"services": overrides}, "", "  ")
	routes := make([]envoy.Route, len(plan.Routes))
	for i, route := range plan.Routes {
		routes[i] = route.Route
	}
	controls := make([]envoy.ControlRoute, len(plan.ControlRoutes))
	for i, route := range plan.ControlRoutes {
		controls[i] = route.ControlRoute
	}
	if err := (envoy.RouteTable{Direction: "outbound", Routes: routes, UnmatchedAction: "deny", ControlRoutes: controls}).Validate(); err != nil {
		return HTTPPlan{}, err
	}
	plan.SidecarConfig, _ = json.MarshalIndent(map[string]any{"mediation": map[string]any{"outbound": map[string]any{"routes": routes, "unmatched_action": "deny", "control_routes": controls}}}, "", "  ")
	plan.EnvoyConfig = renderEnvoy(plan, opts)
	return plan, nil
}

// This installation template contains filter/TLS plumbing only. Every cluster,
// route, rewrite and logical identity is generated from the deployment plan.
//
//go:embed templates/envoy-bootstrap.json
var envoyBootstrap []byte

func renderEnvoy(plan HTTPPlan, opts EnvoyOptions) []byte {
	var bootstrap map[string]any
	template := envoyBootstrap
	specPath, activationPath := "/etc/envoy/sidecar-spec.yaml", "/etc/ioc/control/control.json"
	if opts.LocalMaterial {
		// Change the fixed template before inserting any user-controlled values.
		template = []byte(strings.ReplaceAll(string(template), "/etc/envoy/", "/tmp/envoy/"))
		specPath, activationPath = "/tmp/envoy/sidecar-spec.yaml", "/tmp/control/control.json"
	}
	if err := json.Unmarshal(template, &bootstrap); err != nil {
		panic("invalid embedded Envoy bootstrap")
	}
	resources := bootstrap["static_resources"].(map[string]any)
	listener := resources["listeners"].([]any)[0].(map[string]any)
	listener["address"].(map[string]any)["socket_address"].(map[string]any)["port_value"] = opts.ListenerPort
	hcm := listener["filter_chains"].([]any)[0].(map[string]any)["filters"].([]any)[0].(map[string]any)["typed_config"].(map[string]any)
	routes := make([]any, 0, len(plan.Routes))
	clusters := map[string]any{}
	forwarding := append([]HTTPRoute{}, plan.Routes...)
	for _, control := range plan.ControlRoutes {
		forwarding = append(forwarding, HTTPRoute{Route: envoy.Route{Path: control.Path, UpstreamCluster: control.UpstreamCluster}, Upstream: control.Upstream})
	}
	routeTimeout := DefaultRouteTimeout + max(0, opts.Lease-runtimegate.DefaultMaxLease)
	if routeTimeout > envoyIdleDefault {
		hcm["stream_idle_timeout"] = envoyDuration(routeTimeout)
	}
	for _, item := range forwarding {
		routes = append(routes, map[string]any{"match": map[string]any{"path": item.Path}, "route": map[string]any{"cluster": item.UpstreamCluster, "prefix_rewrite": item.Upstream.Path, "host_rewrite_literal": item.Upstream.Authority, "timeout": envoyDuration(routeTimeout)}})
		address, discovery := item.Upstream.Host, "STRICT_DNS"
		if address == "host.docker.internal" && opts.HostGateway != "" {
			address, discovery = opts.HostGateway, "STATIC"
		}
		cluster := map[string]any{"name": item.UpstreamCluster, "type": discovery, "connect_timeout": "2s", "load_assignment": map[string]any{"cluster_name": item.UpstreamCluster, "endpoints": []any{map[string]any{"lb_endpoints": []any{map[string]any{"endpoint": map[string]any{"address": map[string]any{"socket_address": map[string]any{"address": address, "port_value": item.Upstream.Port}}}}}}}}}
		// Docker Desktop can publish an unreachable AAAA record for the host
		// alias. The development stack binds its ports on IPv4 loopback.
		if address == "host.docker.internal" {
			cluster["dns_lookup_family"] = "V4_ONLY"
		}
		if item.Upstream.TLS {
			cluster["transport_socket"] = map[string]any{"name": "envoy.transport_sockets.tls", "typed_config": map[string]any{"@type": "type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.UpstreamTlsContext", "sni": item.Upstream.Host, "common_tls_context": map[string]any{"validation_context": map[string]any{"trusted_ca": map[string]any{"filename": "/etc/ssl/certs/ca-certificates.crt"}, "match_typed_subject_alt_names": []any{map[string]any{"san_type": "DNS", "matcher": map[string]any{"exact": item.Upstream.Host}}}}}}}
			if net.ParseIP(item.Upstream.Host) != nil {
				tls := cluster["transport_socket"].(map[string]any)["typed_config"].(map[string]any)
				delete(tls, "sni")
				tls["common_tls_context"].(map[string]any)["validation_context"].(map[string]any)["match_typed_subject_alt_names"].([]any)[0].(map[string]any)["san_type"] = "IP_ADDRESS"
			}
		}
		clusters[item.UpstreamCluster] = cluster
	}
	hcm["route_config"].(map[string]any)["virtual_hosts"].([]any)[0].(map[string]any)["routes"] = routes
	names := make([]string, 0, len(clusters))
	for name := range clusters {
		names = append(names, name)
	}
	slices.Sort(names)
	ordered := make([]any, 0, len(names))
	for _, name := range names {
		ordered = append(ordered, clusters[name])
	}
	resources["clusters"] = ordered
	specDigest := sha256.Sum256(plan.SidecarConfig)
	plugin, _ := json.Marshal(map[string]any{"spec_path": specPath, "spec_sha256": hex.EncodeToString(specDigest[:]), "direction": "outbound", "activation_file": activationPath, "activation_epoch": opts.Epoch, "activation_generation": plan.Generation})
	for _, filter := range hcm["http_filters"].([]any) {
		entry := filter.(map[string]any)
		if entry["name"] == "envoy.filters.http.golang" {
			entry["typed_config"].(map[string]any)["plugin_config"].(map[string]any)["value"] = string(plugin)
		}
	}
	raw, _ := json.MarshalIndent(bootstrap, "", "  ")
	return raw
}

func envoyDuration(value time.Duration) string {
	return strconv.FormatFloat(value.Seconds(), 'f', -1, 64) + "s"
}
