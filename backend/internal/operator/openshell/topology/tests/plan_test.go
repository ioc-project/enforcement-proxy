// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package topology_test

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	openruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/runtime"
	topology "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/topology"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	optest "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/operator"
)

func TestOpenShellKubeTopologyCanonicalRoutes(t *testing.T) {
	r, source, ids := openShellTopologyFixture(t)
	plan, err := r.Build(context.Background(), source, ids, map[string]string{"policy": "one"}, "binding")
	if err != nil {
		t.Fatal(err)
	}
	w := plan.Workloads["agent"]
	if w.Deployment.UID != "agent-uid" || w.Identity.AgentID != "canonical-agent" || w.Environment["MAS_ID"] != "canonical-mas" || w.Environment["AGENT_ID"] != "canonical-agent" {
		t.Fatal("canonical provenance lost")
	}
	if len(w.Routes) != 7 || len(w.Telemetry) != 3 || len(plan.Tunnels) != 3 {
		t.Fatalf("routes=%d telemetry=%d tunnels=%d", len(w.Routes), len(w.Telemetry), len(plan.Tunnels))
	}
	for _, route := range w.Routes {
		if route.Protocol != "llm" && route.Host != "binding-client.team.svc.cluster.local" {
			t.Fatal("route not tunneled")
		}
		if route.Protocol == "llm" && route.DestinationAgentID != "canonical-provider" {
			t.Fatal("provider identity inferred")
		}
	}
	again, err := r.Build(context.Background(), source, ids, map[string]string{"policy": "one"}, "binding")
	if err != nil || again.Generation != plan.Generation {
		t.Fatal("unstable generation", err)
	}
	changed, err := r.Build(context.Background(), source, ids, map[string]string{"policy": "two"}, "binding")
	if err != nil || changed.Generation == plan.Generation {
		t.Fatal("runtime policy missing from generation", err)
	}
}

func TestOpenShellKubeTopologyEnvironmentAndDependencyDrift(t *testing.T) {
	r, source, ids := openShellTopologyFixture(t)
	ctx := context.Background()
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "settings", Namespace: "team", UID: "settings-uid"}, Data: map[string]string{"FIRST": "one", "SECOND": "$(FIRST)-two", "MAS_ID": "foreign"}}
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "private", Namespace: "team", UID: "private-uid"}, Data: map[string][]byte{"TOKEN": []byte("secret-sentinel")}}
	_ = r.Create(ctx, cm)
	_ = r.Create(ctx, secret)
	dep := &appsv1.Deployment{}
	_ = r.Get(ctx, types.NamespacedName{Namespace: "team", Name: "peer"}, dep)
	dep.Spec.Template.Spec.Containers[0].EnvFrom = []corev1.EnvFromSource{{ConfigMapRef: &corev1.ConfigMapEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: "settings"}}}, {SecretRef: &corev1.SecretEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: "private"}}}}
	dep.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "THIRD", Value: "$(FIRST)-$(SECOND)-$$(FIRST)"}}
	_ = r.Update(ctx, dep)
	plan, err := r.Build(ctx, source, ids, nil, "binding")
	if err != nil {
		t.Fatal(err)
	}
	env := plan.Workloads["peer"].Environment
	if env["THIRD"] != "one-$(FIRST)-two-$(FIRST)" || env["TOKEN"] != "secret-sentinel" || env["MAS_ID"] != "canonical-mas" {
		t.Fatal("environment precedence or expansion lost")
	}
	raw, _ := json.Marshal(plan)
	if strings.Contains(string(raw), "secret-sentinel") {
		t.Fatal("private environment serialized")
	}
	secret.Data["TOKEN"] = []byte("rotated")
	_ = r.Update(ctx, secret)
	next, err := r.Build(ctx, source, ids, nil, "binding")
	if err != nil || next.Generation == plan.Generation {
		t.Fatal("secret drift missing", err)
	}
}

