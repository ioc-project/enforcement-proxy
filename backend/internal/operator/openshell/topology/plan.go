// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package topology

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	openshellmiddleware "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell"
	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	state "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/state"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
)

const (
	ReplicasAnnotation      = "ioc.cisco.com/openshell-replicas"
	BindingAnnotation       = "ioc.cisco.com/openshell-binding"
	ServiceLedgerAnnotation = "ioc.cisco.com/openshell-service-ledger"
	BindingUIDAnnotation    = "ioc.cisco.com/binding-uid"
	RoleLabel               = "ioc.cisco.com/openshell-role"
)

type Plan struct {
	Generation      string
	MASID           string
	Workloads       map[string]Workload
	Services        map[string]corev1.Service
	RetiredServices map[string]corev1.Service
	SourceUID       types.UID
	Tunnels         map[string]reconciler.OpenShellTunnel
}

type Workload struct {
	Identity   reconciler.WorkloadIdentity
	Deployment *appsv1.Deployment
	Replicas   int32
	Image      string
	Argv       []string `json:"-"`
	Probe      []string
	// Private process values are passed only through the native exec stdin writer.
	// Persist source declarations and dependency identities, never these values.
	Environment map[string]string `json:"-"`
	Routes      []openshellmiddleware.Route
	Telemetry   []openshellmiddleware.Route
}

type openShellDependency struct{ Kind, Name, UID, Version string }

type Builder struct {
	client.Reader
	Config common.Config
}

