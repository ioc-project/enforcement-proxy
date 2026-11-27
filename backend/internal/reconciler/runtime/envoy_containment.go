// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/runtime/observation"
)

// Network-object inspection is necessary: an endpoint attachment alone does not
// establish internal mode, bridge isolation, ownership, or absence of cotenants.
type EnvoyNetworkObservation struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Driver       string            `json:"driver"`
	Internal     bool              `json:"internal"`
	IPv6         bool              `json:"ipv6"`
	Options      map[string]string `json:"options"`
	Installation string            `json:"installation"`
	Application  string            `json:"application"`
	Project      string            `json:"project"`
	Key          string            `json:"key"`
	Gateways     []string          `json:"gateways"`
	Containers   []string          `json:"containers"`
}

const EnvoyGatewayRoutingCommand = `for file in /proc/sys/net/ipv4/ip_forward /proc/sys/net/ipv4/conf/all/accept_source_route /proc/sys/net/ipv4/conf/default/accept_source_route /proc/sys/net/ipv6/conf/all/forwarding; do value=$(cat "$file") || exit 1; [ "$value" = 0 ] || exit 1; done; printf '%s\n' routing-disabled`

const EnvoyNetworkProjection = `{"id":{{json .Id}},"name":{{json .Name}},"driver":{{json .Driver}},"internal":{{json .Internal}},"ipv6":{{json .EnableIPv6}},"options":{{json .Options}},"installation":{{json (index .Labels "ioc.cisco.com/envoy-containment")}},"application":{{json (index .Labels "ioc.cisco.com/application")}},"project":{{json (index .Labels "com.docker.compose.project")}},"key":{{json (index .Labels "com.docker.compose.network")}},"gateways":[{{range $i,$config := .IPAM.Config}}{{if $i}},{{end}}{{json (index $config "Gateway")}}{{end}}],"containers":[{{$first := true}}{{range $id,$container:=.Containers}}{{if $first}}{{$first = false}}{{else}},{{end}}{{json $id}}{{end}}]}`

func (d *DockerRuntime) stopUnsafeEnvoyApplications(ctx context.Context, plan planmodel.HTTPPlan, cause error) error {
	if plan.EnvoyContainment == nil {
		return cause
	}
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	return errors.Join(cause, d.Stop(stopCtx, contract.SortedNames(plan.EnvoyContainment.Applications)))
}