func TestOpenShellKubeTopologyRejectsUnsupportedSemantics(t *testing.T) {
	for _, mutate := range []func(*appsv1.Deployment){
		func(d *appsv1.Deployment) { d.Spec.Template.Spec.Volumes = []corev1.Volume{{Name: "state"}} },
		func(d *appsv1.Deployment) { d.Spec.Template.Spec.HostNetwork = true },
		func(d *appsv1.Deployment) { d.Spec.Template.Spec.Containers[0].Image = "example:latest" },
		func(d *appsv1.Deployment) { d.Spec.Template.Spec.Containers[0].ReadinessProbe = nil },
		func(d *appsv1.Deployment) { d.Spec.Template.Spec.Containers[0].WorkingDir = "/custom" },
		func(d *appsv1.Deployment) { d.Spec.Template.Spec.Containers[0].ReadinessProbe.TimeoutSeconds = 5 },
		func(d *appsv1.Deployment) {
			d.Spec.Template.Annotations = map[string]string{"sidecar.istio.io/inject": "true"}
		},
		func(d *appsv1.Deployment) { d.Spec.Template.Spec.NodeSelector = map[string]string{"zone": "custom"} },
		func(d *appsv1.Deployment) {
			d.Spec.Template.Spec.Containers[0].SecurityContext = &corev1.SecurityContext{Privileged: boolPointer(true)}
		},
		func(d *appsv1.Deployment) { d.Spec.Replicas = openShellTestInt32(65) },
	} {
		r, source, ids := openShellTopologyFixture(t)
		dep := &appsv1.Deployment{}
		_ = r.Get(context.Background(), types.NamespacedName{Namespace: "team", Name: "peer"}, dep)
		mutate(dep)
		_ = r.Update(context.Background(), dep)
		if _, err := r.Build(context.Background(), source, ids, nil, "binding"); err == nil {
			t.Fatal("unsupported deployment accepted")
		}
	}
}

func TestOpenShellKubeTopologyRejectsForeignEndpoint(t *testing.T) {
	r, source, ids := openShellTopologyFixture(t)
	port := int32(8080)
	protocol := corev1.ProtocolTCP
	name := "http"
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "foreign", Namespace: "team", UID: "foreign-uid", Labels: map[string]string{"app": "peer"}}, Status: corev1.PodStatus{PodIPs: []corev1.PodIP{{IP: "10.1.1.2"}}}}
	_ = r.Create(context.Background(), pod)
	slice := &discoveryv1.EndpointSlice{ObjectMeta: metav1.ObjectMeta{Name: "peer", Namespace: "team", Labels: map[string]string{discoveryv1.LabelServiceName: "peer"}}, AddressType: discoveryv1.AddressTypeIPv4, Ports: []discoveryv1.EndpointPort{{Name: &name, Port: &port, Protocol: &protocol}}, Endpoints: []discoveryv1.Endpoint{{Addresses: []string{"10.1.1.2"}, TargetRef: &corev1.ObjectReference{Kind: "Pod", Namespace: "team", Name: "foreign", UID: "foreign-uid"}}}}
	_ = r.Create(context.Background(), slice)
	if _, err := r.Build(context.Background(), source, ids, nil, "binding"); err == nil {
		t.Fatal("foreign endpoint accepted")
	}
}

func openShellTestInt32(v int32) *int32 { return &v }

