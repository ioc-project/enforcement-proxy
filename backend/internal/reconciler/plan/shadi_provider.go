// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package plan

import (
	"errors"
	"strings"

	providerconfig "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/provider/configuration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

func buildSHADiProviders(p *HTTPPlan, ids declaration.IdentityConfig, model ComposeModel, members map[string]declaration.WorkloadIdentity, opts SHADiOptions) error {
	// Legacy Docker SHADi has no qualified application network containment.
	if !opts.QualifiedIPC {
		return nil
	}
	p.SHADi.Coverage = []string{"A2A trusted sender hosts", "MCP tools/call explicit application tool set", "Application network denied; configured provider HTTP requires trusted IPC"}
	p.SHADi.Providers = map[string]providerconfig.Config{}
	p.SHADi.ProviderHosts = map[string]string{}
	external := map[string]string{}
	for _, id := range ids.ExternalDestinations {
		external[id.Setting] = id.AgentID
	}
	for _, service := range contract.SortedNames(members) {
		id := members[service]
		config := providerconfig.Config{MASID: ids.MASID, Source: id.AgentID, Activation: &runtimegate.Reference{}}
		for _, setting := range []string{"AI_GATEWAY_BASE_URL", "OPENAI_BASE_URL"} {
			raw := model.Services[service].Environment[setting]
			if raw == "" {
				continue
			}
			if id.Kind != declaration.AgentResource || external[setting] == "" {
				return errors.New("SHADi provider requires an explicit canonical destination identity")
			}
			u, err := parseHTTPAddress(raw)
			if err != nil {
				return err
			}
			scheme := "http"
			if u.TLS {
				scheme = "https"
			}
			path := "/providers/" + strings.ToLower(setting)
			config.Routes = append(config.Routes, providerconfig.Route{Path: path + "/chat/completions", URL: scheme + "://" + u.Authority + strings.TrimRight(u.Path, "/") + "/chat/completions", Destination: external[setting]})
			workload := p.Workloads[service]
			// Client integration explicitly uses HTTP over this Unix socket; no TCP exception.
			workload.Environment["IOC_SHADI_PROVIDER_SOCKET"] = providerconfig.Socket
			workload.Environment["IOC_SHADI_PROVIDER_"+setting] = "http://provider.local" + path
			p.Workloads[service] = workload
		}
		if len(config.Routes) == 0 {
			continue
		}
		if err := config.Validate(); err != nil {
			return err
		}
		for _, key := range contract.SortedNames(p.SHADi.Hosts) {
			if p.SHADi.Hosts[key].Workload == service {
				p.SHADi.ProviderHosts[service] = key
				break
			}
		}
		if p.SHADi.ProviderHosts[service] == "" {
			return errors.New("SHADi provider requires a qualified trusted host")
		}
		p.SHADi.Providers[service] = config
	}
	return nil
}