func (d *DockerRuntime) verifyEnvoyContainment(ctx context.Context, plan planmodel.HTTPPlan, candidates map[string]observation.Inspection) error {
	boundary := plan.EnvoyContainment
	if boundary == nil {
		return nil
	} // Legacy/manual planner tests do not claim physical containment.
	if plan.SHADi != nil || plan.OpenShell != nil || plan.Replicas == nil || boundary.Revision != planmodel.DockerEnvoyContainmentRevision || len(boundary.Applications) != len(plan.Workloads) {
		return errors.New("incomplete Docker Envoy containment plan")
	}
	owner, exists := candidates[boundary.GatewayOwner]
	expectedPeers := map[string]bool{}
	if !exists {
		expectedPeers[boundary.GatewayOwner] = true
	}
	for _, peers := range boundary.IngressPeers {
		for _, peer := range peers {
			expectedPeers[peer] = true
		}
	}
	extras := map[string]observation.Inspection{}
	if len(expectedPeers) > 0 {
		// Select by exact Compose service, then verify the inspected identity and
		// project. Foreign containers never acquire authority from their hostname.
		for _, service := range contract.SortedNames(expectedPeers) {
			raw, err := d.Execute(ctx, "locate exact trusted Envoy network peer", docker.ReadTimeout, "container", "ls", "--all", "--no-trunc", "--quiet", "--filter", "label=com.docker.compose.project="+d.Setup.Project, "--filter", "label=com.docker.compose.service="+service)
			if err != nil {
				return err
			}
			ids := strings.Fields(string(raw))
			if len(ids) != 1 || !contract.ContainerID.MatchString(ids[0]) {
				return errors.New("trusted Envoy network peer requires exactly one physical instance")
			}
			raw, err = d.Execute(ctx, "inspect exact trusted Envoy network peer", docker.ReadTimeout, "container", "inspect", "--format", observation.InspectFormat(d.Setup.GatewayService), ids[0])
			if err != nil {
				return err
			}
			var item observation.Inspection
			if json.Unmarshal(raw, &item) != nil || item.ID != ids[0] || item.Project != d.Setup.Project || item.Service != service || item.WorkingDir != d.Setup.ProjectDirectory || item.State != "running" || item.Running == nil || !*item.Running || item.NetworkMode == "host" || strings.HasPrefix(item.NetworkMode, "container:") {
				return errors.New("unqualified trusted Envoy network peer")
			}
			extras[service] = item
		}
		if !exists {
			owner = extras[boundary.GatewayOwner]
		}
	}
	if owner.ID == "" {
		return errors.New("Envoy gateway namespace owner is absent")
	}
	for key, value := range planmodel.DockerEnvoyGatewaySysctls() {
		if owner.Sysctls[key] != value {
			return errors.New("Envoy gateway namespace must disable kernel forwarding and source routing")
		}
	}
	gateway := candidates[d.Setup.GatewayService]
	if boundary.GatewayOwner != d.Setup.GatewayService && gateway.NetworkMode != "container:"+owner.ID {
		return errors.New("Envoy gateway does not share the qualified namespace owner")
	}
	routing, err := d.Execute(ctx, "qualify actual Envoy gateway kernel routing", docker.ReadTimeout, "exec", gateway.ID, "/bin/sh", "-c", EnvoyGatewayRoutingCommand)
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(routing)) != "routing-disabled" {
		return errors.New("Envoy gateway kernel forwarding or source routing is enabled")
	}
	expectedNetworks := map[string]string{}
	networkIDs := []string{}
	for _, service := range contract.SortedNames(boundary.Applications) {
		key := boundary.Applications[service]
		app, exists := candidates[service]
		definition, defined := boundary.Networks[key]
		if !exists || !defined || len(app.Networks) != 1 || app.Networks[0].Name != definition.Name || app.Networks[0].GlobalIPv6Address != "" || !contract.ContainerID.MatchString(app.Networks[0].NetworkID) || strings.HasPrefix(app.NetworkMode, "container:") || app.NetworkMode == "host" {
			return fmt.Errorf("application %s is not exclusively attached to its isolated bridge", service)
		}
		if err := validateEnvoyApplicationSecurity(app, plan); err != nil {
			return fmt.Errorf("application %s: %w", service, err)
		}
		id := app.Networks[0].NetworkID
		if _, duplicate := expectedNetworks[id]; duplicate {
			return errors.New("applications unexpectedly share a private bridge")
		}
		expectedNetworks[id] = service
		networkIDs = append(networkIDs, id)
	}
	raw, err := d.Execute(ctx, "qualify Envoy isolated network objects", docker.ReadTimeout, append([]string{"network", "inspect", "--format", EnvoyNetworkProjection}, networkIDs...)...)
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	for {
		var network EnvoyNetworkObservation
		if err := decoder.Decode(&network); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return errors.New("invalid Envoy network-object observation")
		}
		service, expected := expectedNetworks[network.ID]
		if !expected {
			return errors.New("unexpected Envoy network object")
		}
		delete(expectedNetworks, network.ID)
		key := boundary.Applications[service]
		definition := boundary.Networks[key]
		if network.Name != definition.Name || network.Driver != "bridge" || !network.Internal || network.IPv6 || !qualifiedEnvoyNetworkOptions(network.Options) || network.Installation != boundary.Installation || network.Application != service || network.Project != d.Setup.Project || network.Key != key || len(network.Gateways) > 0 && !slices.Equal(network.Gateways, []string{""}) {
			return errors.New("Envoy private network isolation or ownership drifted")
		}
		expectedIDs := []string{candidates[service].ID, owner.ID}
		for _, peer := range boundary.IngressPeers[key] {
			expectedIDs = append(expectedIDs, extras[peer].ID)
		}
		slices.Sort(expectedIDs)
		actual := slices.Clone(network.Containers)
		slices.Sort(actual)
		if !slices.Equal(expectedIDs, actual) {
			return errors.New("Envoy private network has missing or unexpected attached containers")
		}
		for _, peer := range append([]observation.Inspection{owner}, ingressObservations(boundary.IngressPeers[key], extras)...) {
			attached := false
			for _, endpoint := range peer.Networks {
				if endpoint.Name == network.Name && endpoint.NetworkID == network.ID {
					attached = true
				}
			}
			if !attached {
				return errors.New("trusted Envoy peer is not attached to the exact private network ID")
			}
		}
	}
	if len(expectedNetworks) != 0 {
		return errors.New("Envoy private network observation is incomplete")
	}
	participants := map[string]observation.Inspection{}
	for service, item := range candidates {
		participants[service] = item
	}
	for service, item := range extras {
		participants[service] = item
	}
	return d.verifyEnvoyNamespaceCotenants(ctx, participants, owner)
}