func openShellAdoptedTopologyFixture(t *testing.T) (*testBuilder, *corev1.ConfigMap, reconciler.IdentityConfig, topology.Plan, *unstructured.Unstructured) {
	t.Helper()
	r, source, ids := openShellTopologyFixture(t)
	ctx := context.Background()
	initial, err := r.Build(ctx, source, ids, nil, "binding")
	if err != nil {
		t.Fatal(err)
	}
	for name, workload := range initial.Workloads {
		if workload.Deployment.Annotations != nil {
			t.Fatalf("source fixture %s must start with nil metadata annotations", name)
		}
	}
	binding := kube.Object(kube.BindingGVK, "team", "binding")
	binding.SetUID("binding-uid")
	if err := r.Create(ctx, binding); err != nil {
		t.Fatal(err)
	}
	receipt, err := json.Marshal(openruntime.NewReceipt(binding, initial))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "binding-receipt", Namespace: "team", UID: "receipt-uid", Labels: map[string]string{kube.OwnerLabel: "binding"}, Annotations: map[string]string{topology.BindingUIDAnnotation: "binding-uid"}}, Data: map[string][]byte{"receipt.json": receipt}}); err != nil {
		t.Fatal(err)
	}
	clientDep := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "binding-client", Namespace: "team", UID: "client-uid", Labels: map[string]string{kube.OwnerLabel: "binding"}, Annotations: map[string]string{topology.BindingUIDAnnotation: "binding-uid"}}, Spec: appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: topology.ClientSelector("binding")}, Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: topology.ClientSelector("binding")}}}}
	if err := r.Create(ctx, clientDep); err != nil {
		t.Fatal(err)
	}
	for name, original := range initial.Services {
		raw, _ := json.Marshal(original)
		ledger := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: topology.ServiceLedgerName("binding", original.UID), Namespace: "team", UID: types.UID(name + "-ledger"), Labels: map[string]string{kube.OwnerLabel: "binding"}, Annotations: map[string]string{topology.BindingUIDAnnotation: "binding-uid"}}, Immutable: boolPointer(true), Data: map[string]string{"service.json": string(raw)}}
		if err := r.Create(ctx, ledger); err != nil {
			t.Fatal(err)
		}
		actual := original.DeepCopy()
		actual.Annotations = map[string]string{topology.ServiceLedgerAnnotation: ledger.Name}
		actual.Spec.Selector = topology.ClientSelector("binding")
		for i, port := range actual.Spec.Ports {
			actual.Spec.Ports[i].TargetPort = intstr.FromInt(initial.Tunnels[name+":"+strconv.Itoa(int(port.Port))].LocalPort)
		}
		if err := r.Update(ctx, actual); err != nil {
			t.Fatal(err)
		}
	}
	if err := (&openruntime.Runtime{Client: r, Config: r.Config}).StopOriginals(ctx, binding, initial); err != nil {
		t.Fatal(err)
	}
	return r, source, ids, initial, binding
}

func TestOpenShellKubeTopologyProtectedAdoptionAndDesiredReplicas(t *testing.T) {
	r, source, ids, initial, _ := openShellAdoptedTopologyFixture(t)
	ctx := context.Background()
	adopted, err := r.Build(ctx, source, ids, nil, "binding")
	if err != nil {
		t.Fatal(err)
	}
	if adopted.Generation != initial.Generation {
		t.Fatal("owned adoption changed source generation")
	}
	if adopted.Workloads["agent"].Replicas != 1 || *adopted.Workloads["agent"].Deployment.Spec.Replicas != 0 {
		t.Fatal("lost original source or desired replicas")
	}
	dep := &appsv1.Deployment{}
	_ = r.Get(ctx, types.NamespacedName{Namespace: "team", Name: "agent"}, dep)
	dep.Spec.Replicas = openShellTestInt32(2)
	_ = r.Update(ctx, dep)
	scaled, err := r.Build(ctx, source, ids, nil, "binding")
	if err != nil || scaled.Workloads["agent"].Replicas != 2 || scaled.Generation == adopted.Generation {
		t.Fatal("positive owner scaling was lost", err)
	}
	service := &corev1.Service{}
	_ = r.Get(ctx, types.NamespacedName{Namespace: "team", Name: "peer"}, service)
	service.Spec.Ports[0].TargetPort = intstr.FromInt(22222)
	_ = r.Update(ctx, service)
	if _, err := r.Build(ctx, source, ids, nil, "binding"); err == nil {
		t.Fatal("mutated routed Service accepted")
	}
}

