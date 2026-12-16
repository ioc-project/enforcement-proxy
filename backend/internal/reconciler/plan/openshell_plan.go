// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package plan

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	openshellmiddleware "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
)

const OpenShellClient = "openshell-client"

const OpenShellIngressHost = "ioc-ingress.invalid"

const openShellCompilerRevision = "openshell-docker-v13"

// Gateway installation policy is protected input, not discovered CFN identity.
// The gateway must use the same Docker engine and register Middleware with JWT
// authentication, exact bindings, and a TLS endpoint for this installation.
type OpenShellOptions struct {
	Gateway         string    `json:"gateway"`
	Endpoint        string    `json:"endpoint"`
	GatewayID       string    `json:"gateway_id"`
	Audience        string    `json:"audience"`
	Middleware      string    `json:"middleware"`
	ConfigDirectory string    `json:"config_directory"`
	PublicKeyFile   string    `json:"public_key_file"`
	TLSDirectory    string    `json:"tls_directory"`
	TrustDigest     string    `json:"trust_digest,omitempty"`
	ExpiresAt       time.Time `json:"expires_at,omitempty"`
}

func (o OpenShellOptions) Validate() error {
	u, err := url.Parse(o.Endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || !contract.Component(o.Gateway) || !declaration.ValidIdentity(o.GatewayID) || !declaration.ValidIdentity(o.Audience) || !contract.Component(o.Middleware) || !contract.DeploymentPath(o.ConfigDirectory) || !contract.DeploymentPath(o.PublicKeyFile) || !contract.DeploymentPath(o.TLSDirectory) {
		return errors.New("OpenShell requires an authenticated HTTPS gateway, exact registration and absolute CLI/public-key trust paths")
	}
	if len(o.GatewayID) > 256 || len(o.Audience) > 256 || strings.ContainsFunc(o.GatewayID+o.Audience, unicode.IsSpace) {
		return errors.New("OpenShell gateway identity and audience must be bounded unspaced identifiers")
	}
	return nil
}

type OpenShellPlan struct {
	Options         OpenShellOptions
	Epoch           string
	MASID           string
	Sandboxes       map[string]OpenShellWorkload
	Tunnels         map[string]OpenShellTunnel
	ClientImage     string
	MiddlewareImage string
}

type OpenShellWorkload struct {
	WorkloadRef  string
	Service      string
	Name         string
	Image        string
	AgentID      string
	Argv         []string
	Healthcheck  []string // Resolved CMD argv, including the image shell for CMD-SHELL probes.
	Dependencies []string
	Routes       []openshellmiddleware.Route
	Environment  map[string]string // Canonical identity and supported connection overrides only.
	Telemetry    []openshellmiddleware.Route
}

type OpenShellTunnel struct {
	Service               string
	TargetPort, LocalPort int
	Published             []json.RawMessage
}

func BuildOpenShellPlan(ids declaration.IdentityConfig, model ComposeModel, opts EnvoyOptions, policy OpenShellOptions) (HTTPPlan, error) {
	if err := ids.Validate(); err != nil {
		return HTTPPlan{}, err
	}
	if ids.HasSharedAgents() {
		return HTTPPlan{}, errors.New("OpenShell requires one identity per workload")
	}
	if err := policy.Validate(); err != nil {
		return HTTPPlan{}, err
	}
	if model.Name == "" || opts.Epoch == "" || !contract.Component(opts.Installation) || !contract.DeploymentPath(opts.OutputDirectory) {
		return HTTPPlan{}, errors.New("complete OpenShell Docker installation required")
	}
	if _, ok := model.Services[opts.GatewayService]; !ok {
		return HTTPPlan{}, errors.New("OpenShell middleware recipe absent")
	}
	if _, ok := model.Services[OpenShellClient]; !ok {
		return HTTPPlan{}, errors.New("packaged OpenShell CLI recipe absent")
	}
	p := HTTPPlan{Workloads: map[string]WorkloadOverride{}, OpenShell: &OpenShellPlan{Options: policy, Epoch: opts.Epoch, MASID: ids.MASID, Sandboxes: map[string]OpenShellWorkload{}, Tunnels: map[string]OpenShellTunnel{}}}
	p.OpenShell.ClientImage, p.OpenShell.MiddlewareImage = model.Services[OpenShellClient].ImageID, model.Services[opts.GatewayService].ImageID
	if !contract.ImageID(p.OpenShell.ClientImage) || !contract.ImageID(p.OpenShell.MiddlewareImage) {
		return HTTPPlan{}, errors.New("OpenShell components require inspected immutable images")
	}
	byService := map[string]declaration.WorkloadIdentity{}
	for _, id := range ids.Workloads {
		platform, owner, err := declaration.ParseWorkloadRef(id.Reference)
		if err != nil || platform != "docker" || owner != model.Name {
			return HTTPPlan{}, errors.New("OpenShell identity outside exact Compose scope")
		}
		name := strings.SplitN(id.Reference, "/service:", 2)[1]
		if name == opts.GatewayService || name == OpenShellClient {
			return HTTPPlan{}, errors.New("application conflicts with OpenShell component")
		}
		s, ok := model.Services[name]
		if !ok {
			return HTTPPlan{}, errors.New("OpenShell application absent")
		}
		if len(s.Unsupported) > 0 || len(s.Volumes) > 0 || s.NetworkMode != "" || s.ContainerName != "" || len(s.Tmpfs) > 0 {
			return HTTPPlan{}, fmt.Errorf("OpenShell application %s has unsupported Compose runtime settings", name)
		}
		replicas, err := openShellReplicas(s)
		if err != nil {
			return HTTPPlan{}, err
		}
		if id.Kind == declaration.MCPResource && replicas != 1 {
			return HTTPPlan{}, fmt.Errorf("OpenShell MCP service %s requires exactly one replica: ingress tunnels do not provide session affinity", name)
		}
		if s.Platform != "" && s.Platform != s.ImagePlatform {
			return HTTPPlan{}, errors.New("OpenShell requested platform differs from inspected Linux image")
		}
		for _, network := range s.Networks {
			if network.IPv4Address != "" || network.IPv6Address != "" || len(network.Aliases) != 0 {
				return HTTPPlan{}, errors.New("OpenShell does not support custom application network attachments")
			}
		}
		for _, value := range s.Environment {
			if len(value) > 8192 || strings.ContainsAny(value, "\x00\r\n") {
				return HTTPPlan{}, errors.New("OpenShell environment value exceeds CLI limits")
			}
		}
		argv := append(slices.Clone(s.Entrypoint), s.Command...)
		if !contract.ImageID(s.ImageID) || len(argv) == 0 || argv[0] == "" || s.Healthcheck == nil || s.Healthcheck.Disable || len(s.Healthcheck.Test) < 2 || s.Healthcheck.Test[0] != "CMD" {
			return HTTPPlan{}, errors.New("OpenShell requires an inspected Linux image, executable command and resolved readiness probe")
		}
		idValue := id.AgentID
		if id.Kind == declaration.MCPResource {
			idValue = id.MCPServerID
		}
		env := map[string]string{"MAS_ID": ids.MASID, "WORKSPACE": "default", "AGENT_ID": "", "MCP_SERVER_ID": ""}
		if id.Kind == declaration.AgentResource {
			env["AGENT_ID"] = id.AgentID
		} else {
			env["MCP_SERVER_ID"] = id.MCPServerID
		}
		p.OpenShell.Sandboxes[name] = OpenShellWorkload{WorkloadRef: id.Reference, Service: name, Image: s.ImageID, AgentID: idValue, Argv: argv, Healthcheck: slices.Clone(s.Healthcheck.Test), Environment: env}
		p.Workloads[name] = WorkloadOverride{Environment: env}
		byService[name] = id
	}
	for name := range byService {
		w := p.OpenShell.Sandboxes[name]
		for dependency, setting := range model.Services[name].DependsOn {
			if _, ok := byService[dependency]; !ok {
				return HTTPPlan{}, errors.New("OpenShell application has an unsupported non-sandbox dependency")
			}
			if setting.Condition != "service_healthy" || setting.Restart || (setting.Required != nil && !*setting.Required) {
				return HTTPPlan{}, errors.New("OpenShell supports required service_healthy dependencies only")
			}
			w.Dependencies = append(w.Dependencies, dependency)
		}
		slices.Sort(w.Dependencies)
		p.OpenShell.Sandboxes[name] = w
	}
	external := map[string]string{}
	for _, id := range ids.ExternalDestinations {
		external[id.Setting] = id.AgentID
	}
	// Allocate deterministic tunnel slots, independent of map traversal order.
	targets := map[string]HTTPUpstream{}
	local := func(raw string, kind declaration.ResourceKind) (HTTPUpstream, string, error) {
		u, err := parseHTTPAddress(raw)
		if err != nil {
			return u, "", err
		}
		id, ok := byService[u.Host]
		if !ok || id.Kind != kind || u.TLS {
			return u, "", errors.New("OpenShell local route needs an exact declared HTTP sandbox destination")
		}
		key := net.JoinHostPort(u.Host, strconv.Itoa(u.Port))
		targets[key] = u
		if kind == declaration.MCPResource {
			return u, id.MCPServerID, nil
		}
		return u, id.AgentID, nil
	}
	connections := map[string]map[string]string{}
	for _, name := range contract.SortedNames(byService) {
		s := model.Services[name]
		for _, raw := range s.Ports {
			var port struct {
				Target    int    `json:"target"`
				Published string `json:"published"`
				HostIP    string `json:"host_ip"`
				Protocol  string `json:"protocol"`
				Mode      string `json:"mode"`
			}
			if contract.StrictJSON(raw, &port) != nil || port.Target < 1 || port.Target > 65535 || port.Protocol != "tcp" || (port.HostIP != "127.0.0.1" && port.HostIP != "0.0.0.0") || port.Mode != "ingress" {
				return HTTPPlan{}, errors.New("OpenShell ingress requires exact IPv4 TCP Compose port publication")
			}
			if n, err := strconv.Atoi(port.Published); err != nil || n < 1 || n > 65535 {
				return HTTPPlan{}, errors.New("OpenShell ingress requires a fixed published port")
			}
			key := net.JoinHostPort(name, strconv.Itoa(port.Target))
			targets[key] = HTTPUpstream{Host: name, Port: port.Target}
		}
		if raw := s.Environment["A2A_HTTP_URLS"]; raw != "" {
			var urls map[string]string
			if contract.UniqueJSONKeys([]byte(raw)) != nil || json.Unmarshal([]byte(raw), &urls) != nil || urls == nil {
				return HTTPPlan{}, errors.New("A2A_HTTP_URLS must be an unambiguous URL map")
			}
			connections[name] = urls
			for _, raw := range urls {
				if _, _, err := local(raw, declaration.AgentResource); err != nil {
					return HTTPPlan{}, err
				}
			}
		}
		if raw := s.Environment["MCP_SERVER_URL"]; raw != "" {
			if _, _, err := local(raw, declaration.MCPResource); err != nil {
				return HTTPPlan{}, err
			}
		}
		if raw := s.Environment["MCP_CONTROL_URL"]; raw != "" && raw != s.Environment["MCP_SERVER_URL"] {
			return HTTPPlan{}, errors.New("OpenShell requires MCP control and calls on the same inspected endpoint")
		}
	}
	for i, key := range contract.SortedNames(targets) {
		u := targets[key]
		t := OpenShellTunnel{Service: u.Host, TargetPort: u.Port, LocalPort: 20000 + i}
		for _, raw := range model.Services[u.Host].Ports {
			var port map[string]any
			_ = json.Unmarshal(raw, &port)
			if port["target"] == float64(u.Port) {
				port["target"] = t.LocalPort
				raw, _ = json.Marshal(port)
				t.Published = append(t.Published, raw)
			}
		}
		p.OpenShell.Tunnels[key] = t
	}
	rewrite := func(u HTTPUpstream) (HTTPUpstream, string) {
		tunnel := p.OpenShell.Tunnels[net.JoinHostPort(u.Host, strconv.Itoa(u.Port))]
		u.Host, u.Port, u.Authority = OpenShellIngressHost, tunnel.LocalPort, net.JoinHostPort(OpenShellIngressHost, strconv.Itoa(tunnel.LocalPort))
		return u, "http://" + u.Authority + u.Path
	}
	for _, name := range contract.SortedNames(byService) {
		w := p.OpenShell.Sandboxes[name]
		add := func(u HTTPUpstream, dest, protocol, item, activity string, methods []string, control bool) {
			scheme := "http"
			if u.TLS {
				scheme = "https"
			}
			path := u.Path
			if path == "" {
				path = "/"
			}
			w.Routes = append(w.Routes, openshellmiddleware.Route{Scheme: scheme, Host: strings.ToLower(u.Host), Port: uint32(u.Port), Method: "POST", Path: path, DestinationAgentID: dest, Protocol: protocol, ItemKind: item, ActivityContext: activity, JSONRPCMethods: methods, Control: control})
		}
		urls := map[string]string{}
		seenA2A := map[HTTPUpstream]bool{}
		for _, alias := range contract.SortedNames(connections[name]) {
			u, dest, _ := local(connections[name][alias], declaration.AgentResource)
			u, urls[alias] = rewrite(u)
			if seenA2A[u] {
				continue
			}
			seenA2A[u] = true
			for _, method := range []string{"message:send", "message:stream"} {
				route := u
				route.Path += "/" + method
				add(route, dest, "a2a", "l9_message", "a2a_observe", nil, false)
			}
		}
		if len(urls) > 0 {
			raw, _ := json.Marshal(urls)
			w.Environment["A2A_HTTP_URLS"] = string(raw)
		}
		settings := model.Services[name].Environment
		if raw := settings["MCP_SERVER_URL"]; raw != "" {
			u, dest, _ := local(raw, declaration.MCPResource)
			var endpoint string
			u, endpoint = rewrite(u)
			w.Environment["MCP_SERVER_URL"], w.Environment["MCP_CONTROL_URL"] = endpoint, endpoint
			add(u, dest, "mcp", "tool_call", "mcp_observe", []string{"tools/call"}, false)
			add(u, dest, "mcp", "tool_call", "mcp_observe", []string{"server/discover", "initialize", "notifications/initialized", "tools/list", "ping"}, true)
			for _, method := range []string{"GET", "DELETE"} {
				add(u, dest, "mcp", "tool_call", "mcp_observe", nil, true)
				w.Routes[len(w.Routes)-1].Method = method
			}
		}
		for _, setting := range []string{"AI_GATEWAY_BASE_URL", "OPENAI_BASE_URL"} {
			if raw := settings[setting]; raw != "" {
				if external[setting] == "" {
					return HTTPPlan{}, errors.New("OpenShell LLM connection lacks explicit canonical provider identity")
				}
				u, err := parseHTTPAddress(raw)
				if err != nil {
					return HTTPPlan{}, err
				}
				u.Path += "/chat/completions"
				add(u, external[setting], "llm", "l9_message", "http", nil, false)
			}
		}
		for _, setting := range []string{"OTLP_HTTP_ENDPOINT", "OTEL_EXPORTER_OTLP_ENDPOINT"} {
			if raw := settings[setting]; raw != "" {
				u, err := parseHTTPAddress(raw)
				if err != nil {
					return HTTPPlan{}, err
				}
				scheme := "http"
				if u.TLS {
					scheme = "https"
				}
				for _, route := range w.Routes {
					if strings.EqualFold(route.Host, u.Host) {
						return HTTPPlan{}, errors.New("OpenShell telemetry must use a distinct non-business host")
					}
				}
				for _, signal := range []string{"traces", "logs", "metrics"} {
					w.Telemetry = append(w.Telemetry, openshellmiddleware.Route{Scheme: scheme, Host: u.Host, Port: uint32(u.Port), Method: "POST", Path: u.Path + "/v1/" + signal})
				}
			}
		}
		p.OpenShell.Sandboxes[name] = w
	}
	physical := map[string]OpenShellWorkload{}
	for _, service := range contract.SortedNames(p.OpenShell.Sandboxes) {
		count, _ := openShellReplicas(model.Services[service])
		for slot := 0; slot < count; slot++ {
			physical[service+"-"+strconv.Itoa(slot)] = p.OpenShell.Sandboxes[service]
		}
	}
	p.OpenShell.Sandboxes = physical
	if _, err := OpenShellStartupGroups(physical); err != nil {
		return HTTPPlan{}, err
	}
	if len(physical) > 128 || len(p.OpenShell.Tunnels) > 256 {
		return HTTPPlan{}, errors.New("OpenShell physical sandbox or tunnel capacity exceeded")
	}
	forwardCount := 0
	for _, tunnel := range p.OpenShell.Tunnels {
		for _, w := range physical {
			if w.Service == tunnel.Service {
				forwardCount++
			}
		}
	}
	if forwardCount > 512 {
		return HTTPPlan{}, errors.New("OpenShell service forward capacity exceeded")
	}
	revision, _ := ids.Revision()
	raw, _ := json.Marshal(struct {
		Revision, Compiler string
		Plan               *OpenShellPlan
	}{revision, openShellCompilerRevision, p.OpenShell})
	// Epoch distinguishes physical generations but must not force stable-input rollouts.
	var stable map[string]any
	_ = json.Unmarshal(raw, &stable)
	stable["Plan"].(map[string]any)["Epoch"] = ""
	input, _ := json.Marshal(stable)
	p.InputFingerprint = contract.ShortHash(string(input))
	p.Generation = contract.ShortHash(string(raw))
	for name, w := range p.OpenShell.Sandboxes {
		// Pinned v0.1.6 routable sandbox names are DNS labels of at most 19 bytes.
		w.Name = "ioc-" + contract.ShortHash(opts.Installation + "|" + p.Generation + "|" + name)[:15]
		p.OpenShell.Sandboxes[name] = w
	}
	applied := filepath.Join(opts.OutputDirectory, "openshell", p.Generation)
	ports := []json.RawMessage{}
	for _, key := range contract.SortedNames(p.OpenShell.Tunnels) {
		ports = append(ports, p.OpenShell.Tunnels[key].Published...)
	}
	clientRecipe := OpenShellClientRecipe(p.OpenShell.ClientImage, opts.OutputDirectory, policy.ConfigDirectory, ports)
	clientBase := model.Services[OpenShellClient]
	// Compose appends these sequences before schema validation. Keep invariant
	// controls supplied by the base recipe once; recovery uses the full recipe.
	for key, values := range map[string][]string{"security_opt": clientBase.SecurityOpt, "cap_drop": clientBase.CapDrop, "tmpfs": clientBase.Tmpfs} {
		if len(values) == 0 {
			continue
		}
		if !slices.Equal(values, clientRecipe[key].([]string)) {
			return HTTPPlan{}, errors.New("OpenShell client base security settings differ from required policy")
		}
		delete(clientRecipe, key)
	}
	overrides := map[string]any{
		OpenShellClient:     clientRecipe,
		opts.GatewayService: map[string]any{"image": p.OpenShell.MiddlewareImage, "user": openShellClientUser(), "volumes": []VolumeMount{{"bind", applied, "/run/openshell", true}, {"bind", filepath.Join(opts.OutputDirectory, "control"), "/etc/ioc/control", true}, {"bind", policy.PublicKeyFile, "/run/openshell-trust/gateway-public.pem", true}}},
	}
	p.ComposeOverride, _ = json.MarshalIndent(map[string]any{"services": overrides}, "", "  ")
	return p, nil
}

func OpenShellStartupGroups(workloads map[string]OpenShellWorkload) ([][]string, error) {
	remaining := map[string]OpenShellWorkload{}
	services := map[string]bool{}
	for key, w := range workloads {
		remaining[key], services[w.Service] = w, true
	}
	for _, w := range workloads {
		for _, dependency := range w.Dependencies {
			if !services[dependency] {
				return nil, errors.New("OpenShell startup dependency is absent")
			}
		}
	}
	var groups [][]string
	for len(remaining) > 0 {
		pending := map[string]bool{}
		for _, w := range remaining {
			pending[w.Service] = true
		}
		var group []string
		for _, key := range contract.SortedNames(remaining) {
			if !slices.ContainsFunc(remaining[key].Dependencies, func(service string) bool { return pending[service] }) {
				group = append(group, key)
			}
		}
		if len(group) == 0 {
			return nil, errors.New("OpenShell startup dependencies contain a cycle")
		}
		groups = append(groups, group)
		for _, key := range group {
			delete(remaining, key)
		}
	}
	return groups, nil
}

func openShellReplicas(s ComposeService) (int, error) {
	n := 1
	if s.Scale != nil {
		n = *s.Scale
	}
	if s.Deploy.Replicas != nil {
		if s.Scale != nil && *s.Scale != *s.Deploy.Replicas {
			return 0, errors.New("conflicting OpenShell replica counts")
		}
		n = *s.Deploy.Replicas
	}
	if n < 1 || n > 64 {
		return 0, errors.New("OpenShell supports 1..64 physical replicas per logical service; use identity removal for retirement")
	}
	return n, nil
}

// All network grants are HTTP inspected. Business grants traverse the required
// JWT-authenticated middleware; distinct telemetry grants have exact native rules.
// Binary ancestry is not a logical identity source.
func OpenShellPolicy(routes, telemetry []openshellmiddleware.Route, middleware string) map[string]any {
	policies := map[string]any{}
	for _, r := range append(slices.Clone(routes), telemetry...) {
		key := contract.ShortHash(r.Scheme + "|" + r.Host + "|" + strconv.Itoa(int(r.Port)) + "|" + r.Method + "|" + r.Path)
		policies[key] = map[string]any{"name": key, "endpoints": []any{map[string]any{"host": r.Host, "port": r.Port, "protocol": "rest", "enforcement": "enforce", "rules": []any{map[string]any{"allow": map[string]any{"method": r.Method, "path": r.Path}}}}}, "binaries": []any{map[string]any{"path": "/**"}}}
	}
	hosts := map[string]bool{}
	for _, r := range routes {
		hosts[r.Host] = true
	}
	include := contract.SortedNames(hosts)
	if len(include) == 0 {
		include = []string{"ioc-denied.invalid"}
	}
	return map[string]any{"version": 1, "filesystem_policy": map[string]any{"include_workdir": true, "read_only": []string{"/"}, "read_write": []string{"/tmp"}}, "landlock": map[string]any{"compatibility": "hard_requirement"}, "network_policies": policies, "network_middlewares": map[string]any{"ioc": map[string]any{"name": "ioc", "middleware": middleware, "order": 10, "on_error": "fail_closed", "config": map[string]any{}, "endpoints": map[string]any{"include": include}}}}
}

// The same minimal administrative recipe is used for provisioning and recovery.
// Recovery omits ingress ports and never starts application services or tunnels.
func OpenShellClientRecipe(image, directory, config string, ports []json.RawMessage) map[string]any {
	return map[string]any{
		"image": image, "user": openShellClientUser(), "ports": ports,
		"entrypoint": []string{"python3", "/usr/local/libexec/ioc-openshell-tunnels.py", "--client"},
		"command":    []string{}, "network_mode": "bridge", "extra_hosts": []string{"host.docker.internal:host-gateway"},
		"read_only": true, "cap_drop": []string{"ALL"}, "security_opt": []string{"no-new-privileges:true"},
		"tmpfs":       []string{"/tmp:rw,noexec,nosuid,size=32m,mode=1777"},
		"environment": map[string]string{"XDG_CONFIG_HOME": "/tmp/openshell-cli", "HOME": "/tmp"},
		"volumes":     []VolumeMount{{"bind", directory, directory, true}, {"bind", config, "/run/openshell-cli", true}},
	}
}

func openShellClientUser() string { return strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid()) }

// Compose config escapes literal dollars for another Compose invocation. Decode
// only its values here, before image defaults are merged for native execution.
func OpenShellComposeValues(service ComposeService) ComposeService {
	decode := func(values []string) []string {
		values = slices.Clone(values)
		for i, value := range values {
			values[i] = strings.ReplaceAll(value, "$$", "$")
		}
		return values
	}
	service.Entrypoint = decode(service.Entrypoint)
	service.Command = decode(service.Command)
	if service.Healthcheck != nil {
		probe := *service.Healthcheck
		probe.Test = decode(probe.Test)
		service.Healthcheck = &probe
	}
	service.Environment = maps.Clone(service.Environment)
	for key, value := range service.Environment {
		service.Environment[key] = strings.ReplaceAll(value, "$$", "$")
	}
	return service
}