func ingressObservations(names []string, items map[string]observation.Inspection) []observation.Inspection {
	result := []observation.Inspection{}
	for _, name := range names {
		result = append(result, items[name])
	}
	return result
}

func validateEnvoyApplicationSecurity(app observation.Inspection, plan planmodel.HTTPPlan) error {
	if app.Privileged == nil || *app.Privileged || len(app.CapAdd) > 0 || len(app.CapDrop) != 1 || !strings.EqualFold(app.CapDrop[0], "ALL") || app.Devices != 0 || app.IPCMode != "private" && app.IPCMode != "" {
		return errors.New("application has unqualified privilege, capability, device or IPC configuration")
	}
	noNewPrivileges := false
	for _, option := range app.SecurityOpt {
		if option == "no-new-privileges" || option == "no-new-privileges:true" {
			noNewPrivileges = true
		} else {
			return errors.New("application has unqualified security option")
		}
	}
	if !noNewPrivileges {
		return errors.New("application requires no-new-privileges")
	}
	allowed := append(slices.Clone(plan.Workloads[app.Service].Volumes), ReplicaFenceMounts(plan, app.Service)...)
	for _, mount := range app.Mounts {
		found := false
		for _, expected := range allowed {
			if mount.Type == expected.Type && mount.Source == expected.Source && mount.Target == expected.Target && mount.RW != nil && *mount.RW == !expected.ReadOnly {
				found = true
			}
		}
		if !found {
			return errors.New("application has an unqualified mount or socket access path")
		}
	}
	return nil
}

// Docker Desktop can spend over three seconds inspecting or executing in a
// running fenced container even when listing containers responds immediately.
const envoyContainerObservationTimeout = 6 * time.Second