func TestOpenShellKubeTopologyPlansNewMappingFromProtectedOldRouting(t *testing.T) {
	for _, change := range []string{"add-earlier-service", "remove-earlier-service", "missing-receipt", "corrupt-old-port"} {
		t.Run(change, func(t *testing.T) {
			r, source, ids, initial, _ := openShellAdoptedTopologyFixture(t)
			ctx := context.Background()
			switch change {
			case "add-earlier-service":
				original := initial.Services["peer"]
				service := original.DeepCopy()
				service.Name = "aaa"
				service.UID = "aaa-uid"
				service.ResourceVersion = ""
				if err := r.Create(ctx, service); err != nil {
					t.Fatal(err)
				}
			case "remove-earlier-service":
				service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "agent", Namespace: "team"}}
				if err := r.Delete(ctx, service); err != nil {
					t.Fatal(err)
				}
			case "missing-receipt":
				if err := r.Delete(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "binding-receipt", Namespace: "team"}}); err != nil {
					t.Fatal(err)
				}
			case "corrupt-old-port":
				service := &corev1.Service{}
				if err := r.Get(ctx, client.ObjectKey{Namespace: "team", Name: "peer"}, service); err != nil {
					t.Fatal(err)
				}
				service.Spec.Ports[0].TargetPort = intstr.FromInt(22222)
				if err := r.Update(ctx, service); err != nil {
					t.Fatal(err)
				}
			}
			plan, err := r.Build(ctx, source, ids, nil, "binding")
			if change == "missing-receipt" || change == "corrupt-old-port" {
				if err == nil {
					t.Fatal("unprotected current routing was accepted")
				}
				return
			}
			if err != nil {
				t.Fatal("old protected mapping prevented source rebuild", err)
			}
			if plan.Generation == initial.Generation || plan.Tunnels["peer:80"].LocalPort != initial.Tunnels["peer:80"].LocalPort {
				t.Fatal("desired mapping did not preserve retained Service assignments")
			}
			if change == "add-earlier-service" && plan.Tunnels["aaa:80"].LocalPort <= initial.Tunnels["tool:80"].LocalPort {
				t.Fatal("new Service reused an old reserved port")
			}
		})
	}
}

func TestOpenShellKubeTopologyReturnsRemovedOwnedServicesForDrain(t *testing.T) {
	r, source, ids, initial, _ := openShellAdoptedTopologyFixture(t)
	ctx := context.Background()
	ids.Workloads = append(ids.Workloads[:1], ids.Workloads[2:]...)
	dep := &appsv1.Deployment{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: "team", Name: "agent"}, dep); err != nil {
		t.Fatal(err)
	}
	dep.Spec.Template.Spec.Containers[0].Env = append(dep.Spec.Template.Spec.Containers[0].Env, corev1.EnvVar{Name: "A2A_HTTP_URLS", Value: ""})
	if err := r.Update(ctx, dep); err != nil {
		t.Fatal(err)
	}
	plan, err := r.Build(ctx, source, ids, nil, "binding")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := plan.Tunnels["peer:80"]; ok {
		t.Fatal("removed owner retained an active tunnel")
	}
	if plan.RetiredServices["peer"].UID != initial.Services["peer"].UID {
		t.Fatal("removed owner Service unavailable for scoped drain")
	}
}

func TestOpenShellKubeTopologyRejectsEnvironmentBeforeQuiescing(t *testing.T) {
	for _, entry := range []corev1.EnvVar{
		{Name: "TOKEN", Value: "private\nvalue"},
		{Name: "TOKEN", Value: "private\rvalue"},
		{Name: "TOKEN", Value: strings.Repeat("x", 8193)},
		{Name: "INVALID-NAME", Value: "private"},
		{Name: "OPENSHELL_LOG_LEVEL", Value: "private"},
	} {
		t.Run(entry.Name+strconv.Itoa(len(entry.Value)), func(t *testing.T) {
			r, source, ids := openShellTopologyFixture(t)
			ctx := context.Background()
			dep := &appsv1.Deployment{}
			key := client.ObjectKey{Namespace: "team", Name: "agent"}
			if err := r.Get(ctx, key, dep); err != nil {
				t.Fatal(err)
			}
			dep.Spec.Template.Spec.Containers[0].Env = append(dep.Spec.Template.Spec.Containers[0].Env, entry)
			if err := r.Update(ctx, dep); err != nil {
				t.Fatal(err)
			}
			_, err := r.Build(ctx, source, ids, nil, "binding")
			if err == nil {
				t.Fatal("native-incompatible environment was accepted")
			}
			if strings.Contains(err.Error(), "private") {
				t.Fatal("environment leaked into diagnostic")
			}
			if err := r.Get(ctx, key, dep); err != nil {
				t.Fatal(err)
			}
			if *dep.Spec.Replicas != 1 || dep.Annotations[topology.BindingAnnotation] != "" {
				t.Fatal("planning mutated the source")
			}
		})
	}
}

