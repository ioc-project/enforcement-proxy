// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package plan

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	shadiverifier "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi"
	providerconfig "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/provider/configuration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/telemetry"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
)

type SHADiOptions struct {
	ReplicaSources                       map[string]string
	ReplicaHosts                         map[string]string
	Installation, Epoch, OutputDirectory string
	VerifierService, VerifierHost        string
	ListenerPort                         int
	// WorkloadServices provides the already qualified local owner association on
	// non-Compose platforms. It never selects CFN names or resolves canonical IDs.
	WorkloadServices map[string]string
	IdentityBinary   string
	QualifiedIPC     bool
}
type SHADiHost struct {
	LogicalService string             `json:"logical_service,omitempty"`
	ListenPort     int                `json:"listen_port"`
	Service        string             `json:"service"`
	Workload       string             `json:"workload"`
	Role           string             `json:"role"`
	Endpoint       string             `json:"endpoint"`
	Executor       string             `json:"executor,omitempty"`
	Identity       shadiverifier.Host `json:"identity"`
}
type SHADiPlan struct {
	Hosts         map[string]SHADiHost             `json:"hosts"`
	Routes        []shadiverifier.Route            `json:"routes"`
	Verifier      WorkloadOverride                 `json:"verifier"`
	Providers     map[string]providerconfig.Config `json:"providers,omitempty"`
	ProviderHosts map[string]string                `json:"provider_hosts,omitempty"`
	PublicIngress map[string]bool                  `json:"public_ingress,omitempty"`
	Telemetry     map[string]bool                  `json:"telemetry,omitempty"`
	Coverage      []string                         `json:"coverage"`
}