// buildOpenShellKubePlan is read-only. A logical Deployment is never fabricated
// as a native sandbox and canonical identity never comes from endpoint names.
func (r *Builder) Build(ctx context.Context, source *corev1.ConfigMap, ids reconciler.IdentityConfig, runtime map[string]string, binding string) (Plan, error) {
	fail := func(err error) (Plan, error) { return Plan{}, err }
	if source == nil || source.UID == "" || !kube.SafeName(binding) || r.Config.Installation == "" {
		return fail(errors.New("OpenShell requires protected source and installation"))
	}
	namespace := source.Data["namespace"]
	if !kube.Contains(r.Config.WorkloadNamespaces, namespace) {
		return fail(errors.New("OpenShell namespace is outside installation scope"))
	}
	revision, err := ids.Revision()
	if err != nil {
		return fail(err)
	}
	plan := Plan{MASID: ids.MASID, SourceUID: source.UID, Workloads: map[string]Workload{}, Services: map[string]corev1.Service{}, RetiredServices: map[string]corev1.Service{}, Tunnels: map[string]reconciler.OpenShellTunnel{}}
	deps := &appsv1.DeploymentList{}
	if err := r.List(ctx, deps, client.InNamespace(namespace)); err != nil {
		return fail(err)
	}
	byName := map[string]*appsv1.Deployment{}
	for i := range deps.Items {
		byName[deps.Items[i].Name] = &deps.Items[i]
	}
	dependencies := map[string]openShellDependency{}
	for _, identity := range ids.Workloads {
		name, err := kube.WorkloadName(identity.Reference, namespace)
		if err != nil {
			return fail(err)
		}
		dep := byName[name]
		if dep == nil || dep.UID == "" || dep.DeletionTimestamp != nil {
			return fail(errors.New("OpenShell source Deployment unavailable"))
		}
		if err := validateOpenShellDeployment(dep); err != nil {
			return fail(fmt.Errorf("OpenShell Deployment %s: %w", name, err))
		}
		replicas := int32(1)
		if dep.Spec.Replicas != nil {
			replicas = *dep.Spec.Replicas
		}
		owner := dep.Annotations[BindingAnnotation]
		if owner != "" && owner != binding {
			return fail(errors.New("OpenShell workload belongs to another binding"))
		}
		// An owner can stage a stopped source with an explicit desired native
		// count. Ordinary scaled-down Deployments remain inactive; unowned sources
		// cannot claim a prior binding UID. No original process needs to start.
		staged := owner == "" && dep.Annotations[BindingUIDAnnotation] == "" && dep.Annotations[ReplicasAnnotation] != ""
		if replicas == 0 && (owner == binding || staged) {
			desired, err := strconv.ParseInt(dep.Annotations[ReplicasAnnotation], 10, 32)
			if err != nil {
				return fail(errors.New("OpenShell protected desired replicas unavailable"))
			}
			replicas = int32(desired)
		}
		if replicas < 1 || replicas > 64 || identity.Kind == reconciler.MCPResource && replicas != 1 {
			return fail(errors.New("OpenShell requires 1..64 agent replicas and exactly one MCP replica"))
		}
		env, err := r.openShellEnvironment(ctx, dep, dependencies)
		if err != nil {
			return fail(err)
		}
		env["MAS_ID"], env["WORKSPACE"] = ids.MASID, "default"
		delete(env, "AGENT_ID")
		delete(env, "MCP_SERVER_ID")
		if identity.Kind == reconciler.MCPResource {
			env["MCP_SERVER_ID"] = identity.MCPServerID
		} else {
			env["AGENT_ID"] = identity.AgentID
		}
		c := dep.Spec.Template.Spec.Containers[0]
		plan.Workloads[name] = Workload{Identity: identity, Deployment: dep.DeepCopy(), Replicas: replicas, Image: c.Image, Probe: append([]string{}, c.ReadinessProbe.Exec.Command...), Environment: env}
	}
	services := &corev1.ServiceList{}
	if err := r.List(ctx, services, client.InNamespace(namespace)); err != nil {
		return fail(err)
	}
	// Original definitions remain recoverable after Service steering changes.
	actual := map[string]corev1.Service{}
	logicalServices := map[string]corev1.Service{}
	routed := map[string]bool{}
	drained := map[string]bool{}
	owners := map[string]string{}
	for _, service := range services.Items {
		logical := service.DeepCopy()
		if service.Annotations[ServiceLedgerAnnotation] != "" {
			if !strings.HasPrefix(service.Annotations[ServiceLedgerAnnotation], binding+"-svc-") {
				continue
			}
			logical, err = r.openShellLogicalService(ctx, &service, binding)
			if err != nil {
				return fail(err)
			}
			routed[service.Name] = true
			drained[service.Name] = reflect.DeepEqual(service.Spec.Selector, RetiredSelector(binding))
		}
		if len(logical.Spec.Selector) == 0 {
			continue
		}
		owner := ""
		matches := 0
		declared := false
		for _, dep := range deps.Items {
			if labels.SelectorFromSet(logical.Spec.Selector).Matches(labels.Set(dep.Spec.Template.Labels)) {
				matches++
				_, exists := plan.Workloads[dep.Name]
				declared = declared || exists
				owner = dep.Name
			}
		}
		if declared && matches != 1 {
			return fail(errors.New("OpenShell Service selects ambiguous Deployment owners"))
		}
		_, active := plan.Workloads[owner]
		if !active && !routed[service.Name] {
			continue
		}
		if logical.UID == "" || logical.DeletionTimestamp != nil || logical.Spec.ExternalName != "" || logical.Spec.PublishNotReadyAddresses || logical.Spec.SessionAffinity != "" && logical.Spec.SessionAffinity != corev1.ServiceAffinityNone {
			return fail(errors.New("OpenShell Service semantics unsupported"))
		}
		for _, port := range logical.Spec.Ports {
			if port.Protocol != "" && port.Protocol != corev1.ProtocolTCP || port.AppProtocol != nil && *port.AppProtocol != "http" {
				return fail(errors.New("OpenShell Service requires HTTP TCP ports"))
			}
		}
		if active {
			plan.Services[service.Name] = *logical
		} else {
			plan.RetiredServices[service.Name] = *logical
		}
		logicalServices[service.Name] = *logical
		actual[service.Name] = service
		owners[service.Name] = owner
	}
	protectedRouting := map[string]reconciler.OpenShellTunnel{}
	if len(routed) > 0 {
		b := kube.Object(kube.BindingGVK, namespace, binding)
		if err := r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: binding}, b); err != nil {
			return fail(err)
		}
		receipt, exists, err := state.ReadReceipt(ctx, r, b)
		if err != nil {
			return fail(err)
		}
		for name := range routed {
			if !drained[name] && !exists {
				return fail(errors.New("OpenShell routed Service requires protected native receipt"))
			}
		}
		if exists {
			protectedRouting = receipt.Tunnels
		}
	}
	reservedPorts := map[int]bool{}
	for _, tunnel := range protectedRouting {
		if tunnel.LocalPort < 20000 || tunnel.LocalPort >= 20256 || tunnel.TargetPort < 1 || tunnel.TargetPort > 65535 || reservedPorts[tunnel.LocalPort] {
			return fail(errors.New("OpenShell protected tunnel mapping is invalid"))
		}
		reservedPorts[tunnel.LocalPort] = true
	}
	keys := []string{}
	for name, service := range plan.Services {
		for _, port := range service.Spec.Ports {
			key := name + ":" + strconv.Itoa(int(port.Port))
			if _, duplicate := plan.Tunnels[key]; duplicate {
				return fail(errors.New("OpenShell Service has duplicate ports"))
			}
			target, err := openShellTargetPort(port, byName[owners[name]])
			if err != nil {
				return fail(err)
			}
			plan.Tunnels[key] = reconciler.OpenShellTunnel{Service: owners[name], TargetPort: target}
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	if len(keys) > 256 {
		return fail(errors.New("OpenShell tunnel capacity exceeded"))
	}
	for _, key := range keys {
		t := plan.Tunnels[key]
		if prior, exists := protectedRouting[key]; exists {
			t.LocalPort = prior.LocalPort
		} else {
			for port := 20000; port < 20256; port++ {
				if !reservedPorts[port] {
					t.LocalPort = port
					reservedPorts[port] = true
					break
				}
			}
			if t.LocalPort == 0 {
				return fail(errors.New("OpenShell transition tunnel capacity exceeded"))
			}
		}
		plan.Tunnels[key] = t
	}
	for name, service := range logicalServices {
		expected := service.DeepCopy()
		if drained[name] {
			expected.Spec.Selector = RetiredSelector(binding)
		} else if routed[name] {
			expected.Spec.Selector = ClientSelector(binding)
			for i, port := range expected.Spec.Ports {
				tunnel, exists := protectedRouting[name+":"+strconv.Itoa(int(port.Port))]
				if !exists {
					return fail(errors.New("OpenShell current Service has no protected native tunnel"))
				}
				expected.Spec.Ports[i].TargetPort = intstr.FromInt(tunnel.LocalPort)
			}
		}
		if routed[name] && !reflect.DeepEqual(actual[name].Spec, expected.Spec) {
			return fail(errors.New("OpenShell routed Service differs from protected original and tunnel mapping"))
		}
		endpointOwner := byName[owners[name]]
		if drained[name] {
			endpointOwner = nil
		} else if routed[name] {
			endpointOwner = byName[binding+"-client"]
			b := kube.Object(kube.BindingGVK, namespace, binding)
			if err := r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: binding}, b); err != nil {
				return fail(err)
			}
			if endpointOwner == nil || endpointOwner.Labels[kube.OwnerLabel] != binding || endpointOwner.Annotations[BindingUIDAnnotation] != string(b.GetUID()) || !reflect.DeepEqual(endpointOwner.Spec.Selector.MatchLabels, ClientSelector(binding)) {
				return fail(errors.New("OpenShell tunnel Deployment provenance unavailable"))
			}
		}
		actualService := actual[name]
		if err := r.validateOpenShellServiceEndpoints(ctx, &actualService, endpointOwner); err != nil {
			return fail(err)
		}
	}
	if err := compileOpenShellKubeRoutes(&plan, namespace, binding, owners, ids); err != nil {
		return fail(err)
	}
	if _, err := plan.StartupGroups(); err != nil {
		return fail(err)
	}
	for name, w := range plan.Workloads {
		if err := validateOpenShellKubeEnvironment(w.Environment); err != nil {
			return fail(err)
		}
		c := w.Deployment.Spec.Template.Spec.Containers[0]
		w.Argv = append(append([]string{}, c.Command...), c.Args...)
		for i := range w.Argv {
			w.Argv[i] = openShellExpand(w.Argv[i], w.Environment)
		}
		plan.Workloads[name] = w
	}
	// Hash private state in memory, never marshal resolved environment into public
	// plan artifacts. API revisions and content cover dependency rotation.
	type generationWorkload struct {
		Workload    Workload
		Source      *appsv1.Deployment
		Environment map[string]string
	}
	hashWorkloads := map[string]generationWorkload{}
	for name, w := range plan.Workloads {
		dep := w.Deployment.DeepCopy()
		dep.ResourceVersion = ""
		dep.Generation = 0
		dep.ManagedFields = nil
		dep.Status = appsv1.DeploymentStatus{}
		dep.Spec.Replicas = &w.Replicas
		delete(dep.Annotations, BindingAnnotation)
		delete(dep.Annotations, ReplicasAnnotation)
		if len(dep.Annotations) == 0 {
			dep.Annotations = nil
		}
		// The original source, returned to the caller, retains its exact UID/spec.
		w.Deployment = nil
		hashWorkloads[name] = generationWorkload{w, dep, w.Environment}
	}
	hashServices := map[string]corev1.Service{}
	for name, service := range plan.Services {
		service.ResourceVersion = ""
		service.Generation = 0
		service.ManagedFields = nil
		service.Status = corev1.ServiceStatus{}
		hashServices[name] = service
	}
	raw, err := json.Marshal(struct {
		SourceUID                       types.UID
		Source                          map[string]string
		Revision, Installation, Binding string
		Runtime                         map[string]string
		Workloads                       map[string]generationWorkload
		Services                        map[string]corev1.Service
		Dependencies                    map[string]openShellDependency
		Tunnels                         map[string]reconciler.OpenShellTunnel
	}{source.UID, source.Data, revision, r.Config.Installation, binding, runtime, hashWorkloads, hashServices, dependencies, plan.Tunnels})
	if err != nil {
		return fail(err)
	}
	sum := sha256.Sum256(raw)
	plan.Generation = hex.EncodeToString(sum[:])
	return plan, nil
}

