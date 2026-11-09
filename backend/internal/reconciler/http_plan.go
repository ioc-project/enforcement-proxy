// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/envoy"
)

// ComposeModel is read from Compose's normalized model. Only supported connection
// settings are consumed; unrelated environments must never enter plan artifacts.
type ComposeModel struct {
	Name     string                    `json:"name"`
	Services map[string]ComposeService `json:"services"`
}
type ComposeHealthcheck struct {
	Test    []string `json:"test,omitempty"`
	Disable bool     `json:"disable,omitempty"`
}

type ComposeService struct {
	SecurityOpt           []string                     `json:"security_opt,omitempty"`
	CapDrop               []string                     `json:"cap_drop,omitempty"`
	Unsupported           []string                     `json:"-"`
	JournalOnlyDependency string                       `json:"-"` // Gateway endpoint role, projected without credentials.
	Tmpfs                 []string                     `json:"tmpfs,omitempty"`
	Healthcheck           *ComposeHealthcheck          `json:"healthcheck,omitempty"`
	Image                 string                       `json:"image"`
	ImageID               string                       `json:"-"`
	ImagePlatform         string                       `json:"-"`
	Platform              string                       `json:"platform,omitempty"`
	Entrypoint            []string                     `json:"entrypoint"`
	Command               []string                     `json:"command"`
	Scale                 *int                         `json:"scale,omitempty"`
	Deploy                ComposeDeploy                `json:"deploy,omitempty"`
	Networks              map[string]ComposeNetwork    `json:"networks,omitempty"`
	DependsOn             map[string]ComposeDependency `json:"depends_on,omitempty"`
	ContainerName         string                       `json:"container_name,omitempty"`
	Ports                 []json.RawMessage            `json:"ports,omitempty"`
	Environment           map[string]string            `json:"environment"`
	NetworkMode           string                       `json:"network_mode"`
	Volumes               []VolumeMount                `json:"volumes,omitempty"`
}
type ComposeDeploy struct {
	Replicas *int `json:"replicas,omitempty"`
}
type ComposeNetwork struct {
	IPv4Address string   `json:"ipv4_address,omitempty"`
	IPv6Address string   `json:"ipv6_address,omitempty"`
	Aliases     []string `json:"aliases,omitempty"`
}
type ComposeDependency struct {
	Condition string `json:"condition,omitempty"`
	Required  *bool  `json:"required,omitempty"`
	Restart   bool   `json:"restart,omitempty"`
}
type EnvoyOptions struct {
	ReplicaSources  map[string]string
	Installation    string
	Epoch           string
	GatewayService  string
	GatewayHost     string
	ListenerPort    int
	OutputDirectory string
}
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
type VolumeMount struct {
	Type     string `json:"type"`
	Source   string `json:"source"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"read_only"`
}
type WorkloadOverride struct {
	Environment map[string]string `json:"environment,omitempty"`
	Volumes     []VolumeMount     `json:"volumes,omitempty"`
}
type HTTPPlan struct {
	OpenShell        *OpenShellPlan
	Replicas         *ReplicaExpansion
	SHADi            *SHADiPlan
	InputFingerprint string
	Generation       string
	Routes           []HTTPRoute
	Workloads        map[string]WorkloadOverride
	SourceSANs       map[string]string
	EnvoyConfig      []byte
	SidecarConfig    []byte
	ComposeOverride  []byte
}

func shortHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:16])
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
func BuildHTTPPlan(ids IdentityConfig, model ComposeModel, opts EnvoyOptions) (HTTPPlan, error) {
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
	byService := map[string]WorkloadIdentity{}
	for _, identity := range ids.Workloads {
		platform, project, err := parseWorkloadRef(identity.Reference)
		if err != nil || platform != "docker" || project != model.Name {
			return HTTPPlan{}, errors.New("identity reference is outside the Compose project")
		}
		service := strings.SplitN(identity.Reference, "/service:", 2)[1]
		if _, exists := model.Services[service]; !exists {
			return HTTPPlan{}, errors.New("declared workload is absent from Compose model")
		}
		byService[service] = identity
	}
	sources := make(map[string]WorkloadIdentity, len(byService))
	for service, identity := range byService {
		sources[service] = identity
	}
	for clone, original := range opts.ReplicaSources {
		identity, ok := byService[original]
		if !ok || !runtimeServiceName(clone) || clone == opts.GatewayService {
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
		if identity.Kind == MCPResource {
			environment["MCP_SERVER_ID"] = identity.MCPServerID
			plan.Workloads[service] = WorkloadOverride{Environment: environment}
			continue
		}
		environment["AGENT_ID"] = identity.AgentID
		physicalReference := identity.Reference
		if opts.ReplicaSources[service] != "" {
			physicalReference += "|instance:" + service
		}
		sourceKey := shortHash(physicalReference)
		san := "spiffe://ioc.local/" + shortHash(opts.Installation) + "/" + sourceKey
		plan.SourceSANs[service] = san
		prefix := "/ioc/" + sourceKey
		appendRoute := func(path string, upstream HTTPUpstream, destination, protocol, item, activity string, methods []string) {
			cluster := "upstream-" + shortHash(fmt.Sprintf("%s|%d|%t|%s", upstream.Host, upstream.Port, upstream.TLS, upstream.Authority))
			plan.Routes = append(plan.Routes, HTTPRoute{Route: envoy.Route{Path: path, MASID: ids.MASID, SourceAgentID: identity.AgentID, DestinationAgentID: destination, SourceURISAN: san, UpstreamCluster: cluster, Protocol: protocol, ItemKind: item, ActivityContext: activity, OperatingModel: "white-box", JSONRPCMethods: methods}, Upstream: upstream})
		}
		resolveLocal := func(raw string, kind ResourceKind) (HTTPUpstream, string, error) {
			upstream, err := parseHTTPAddress(raw)
			if err != nil {
				return HTTPUpstream{}, "", err
			}
			target, ok := byService[upstream.Host]
			if !ok || target.Kind != kind {
				return HTTPUpstream{}, "", errors.New("connection target has no explicit compatible workload identity")
			}
			if kind == MCPResource {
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
			return upstream, target.AgentID, nil
		}
		if raw := settings["A2A_HTTP_URLS"]; raw != "" {
			var connections map[string]string
			if err := json.Unmarshal([]byte(raw), &connections); err != nil || connections == nil {
				return HTTPPlan{}, errors.New("A2A_HTTP_URLS must be a map of connection names to URLs")
			}
			aliases := make([]string, 0, len(connections))
			for alias := range connections {
				aliases = append(aliases, alias)
			}
			slices.Sort(aliases)
			overrides := map[string]string{}
			for _, alias := range aliases {
				upstream, destination, err := resolveLocal(connections[alias], AgentResource)
				if err != nil {
					return HTTPPlan{}, err
				}
				base := prefix + "/a2a/" + shortHash(alias)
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
			upstream, destination, err := resolveLocal(raw, MCPResource)
			if err != nil {
				return HTTPPlan{}, err
			}
			for _, entry := range []struct{ setting, path string }{{"MCP_SERVER_URL", "call"}, {"MCP_CONTROL_URL", "control"}} {
				path := prefix + "/mcp/" + entry.path
				appendRoute(path, upstream, destination, "mcp", "tool_call", "mcp_observe", []string{"tools/call"})
				environment[entry.setting] = proxyBase + path
			}
		}
		for _, setting := range []string{"AI_GATEWAY_BASE_URL", "OPENAI_BASE_URL"} {
			if raw := settings[setting]; raw != "" {
				id := external[setting]
				if id == "" {
					return HTTPPlan{}, errors.New("external provider has no explicit canonical destination ID")
				}
				upstream, err := parseHTTPAddress(raw)
				if err != nil {
					return HTTPPlan{}, err
				}
				upstream.Path += "/chat/completions"
				base := prefix + "/llm/" + strings.ToLower(setting)
				appendRoute(base+"/chat/completions", upstream, id, "llm", "l9_message", "http", nil)
				environment[setting] = proxyBase + base
			}
		}
		environment["HTTP_CA_FILE"] = "/credentials/ca.crt"
		environment["HTTP_CERT_FILE"] = "/credentials/client.crt"
		environment["HTTP_KEY_FILE"] = "/credentials/client.key"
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
		Workloads                    map[string]WorkloadOverride
	}{opts.Epoch, opts.Installation, opts.GatewayHost, opts.ListenerPort, plan.Routes, plan.Workloads})
	plan.Generation = shortHash(string(canonical))
	input, _ := json.Marshal(struct {
		Installation, Gateway string
		Port                  int
		Routes                []HTTPRoute
		Workloads             map[string]WorkloadOverride
	}{opts.Installation, opts.GatewayHost, opts.ListenerPort, plan.Routes, plan.Workloads})
	plan.InputFingerprint = shortHash(string(input))
	// Fence credentials from a previous physical/identity generation. This
	// physical fence is deliberately outside the logical input fingerprint.
	for service, san := range plan.SourceSANs {
		plan.SourceSANs[service] = san + "/" + shortHash(opts.Epoch)
	}
	for i := range plan.Routes {
		plan.Routes[i].SourceURISAN += "/" + shortHash(opts.Epoch)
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
	if err := (envoy.RouteTable{Direction: "outbound", Routes: routes}).Validate(); err != nil {
		return HTTPPlan{}, err
	}
	plan.SidecarConfig, _ = json.MarshalIndent(map[string]any{"mediation": map[string]any{"outbound": map[string]any{"routes": routes}}}, "", "  ")
	plan.EnvoyConfig = renderEnvoy(plan, opts)
	return plan, nil
}