// BuildSHADiPlan consumes supported application connections and the actual
// trusted-host/IPC integration in the scoped deployment. Host aliases identify
// local transports only; every registry member ID comes from ids.
func BuildSHADiPlan(ids declaration.IdentityConfig, model ComposeModel, opts SHADiOptions) (HTTPPlan, error) {
	fail := func(reason string) (HTTPPlan, error) { return HTTPPlan{}, errors.New(reason) }
	if err := ids.Validate(); err != nil {
		return HTTPPlan{}, err
	}
	if !contract.Component(opts.Installation) || opts.Epoch == "" || !filepath.IsAbs(opts.OutputDirectory) || !contract.Host(opts.VerifierHost) || !contract.ServiceName(opts.VerifierService) || opts.ListenerPort < 1 || opts.ListenerPort > 65535 {
		return fail("complete SHADi installation configuration required")
	}
	if _, ok := model.Services[opts.VerifierService]; !ok {
		return fail("SHADi verifier service is absent")
	}
	p := HTTPPlan{Workloads: map[string]WorkloadOverride{}, SourceSANs: map[string]string{}, SHADi: &SHADiPlan{Hosts: map[string]SHADiHost{}, Coverage: []string{"A2A trusted sender hosts", "MCP tools/call explicit application tool set", "LLM/provider connections remain direct"}}}
	byService := map[string]declaration.WorkloadIdentity{}
	for _, id := range ids.Workloads {
		service := opts.WorkloadServices[id.Reference]
		if service == "" {
			platform, project, err := declaration.ParseWorkloadRef(id.Reference)
			if err != nil || platform != "docker" || project != model.Name {
				return fail("SHADi identity reference is outside adopted scope")
			}
			service = strings.SplitN(id.Reference, "/service:", 2)[1]
		}
		if _, ok := model.Services[service]; !ok {
			return fail("SHADi workload is absent")
		}
		if _, ok := byService[service]; ok {
			return fail("multiple identities select the same SHADi workload")
		}
		byService[service] = id
	}
	logicalByService := map[string]declaration.WorkloadIdentity{}
	for service, identity := range byService {
		logicalByService[service] = identity
	}
	for _, clone := range contract.SortedNames(opts.ReplicaSources) {
		original := opts.ReplicaSources[clone]
		identity, ok := logicalByService[original]
		if !ok || !contract.ServiceName(clone) || clone == opts.VerifierService {
			return fail("replica source is outside canonical SHADi declarations")
		}
		if _, ok := model.Services[clone]; !ok {
			return fail("physical SHADi replica is absent")
		}
		byService[clone] = identity
		delete(byService, original)
	}

	hostFor := map[string]string{}
	receiverFor := map[string]string{}
	mcpFor := map[string]string{}
	addHost := func(service, hostService, role string, id declaration.WorkloadIdentity) error {
		if !contract.ServiceName(hostService) || hostService == opts.VerifierService {
			return errors.New("invalid SHADi host service")
		}
		host, ok := model.Services[hostService]
		if !ok {
			return errors.New("SHADi trusted host is absent")
		}
		if _, ok := byService[hostService]; ok {
			return errors.New("SHADi trusted host cannot independently claim an application identity")
		}
		if previous, ok := p.SHADi.Hosts[hostService]; ok {
			if previous.Workload != service {
				return errors.New("SHADi trusted host belongs to multiple workloads")
			}
			return nil
		}
		if role == "a2a" {
			role = host.Environment["HOST_ROLE"]
			if role != "ingress" && role != "http-executor" {
				return errors.New("unsupported SHADi host role")
			}
		} else if host.Environment["MCP_ROLE"] != role {
			return errors.New("native MCP host has incompatible role")
		}
		executor := host.Environment["HOST_EXECUTOR_URL"]
		if role == "http-executor" {
			u, err := parseHTTPAddress(executor)
			if err != nil || u.TLS || u.Host != service || u.Path == "" {
				return errors.New("SHADi executor must select its scoped application endpoint")
			}
		}
		if role == "ingress" || role == "client" {
			target := "/run/host"
			if role == "client" {
				target = "/run/mcp"
			}
			if !opts.QualifiedIPC && !shadiSharedIPC(model.Services[service].Volumes, host.Volumes, target) {
				return errors.New("SHADi application and trusted host require a private shared IPC volume")
			}
		}
		listenPort := 46357
		if raw := host.Environment["SHADI_LISTEN_PORT"]; raw != "" {
			var err error
			listenPort, err = strconv.Atoi(raw)
			if err != nil || listenPort < 1 || listenPort > 65535 {
				return errors.New("invalid SHADi listen port")
			}
		}
		if (role == "server" || role == "client") && listenPort != 46357 {
			return errors.New("native MCP profile requires its qualified port 46357")
		}
		alias := host.Environment["SHADI_LOCAL_AGENT"]
		if alias == "" {
			alias = hostService
		}
		if !contract.Component(alias) {
			return errors.New("invalid SHADi local transport alias")
		}
		canonical := id.AgentID
		if id.Kind == declaration.MCPResource {
			canonical = id.MCPServerID
		}
		identity := shadiverifier.Host{Kind: string(id.Kind), CertificateURI: "spiffe://ioc.local/" + contract.ShortHash(opts.Installation) + "/" + contract.ShortHash(id.Reference+"|"+hostService) + "/" + contract.ShortHash(opts.Epoch), MASID: ids.MASID, AgentID: canonical, LocalAgent: alias, SLIMName: "ioc/" + contract.ShortHash(opts.Installation) + "/" + alias}
		logicalHost := opts.ReplicaHosts[hostService]
		if logicalHost != "" {
			if !contract.ServiceName(logicalHost) || opts.ReplicaSources[service] == "" {
				return errors.New("invalid internal SHADi replica host group")
			}
			if _, ok := model.Services[logicalHost]; !ok {
				return errors.New("logical SHADi host recipe is absent")
			}
		}
		for _, other := range p.SHADi.Hosts {
			if other.Identity.LocalAgent == alias && (logicalHost == "" || other.LogicalService != logicalHost || other.Identity.MASID != identity.MASID || other.Identity.AgentID != identity.AgentID || other.Identity.Kind != identity.Kind || other.Identity.SLIMName != identity.SLIMName) {
				return errors.New("duplicate SHADi local transport alias")
			}
		}
		dnsHost := hostService
		if logicalHost != "" {
			dnsHost = logicalHost
		}
		p.SHADi.Hosts[hostService] = SHADiHost{LogicalService: logicalHost, ListenPort: listenPort, Service: hostService, Workload: service, Role: role, Endpoint: "https://" + net.JoinHostPort(dnsHost, strconv.Itoa(listenPort)), Executor: executor, Identity: identity}
		p.SourceSANs[hostService] = identity.CertificateURI
		env := map[string]string{"MAS_ID": ids.MASID, "WORKSPACE": "default", "AGENT_ID": "", "MCP_SERVER_ID": ""}
		if id.Kind == declaration.AgentResource {
			env["AGENT_ID"] = id.AgentID
		} else {
			env["MCP_SERVER_ID"] = id.MCPServerID
		}
		for _, key := range []string{"HOST_ROLE", "HOST_EXECUTOR_URL", "MCP_ROLE", "SHADI_LOCAL_AGENT", "SHADI_LISTEN_PORT"} {
			if v := host.Environment[key]; v != "" {
				env[key] = v
			}
		}
		p.Workloads[hostService] = WorkloadOverride{Environment: env, Volumes: slices.Clone(host.Volumes)}
		return nil
	}
	for _, service := range contract.SortedNames(byService) {
		id := byService[service]
		settings := model.Services[service].Environment
		if opts.QualifiedIPC && settings["OTLP_HTTP_ENDPOINT"] == telemetry.Collector {
			if p.SHADi.Telemetry == nil {
				p.SHADi.Telemetry = map[string]bool{}
			}
			p.SHADi.Telemetry[service] = true
		}
		if port := settings["SHADI_PUBLIC_INGRESS_PORT"]; opts.QualifiedIPC && port != "" {
			if port != "8000" || id.Kind != declaration.AgentResource || settings["SHADI_HOST_SERVICE"] == "" || settings["SHADI_RECEIVER_SERVICE"] != "" {
				return fail("SHADi public ingress requires the scoped sender application on port 8000")
			}
			if p.SHADi.PublicIngress == nil {
				p.SHADi.PublicIngress = map[string]bool{}
			}
			p.SHADi.PublicIngress[service] = true
		}
		env := map[string]string{"MAS_ID": ids.MASID, "WORKSPACE": "default", "AGENT_ID": "", "MCP_SERVER_ID": ""}
		if id.Kind == declaration.AgentResource {
			env["AGENT_ID"] = id.AgentID
		} else {
			env["MCP_SERVER_ID"] = id.MCPServerID
		}
		ipc := []VolumeMount{}
		for _, m := range model.Services[service].Volumes {
			if m.Target == "/run/host" || m.Target == "/run/mcp" {
				ipc = append(ipc, m)
			}
		}
		p.Workloads[service] = WorkloadOverride{Environment: env, Volumes: ipc}
		if host := settings["SHADI_HOST_SERVICE"]; host != "" {
			if id.Kind != declaration.AgentResource {
				return fail("MCP workload cannot use an A2A host")
			}
			if err := addHost(service, host, "a2a", id); err != nil {
				return HTTPPlan{}, err
			}
			hostFor[service] = host
			receiverFor[service] = host
		}
		if host := settings["SHADI_RECEIVER_SERVICE"]; host != "" {
			if err := addHost(service, host, "a2a", id); err != nil {
				return HTTPPlan{}, err
			}
			if p.SHADi.Hosts[host].Role != "http-executor" {
				return fail("SHADi receiver requires an executor")
			}
			receiverFor[service] = host
		}
		if host := settings["SHADI_MCP_HOST_SERVICE"]; host != "" {
			role := "client"
			if id.Kind == declaration.MCPResource {
				role = "server"
			}
			if err := addHost(service, host, role, id); err != nil {
				return HTTPPlan{}, err
			}
			mcpFor[service] = host
		}
		if hostFor[service] == "" && mcpFor[service] == "" {
			return fail("workload lacks a supported SHADi host integration")
		}
	}
	for _, clone := range contract.SortedNames(opts.ReplicaSources) {
		original := opts.ReplicaSources[clone]
		if receiverFor[original] == "" {
			receiverFor[original] = receiverFor[clone]
		}
		if mcpFor[original] == "" {
			mcpFor[original] = mcpFor[clone]
		}
	}
	for _, service := range contract.SortedNames(byService) {
		settings := model.Services[service].Environment
		if raw := settings["A2A_HTTP_URLS"]; raw != "" {
			var connections map[string]string
			if json.Unmarshal([]byte(raw), &connections) != nil || connections == nil {
				return fail("A2A_HTTP_URLS must be an application connection map")
			}
			source := hostFor[service]
			if source == "" || p.SHADi.Hosts[source].Role != "ingress" {
				return fail("A2A source requires a trusted ingress host")
			}
			aliases := map[string]string{}
			for _, alias := range contract.SortedNames(connections) {
				u, err := parseHTTPAddress(connections[alias])
				if err != nil {
					return HTTPPlan{}, err
				}
				dest := receiverFor[u.Host]
				if dest == "" || p.SHADi.Hosts[dest].Role != "http-executor" || !sameReplicaEndpoint(p.SHADi.Hosts[dest].Executor, connections[alias], opts.ReplicaSources) {
					return fail("A2A destination lacks an exact scoped executor integration")
				}
				aliases[alias] = p.SHADi.Hosts[dest].Identity.LocalAgent
				p.SHADi.Routes = append(p.SHADi.Routes, shadiverifier.Route{Source: p.SHADi.Hosts[source].Identity.LocalAgent, Destination: aliases[alias], Protocol: "a2a"})
			}
			raw, _ := json.Marshal(aliases)
			item := p.Workloads[service]
			item.Environment["SHADI_PEERS"] = string(raw)
			p.Workloads[service] = item
		}
		if raw := settings["MCP_SERVER_URL"]; raw != "" && byService[service].Kind == declaration.AgentResource {
			u, err := parseHTTPAddress(raw)
			if err != nil {
				return HTTPPlan{}, err
			}
			source, dest := mcpFor[service], mcpFor[u.Host]
			if source == "" || dest == "" || p.SHADi.Hosts[dest].Role != "server" {
				return fail("MCP connection lacks scoped native sender/receiver integration")
			}
			var tools []string
			if json.Unmarshal([]byte(settings["SHADI_MCP_TOOLS"]), &tools) != nil || len(tools) == 0 {
				return fail("MCP requires the supported application's explicit tool set")
			}
			slices.Sort(tools)
			p.SHADi.Routes = append(p.SHADi.Routes, shadiverifier.Route{Source: p.SHADi.Hosts[source].Identity.LocalAgent, Destination: p.SHADi.Hosts[dest].Identity.LocalAgent, Protocol: "mcp", Tools: tools})
			for hostKey, receiver := range p.SHADi.Hosts {
				if receiver.Role != "server" || logicalReplicaOwner(receiver.Workload, opts.ReplicaSources) != u.Host {
					continue
				}
				endpoint := u
				endpoint.Host = receiver.Workload
				endpoint.Authority = net.JoinHostPort(receiver.Workload, strconv.Itoa(u.Port))
				receiver.Executor = "http://" + endpoint.Authority + u.Path
				if model.Services[receiver.Workload].Environment["MCP_SERVER_HOST"] == "127.0.0.1" {
					if model.Services[hostKey].NetworkMode == "" || model.Services[hostKey].NetworkMode != model.Services[receiver.Workload].NetworkMode {
						return fail("loopback MCP receiver is outside backend network namespace")
					}
					receiver.Executor = "http://127.0.0.1:" + strconv.Itoa(u.Port) + u.Path
				}
				p.SHADi.Hosts[hostKey] = receiver
			}
		}
	}
	if err := buildSHADiProviders(&p, ids, model, byService, opts); err != nil {
		return HTTPPlan{}, err
	}
	uniqueRoutes := []shadiverifier.Route{}
	routeKeys := map[string]string{}
	for _, route := range p.SHADi.Routes {
		key := route.Source + "|" + route.Destination + "|" + route.Protocol
		tools, _ := json.Marshal(route.Tools)
		if prior, exists := routeKeys[key]; exists {
			if prior != string(tools) {
				return fail("replica application tool sets conflict")
			}
			continue
		}
		routeKeys[key] = string(tools)
		uniqueRoutes = append(uniqueRoutes, route)
	}
	p.SHADi.Routes = uniqueRoutes
	if len(p.SHADi.Routes) == 0 {
		return fail("SHADi deployment has no supported application connections")
	}
	// Validate declared topology without inventing transport identities. The real
	// pinned SHADi implementation derives DIDs during credential issuance.
	registry := shadiverifier.Config{Routes: p.SHADi.Routes}
	for _, key := range contract.SortedNames(p.SHADi.Hosts) {
		h := p.SHADi.Hosts[key].Identity
		h.DID = ""
		registry.Hosts = append(registry.Hosts, h)
	}
	if err := registry.ValidateTopology(); err != nil {
		return HTTPPlan{}, err
	}
	p.SHADi.Verifier = WorkloadOverride{Environment: map[string]string{"SHADI_VERIFIER_CONFIG": "/credentials/config.json", "SHADI_VERIFIER_TLS_CA_FILE": "/credentials/ca.crt", "SHADI_VERIFIER_TLS_CERT_FILE": "/credentials/client.crt", "SHADI_VERIFIER_TLS_KEY_FILE": "/credentials/client.key", "SHADI_VERIFIER_ADDRESS": ":" + strconv.Itoa(opts.ListenerPort), "ENFORCEMENT_FAILURE_POSTURE": "fail_closed"}}
	content, _ := json.Marshal(struct {
		Identity               declaration.IdentityConfig
		Plan                   *SHADiPlan
		Workloads              map[string]WorkloadOverride
		Installation, Verifier string
		Port                   int
	}{ids, p.SHADi, p.Workloads, opts.Installation, opts.VerifierHost, opts.ListenerPort})
	// Strip physical epoch before fingerprinting; it must not trigger every poll.
	p.InputFingerprint = contract.ShortHash(strings.ReplaceAll(string(content), contract.ShortHash(opts.Epoch), "<epoch>"))
	p.Generation = contract.ShortHash(string(content) + "|" + opts.Epoch)
	base := filepath.Join(opts.OutputDirectory, "generations", p.Generation)
	for key, h := range p.SHADi.Hosts {
		item := p.Workloads[key]
		item.Volumes = append(shadiWithoutCredentials(item.Volumes), VolumeMount{Type: "bind", Source: filepath.Join(base, "hosts", key), Target: "/credentials", ReadOnly: true}, VolumeMount{Type: "bind", Source: filepath.Join(opts.OutputDirectory, "control"), Target: "/etc/ioc/control", ReadOnly: true})
		p.Workloads[key] = item
		_ = h
	}
	p.SHADi.Verifier.Volumes = []VolumeMount{{Type: "bind", Source: filepath.Join(base, "verifier"), Target: "/credentials", ReadOnly: true}, {Type: "bind", Source: filepath.Join(opts.OutputDirectory, "control"), Target: "/etc/ioc/control", ReadOnly: true}}
	overrides := map[string]WorkloadOverride{}
	for key, item := range p.Workloads {
		overrides[key] = item
	}
	overrides[opts.VerifierService] = p.SHADi.Verifier
	p.ComposeOverride, _ = json.MarshalIndent(map[string]any{"services": overrides}, "", "  ")
	return p, nil
}
func shadiSharedIPC(app, host []VolumeMount, target string) bool {
	for _, a := range app {
		if a.Target != target {
			continue
		}
		for _, h := range host {
			if h.Target == "/run/host" && h.Type == "volume" && a.Type == h.Type && a.Source != "" && a.Source == h.Source && !a.ReadOnly && !h.ReadOnly {
				return true
			}
		}
	}
	return false
}
func shadiWithoutCredentials(mounts []VolumeMount) []VolumeMount {
	out := []VolumeMount{}
	for _, m := range mounts {
		if m.Target != "/credentials" {
			out = append(out, m)
		}
	}
	return out
}
func (p SHADiPlan) String() string {
	return fmt.Sprintf("SHADi hosts=%d routes=%d", len(p.Hosts), len(p.Routes))
}

func logicalReplicaOwner(service string, sources map[string]string) string {
	if original := sources[service]; original != "" {
		return original
	}
	return service
}
func sameReplicaEndpoint(executor, declared string, sources map[string]string) bool {
	actual, e1 := parseHTTPAddress(executor)
	wanted, e2 := parseHTTPAddress(declared)
	return e1 == nil && e2 == nil && logicalReplicaOwner(actual.Host, sources) == wanted.Host && actual.Port == wanted.Port && actual.Path == wanted.Path && actual.TLS == wanted.TLS
}