func validateOpenShellDeployment(dep *appsv1.Deployment) error {
	for key, value := range dep.Spec.Template.Annotations {
		if key == "sidecar.istio.io/inject" && value == "false" || key == "kubectl.kubernetes.io/restartedAt" {
			continue
		}
		return errors.New("unsupported Pod template annotation requires native qualification")
	}
	p := dep.Spec.Template.Spec
	if dep.Spec.Paused || dep.Spec.Selector == nil || len(dep.Spec.Selector.MatchExpressions) > 0 || !labels.SelectorFromSet(dep.Spec.Selector.MatchLabels).Matches(labels.Set(dep.Spec.Template.Labels)) {
		return errors.New("unsupported Deployment selection or pause")
	}
	if len(p.Containers) != 1 || len(p.InitContainers) > 0 || len(p.EphemeralContainers) > 0 || len(p.Volumes) > 0 || p.HostNetwork || p.HostPID || p.HostIPC || p.ShareProcessNamespace != nil && *p.ShareProcessNamespace || p.OS != nil && p.OS.Name != corev1.Linux {
		return errors.New("requires standard single-container stateless Linux Pod")
	}
	c := p.Containers[0]
	if !regexp.MustCompile(`^[^\s@]+@sha256:[a-f0-9]{64}$`).MatchString(c.Image) || len(c.Command) == 0 || c.Command[0] == "" || c.ReadinessProbe == nil || c.ReadinessProbe.Exec == nil || len(c.ReadinessProbe.Exec.Command) == 0 || c.ReadinessProbe.HTTPGet != nil || c.ReadinessProbe.TCPSocket != nil || c.ReadinessProbe.GRPC != nil {
		return errors.New("requires digest image, explicit command and exec readiness probe")
	}
	if c.LivenessProbe != nil || c.StartupProbe != nil || c.Lifecycle != nil || len(c.VolumeMounts) > 0 || len(c.VolumeDevices) > 0 || c.Stdin || c.StdinOnce || c.TTY || !reflect.DeepEqual(c.Resources, corev1.ResourceRequirements{}) || c.SecurityContext != nil && !reflect.DeepEqual(*c.SecurityContext, corev1.SecurityContext{}) {
		return errors.New("unsupported container runtime, resource or security semantics")
	}
	probe := c.ReadinessProbe
	if probe.InitialDelaySeconds != 0 || probe.TimeoutSeconds > 1 || probe.PeriodSeconds != 0 && probe.PeriodSeconds != 10 || probe.SuccessThreshold > 1 || probe.FailureThreshold != 0 && probe.FailureThreshold != 3 || probe.TerminationGracePeriodSeconds != nil {
		return errors.New("custom readiness timing requires native qualification")
	}
	for _, port := range c.Ports {
		if port.HostPort != 0 || port.HostIP != "" || port.Protocol != "" && port.Protocol != corev1.ProtocolTCP {
			return errors.New("unsupported container port semantics")
		}
	}
	// Reject future container API fields unless this compiler explicitly preserves
	// them. Accept ordinary Kubernetes defaults that have no process semantics.
	c.Name, c.Image = "", ""
	c.Command, c.Args, c.Env, c.EnvFrom, c.Ports = nil, nil, nil, nil, nil
	c.ReadinessProbe, c.SecurityContext = nil, nil
	c.ImagePullPolicy = ""
	if c.TerminationMessagePath == corev1.TerminationMessagePathDefault {
		c.TerminationMessagePath = ""
	}
	if c.TerminationMessagePolicy == corev1.TerminationMessageReadFile {
		c.TerminationMessagePolicy = ""
	}
	if !reflect.DeepEqual(c, corev1.Container{}) {
		return errors.New("unsupported container process or lifecycle settings")
	}
	// Kubernetes injects these ordinary defaults. Every other nonzero Pod field
	// must be rejected until the native planner deliberately translates it.
	p.Containers = nil
	p.InitContainers = nil
	p.EphemeralContainers = nil
	p.Volumes = nil
	p.OS = nil
	if p.RestartPolicy == corev1.RestartPolicyAlways {
		p.RestartPolicy = ""
	}
	if p.DNSPolicy == corev1.DNSClusterFirst {
		p.DNSPolicy = ""
	}
	if p.SchedulerName == "default-scheduler" {
		p.SchedulerName = ""
	}
	if p.ServiceAccountName == "default" {
		p.ServiceAccountName = ""
	}
	if p.DeprecatedServiceAccount == "default" {
		p.DeprecatedServiceAccount = ""
	}
	if p.AutomountServiceAccountToken != nil && !*p.AutomountServiceAccountToken {
		p.AutomountServiceAccountToken = nil
	}
	if p.TerminationGracePeriodSeconds != nil && *p.TerminationGracePeriodSeconds == 30 {
		p.TerminationGracePeriodSeconds = nil
	}
	if p.EnableServiceLinks != nil && *p.EnableServiceLinks {
		p.EnableServiceLinks = nil
	}
	if p.SecurityContext != nil && reflect.DeepEqual(*p.SecurityContext, corev1.PodSecurityContext{}) {
		p.SecurityContext = nil
	}
	if !reflect.DeepEqual(p, corev1.PodSpec{}) {
		return errors.New("unsupported Pod scheduling, credentials, network or runtime settings")
	}
	return nil
}