func TestOpenShellKubeTopologyExpandsArgvAfterConnectionRewrite(t *testing.T) {
	r, source, ids := openShellTopologyFixture(t)
	ctx := context.Background()
	dep := &appsv1.Deployment{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: "team", Name: "agent"}, dep); err != nil {
		t.Fatal(err)
	}
	dep.Spec.Template.Spec.Containers[0].Args = []string{"--mcp", "$(MCP_SERVER_URL)", "--peers", "$(A2A_HTTP_URLS)"}
	if err := r.Update(ctx, dep); err != nil {
		t.Fatal(err)
	}
	plan, err := r.Build(ctx, source, ids, nil, "binding")
	if err != nil {
		t.Fatal(err)
	}
	w := plan.Workloads["agent"]
	if w.Argv[2] != w.Environment["MCP_SERVER_URL"] || w.Argv[4] != w.Environment["A2A_HTTP_URLS"] || !strings.Contains(w.Argv[2], "binding-client.team.svc") {
		t.Fatal("argv uses pre-migration connection addresses")
	}
}

func TestOpenShellKubeTopologyIgnoresServiceManagedMetadataInGeneration(t *testing.T) {
	r, source, ids := openShellTopologyFixture(t)
	ctx := context.Background()
	initial, err := r.Build(ctx, source, ids, nil, "binding")
	if err != nil {
		t.Fatal(err)
	}
	original := initial.Services["peer"]
	service := original.DeepCopy()
	service.TypeMeta = metav1.TypeMeta{APIVersion: "v1", Kind: "Service"}
	// Field ownership is generated by the API, not accepted from Update metadata.
	if err := r.Patch(ctx, service, client.Apply, client.FieldOwner("api-defaulting")); err != nil {
		t.Fatal(err)
	}
	plan, err := r.Build(ctx, source, ids, nil, "binding")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Generation != initial.Generation {
		t.Fatal("managed Service metadata changed desired generation")
	}
	if plan.Services["peer"].ResourceVersion == initial.Services["peer"].ResourceVersion || len(plan.Services["peer"].ManagedFields) == 0 {
		t.Fatalf("normalization discarded original native Service for ledger publication: resourceVersion=%q previous=%q managedFields=%d updatedFields=%d", plan.Services["peer"].ResourceVersion, initial.Services["peer"].ResourceVersion, len(plan.Services["peer"].ManagedFields), len(service.ManagedFields))
	}
}

func TestOpenShellKubeTopologyEndpointUIDAndAddressProvenance(t *testing.T) {
	for _, test := range []string{"valid", "wrong-address", "wrong-pod-uid", "wrong-service-uid", "wrong-owner"} {
		t.Run(test, func(t *testing.T) {
			r, source, ids := openShellTopologyFixture(t)
			ctx := context.Background()
			controller := true
			rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "peer-rs", Namespace: "team", UID: "rs-uid", OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "Deployment", Name: "peer", UID: "peer-uid", Controller: &controller}}}}
			pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "peer-pod", Namespace: "team", UID: "pod-uid", Labels: map[string]string{"app": "peer"}, OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "ReplicaSet", Name: "peer-rs", UID: "rs-uid", Controller: &controller}}}, Status: corev1.PodStatus{PodIPs: []corev1.PodIP{{IP: "10.1.1.2"}}}}
			name, protocol, port := "http", corev1.ProtocolTCP, int32(8080)
			slice := &discoveryv1.EndpointSlice{ObjectMeta: metav1.ObjectMeta{Name: "peer-endpoints", Namespace: "team", UID: "slice-uid", Labels: map[string]string{discoveryv1.LabelServiceName: "peer"}, OwnerReferences: []metav1.OwnerReference{{APIVersion: "v1", Kind: "Service", Name: "peer", UID: "peer-svc", Controller: &controller}}}, AddressType: discoveryv1.AddressTypeIPv4, Ports: []discoveryv1.EndpointPort{{Name: &name, Protocol: &protocol, Port: &port}}, Endpoints: []discoveryv1.Endpoint{{Addresses: []string{"10.1.1.2"}, TargetRef: &corev1.ObjectReference{Kind: "Pod", Namespace: "team", Name: "peer-pod", UID: "pod-uid"}}}}
			switch test {
			case "wrong-address":
				slice.Endpoints[0].Addresses = []string{"10.1.1.3"}
			case "wrong-pod-uid":
				slice.Endpoints[0].TargetRef.UID = "replaced"
			case "wrong-service-uid":
				slice.OwnerReferences[0].UID = "replaced"
			case "wrong-owner":
				rs.OwnerReferences[0].UID = "other-deployment"
			}
			for _, object := range []client.Object{rs, pod, slice} {
				if err := r.Create(ctx, object); err != nil {
					t.Fatal(err)
				}
			}
			_, err := r.Build(ctx, source, ids, nil, "binding")
			if (err == nil) != (test == "valid") {
				t.Fatalf("unexpected result %v", err)
			}
		})
	}
}