// Shared-network-namespace containers do not appear as independent Docker
// network endpoints. Inspect all running namespace associations as a separate
// authoritative inventory; project filtering would hide a foreign cotenant.
func (d *DockerRuntime) verifyEnvoyNamespaceCotenants(ctx context.Context, candidates map[string]observation.Inspection, owner observation.Inspection) error {
	raw, err := d.Execute(ctx, "list Docker network namespace associations", docker.ReadTimeout, "container", "ls", "--no-trunc", "--quiet")
	if err != nil {
		return err
	}
	ids := strings.Fields(string(raw))
	if len(ids) == 0 {
		return errors.New("network namespace inventory is empty")
	}
	for _, id := range ids {
		if !contract.ContainerID.MatchString(id) {
			return errors.New("invalid network namespace inventory")
		}
	}
	const projection = `{"id":{{json .Id}},"name":{{json .Name}},"namespace_mode":{{json .HostConfig.NetworkMode}}}`
	raw, err = d.Execute(ctx, "inspect Docker network namespace associations", envoyContainerObservationTimeout, append([]string{"container", "inspect", "--format", projection}, ids...)...)
	if err != nil {
		// A disappearing unrelated --rm container is not evidence of boundary
		// drift. Re-list once, require that every protected participant remains,
		// and inspect the fresh complete inventory. Other errors fail closed.
		latest, listErr := d.Execute(ctx, "recheck Docker network namespace associations", docker.ReadTimeout, "container", "ls", "--no-trunc", "--quiet")
		if listErr != nil {
			return errors.Join(err, listErr)
		}
		fresh := strings.Fields(string(latest))
		present := map[string]bool{}
		for _, id := range fresh {
			if !contract.ContainerID.MatchString(id) || present[id] {
				return errors.New("invalid refreshed namespace inventory")
			}
			present[id] = true
		}
		for _, item := range candidates {
			if !present[item.ID] {
				return errors.New("protected container disappeared during namespace inspection")
			}
		}
		if !present[owner.ID] {
			return errors.New("protected namespace owner disappeared")
		}
		removed := false
		for _, id := range ids {
			if !present[id] {
				removed = true
			}
		}
		if !removed {
			return err
		}
		ids = fresh
		raw, err = d.Execute(ctx, "inspect refreshed Docker network namespace associations", envoyContainerObservationTimeout, append([]string{"container", "inspect", "--format", projection}, ids...)...)
		if err != nil {
			return err
		}
	}
	type association struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Mode string `json:"namespace_mode"`
	}
	items := []association{}
	aliases := map[string]string{}
	wanted := map[string]bool{}
	for _, id := range ids {
		wanted[id] = true
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	for {
		var item association
		if err := decoder.Decode(&item); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return errors.New("invalid network namespace association metadata")
		}
		if !wanted[item.ID] {
			return errors.New("unexpected network namespace association")
		}
		delete(wanted, item.ID)
		items = append(items, item)
		aliases[item.ID] = item.ID
		aliases[item.ID[:12]] = item.ID
		aliases[strings.TrimPrefix(item.Name, "/")] = item.ID
	}
	if len(wanted) > 0 {
		return errors.New("incomplete network namespace association inventory")
	}
	protected := map[string]bool{owner.ID: true}
	for _, item := range candidates {
		protected[item.ID] = true
	}
	gatewayID := candidates[d.Setup.GatewayService].ID
	for _, item := range items {
		if !strings.HasPrefix(item.Mode, "container:") {
			continue
		}
		target := strings.TrimPrefix(item.Mode, "container:")
		targetID := aliases[target]
		if targetID == "" {
			for _, id := range ids {
				if strings.HasPrefix(id, target) {
					if targetID != "" {
						return errors.New("ambiguous Docker namespace owner")
					}
					targetID = id
				}
			}
		}
		if targetID == "" {
			continue
		}
		if protected[targetID] && !(item.ID == gatewayID && targetID == owner.ID) {
			return errors.New("unapproved container shares a protected Envoy network namespace")
		}
	}
	return nil
}

// Newer engines materialize their IPv4 default as an explicit network option.
// Every accepted option has a fixed value; arbitrary driver options fail closed.
func qualifiedEnvoyNetworkOptions(options map[string]string) bool {
	if options["com.docker.network.bridge.gateway_mode_ipv4"] != "isolated" {
		return false
	}
	for key, value := range options {
		if key == "com.docker.network.bridge.gateway_mode_ipv4" {
			continue
		}
		// Docker may materialize its disabled IPv6 default in driver options.
		if key == "com.docker.network.enable_ipv6" && value == "false" {
			continue
		}
		if key != "com.docker.network.enable_ipv4" || value != "true" {
			return false
		}
	}
	return true
}

// Trusted ingress is operational installation scope, not an application or a
// credential owner. Start it after fenced containers exist (for private DNS),
// before releasing them, and never wait for business application health here.
func (d *DockerRuntime) stageEnvoyTrustedIngressPeers(ctx context.Context, plan planmodel.HTTPPlan) error {
	if plan.EnvoyContainment == nil {
		return nil
	}
	peers := map[string]bool{}
	for _, names := range plan.EnvoyContainment.IngressPeers {
		for _, peer := range names {
			if !contract.ServiceName(peer) {
				return errors.New("invalid trusted Envoy ingress service")
			}
			if _, business := plan.Workloads[peer]; business {
				return errors.New("business application cannot be staged as trusted ingress")
			}
			if _, fenced := plan.Replicas.Startup[peer]; fenced {
				return errors.New("fenced application cannot be staged as trusted ingress")
			}
			peers[peer] = true
		}
	}
	if len(peers) == 0 {
		return nil
	}
	args, err := d.composeArgs(d.overridePath(plan), d.replicaComposeFiles(plan)...)
	if err != nil {
		return err
	}
	args = append(args, "up", "-d", "--force-recreate", "--no-deps", "--no-build", "--pull", "never")
	args = append(args, contract.SortedNames(peers)...)
	_, err = d.Execute(ctx, "stage exact trusted Envoy ingress services", 210*time.Second, args...)
	return err
}