func TestOpenShellKubeTopologyRouteAdmissionRejectsAmbiguity(t *testing.T) {
	for _, entry := range []corev1.EnvVar{
		{Name: "A2A_HTTP_URLS", Value: `{"peer":"http://peer:80","peer":"http://peer:80"}`},
		{Name: "A2A_HTTP_URLS", Value: `{"peer":"http://foreign:80"}`},
		{Name: "OPENAI_BASE_URL", Value: "https://user:secret-sentinel@api.example/v1"},
		{Name: "OTEL_EXPORTER_OTLP_PROTOCOL", Value: "grpc"},
		{Name: "MCP_CONTROL_URL", Value: "http://tool:80/other"},
	} {
		r, source, ids := openShellTopologyFixture(t)
		ctx := context.Background()
		dep := &appsv1.Deployment{}
		_ = r.Get(ctx, types.NamespacedName{Namespace: "team", Name: "agent"}, dep)
		dep.Spec.Template.Spec.Containers[0].Env = append(dep.Spec.Template.Spec.Containers[0].Env, entry)
		_ = r.Update(ctx, dep)
		_, err := r.Build(ctx, source, ids, nil, "binding")
		if err == nil {
			t.Fatal("unsupported route accepted", entry.Name)
		}
		if strings.Contains(err.Error(), "secret-sentinel") {
			t.Fatal("credential leaked in route diagnostic")
		}
	}
}

type testBuilder struct {
	*topology.Builder
	client.Client
}

func boolPointer(v bool) *bool { return &v }

func openShellTopologyFixture(t *testing.T) (*testBuilder, *corev1.ConfigMap, reconciler.IdentityConfig) {
	c, cfg, source, ids := optest.TopologyFixture(t)
	return &testBuilder{Builder: &topology.Builder{Reader: c, Config: cfg}, Client: c}, source, ids
}

func TestOpenShellStoppedSourceRequiresExplicitNativeReplicaIntent(t *testing.T) {
	for _, tc := range []struct {
		name, desired, bindingUID string
		allowed                   bool
	}{
		{"staged desired native process", "1", "", true},
		{"ordinary scaled down workload", "", "", false},
		{"invalid desired count", "0", "", false},
		{"too many desired replicas", "65", "", false},
		{"unowned source claiming binding UID", "1", "foreign-binding-uid", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, source, ids := openShellTopologyFixture(t)
			ctx := context.Background()
			dep := &appsv1.Deployment{}
			if err := r.Get(ctx, client.ObjectKey{Namespace: "team", Name: "agent"}, dep); err != nil {
				t.Fatal(err)
			}
			zero := int32(0)
			dep.Spec.Replicas = &zero
			if dep.Annotations == nil {
				dep.Annotations = map[string]string{}
			}
			if tc.desired != "" {
				dep.Annotations[topology.ReplicasAnnotation] = tc.desired
			}
			if tc.bindingUID != "" {
				dep.Annotations[topology.BindingUIDAnnotation] = tc.bindingUID
			}
			if err := r.Update(ctx, dep); err != nil {
				t.Fatal(err)
			}
			plan, err := r.Build(ctx, source, ids, nil, "binding")
			if (err == nil) != tc.allowed {
				t.Fatalf("allowed=%v err=%v", tc.allowed, err)
			}
			if tc.allowed && (plan.Workloads["agent"].Replicas != 1 || *plan.Workloads["agent"].Deployment.Spec.Replicas != 0) {
				t.Fatal("staged native intent changed source scale")
			}
			current := &appsv1.Deployment{}
			if err := r.Get(ctx, client.ObjectKeyFromObject(dep), current); err != nil {
				t.Fatal(err)
			}
			if current.Spec.Replicas == nil || *current.Spec.Replicas != 0 {
				t.Fatal("read-only topology started source process")
			}
		})
	}
}
