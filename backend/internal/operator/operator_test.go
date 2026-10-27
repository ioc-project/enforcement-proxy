package operator

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const spec = `mediation:
  inbound:
    routes:
    - path: /ask
      mas_id: mas
      source_agent_id: source
      destination_agent_id: dest
      protocol: http
      item_kind: tool_call
      operating_model: blackbox
      upstream_cluster: inbound|8080||
      allow_insecure_local: true
      activity_profile: boundary
  outbound:
    routes: []
`

func release() Release {
	digest := "@sha256:" + strings.Repeat("a", 64)
	return Release{ID: "test-release", IstioVersion: "1.29.0", EnvoyVersion: "1.37.0", ProxyImage: "registry/proxy" + digest, GoImage: "registry/go" + digest, WasmImage: "registry/wasm" + digest, WasmSHA256: strings.Repeat("b", 64), ABIQualified: true}
}
func runtimeValues() map[string]string {
	return map[string]string{"CF_ENFORCEMENT_ADDRESS": "cf:50051", "CF_ENFORCEMENT_ALLOW_PLAINTEXT": "true", "AUDIT_JOURNAL_ADDRESS": "controller:8081", "AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL": "true", "MAX_MEDIATED_BODY_BYTES": "65536", "AUDIT_CAPTURE_MAX_BYTES": "1024", "AUDIT_REDACT_PATTERNS": "[]", "BOUNDARY_ACTIVITY_ENABLED": "true", "BOUNDARY_OTLP_ALLOW_INSECURE_LOCAL": "true", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT": "http://collector:4318/v1/traces"}
}

func fixture(t *testing.T) (*Reconciler, client.Client, *appsv1.Deployment, *unstructured.Unstructured) {
	t.Helper()
	s := runtime.NewScheme()
	_ = corev1.AddToScheme(s)
	_ = appsv1.AddToScheme(s)
	mas := Object(MASGVK, "team", "mas")
	mas.SetUID("mas-uid")
	mas.SetAnnotations(map[string]string{ProfileAnnotation: "trusted"})
	mas.Object["spec"] = map[string]interface{}{"apps": []interface{}{map[string]interface{}{"kubernetesWorkloadName": "agent"}}}
	dep := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "agent", Namespace: "team", UID: "deployment-uid"}, Spec: appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "agent"}}, Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "agent"}, Annotations: map[string]string{"foreign": "keep"}}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: "app:test"}}}}}}
	catalog := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "trusted", Namespace: "operator"}, Data: map[string]string{"agent.sidecar-spec.yaml": spec}}
	cfg := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "runtime", Namespace: "operator"}, Data: runtimeValues()}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(mas, dep, catalog, cfg).WithStatusSubresource(Object(BindingGVK, "", "")).Build()
	r := &Reconciler{Client: c, Config: Config{Namespace: "operator", RuntimeConfigMap: "runtime", Release: release(), AllowInsecureDevelopment: true, TelemetryProvider: "otel"}}
	return r, c, dep, mas
}
func reconcile(t *testing.T, r *Reconciler) {
	t.Helper()
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "team", Name: "mas"}}); err != nil {
		t.Fatal(err)
	}
}

func TestReconcileCopiesProtectedProfileAndIsIdempotent(t *testing.T) {
	r, c, dep, _ := fixture(t)
	reconcile(t, r)
	got := &appsv1.Deployment{}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(dep), got); err != nil {
		t.Fatal(err)
	}
	if got.Spec.Template.Annotations["foreign"] != "keep" || got.Spec.Template.Labels["sidecar.istio.io/inject"] != "true" || len(got.Spec.Template.Spec.InitContainers) != 2 {
		t.Fatalf("bad patch: %+v", got.Spec.Template)
	}
	before, _ := json.Marshal(got.Spec)
	reconcile(t, r)
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(dep), got)
	after, _ := json.Marshal(got.Spec)
	if string(before) != string(after) {
		t.Fatal("reconcile was not idempotent")
	}
	list := &corev1.ConfigMapList{}
	_ = c.List(context.Background(), list, client.InNamespace("team"))
	if len(list.Items) != 1 || list.Items[0].Data["sidecar-spec.yaml"] != spec {
		t.Fatalf("profile changed: %+v", list.Items)
	}
	binding := Object(BindingGVK, "team", BindingName("mas", "agent"))
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	if len(binding.GetOwnerReferences()) != 0 || condition(binding, "Qualified") == "True" {
		t.Fatal("deployment patch falsely qualified")
	}
}

func TestFirstInjectionContainsRuntimeWithoutWaitingForIstiodCache(t *testing.T) {
	r, c, dep, _ := fixture(t)
	dep.Spec.Template.Annotations["proxy.istio.io/config"] = `{"concurrency":2,"proxyMetadata":{"FOREIGN":"keep"}}`
	if err := c.Update(context.Background(), dep); err != nil {
		t.Fatal(err)
	}
	reconcile(t, r)
	got := &appsv1.Deployment{}
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(dep), got)
	var cfg struct {
		Concurrency int               `json:"concurrency"`
		Metadata    map[string]string `json:"proxyMetadata"`
		Stats       struct {
			InclusionRegexps []string `json:"inclusionRegexps"`
		} `json:"proxyStatsMatcher"`
	}
	if err := json.Unmarshal([]byte(got.Spec.Template.Annotations["proxy.istio.io/config"]), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Metadata["CF_ENFORCEMENT_ADDRESS"] != "cf:50051" || cfg.Metadata["BOUNDARY_ACTIVITY_ENABLED"] != "true" || cfg.Metadata["FOREIGN"] != "keep" || cfg.Concurrency != 2 {
		t.Fatalf("injection runtime missing or foreign config lost: %+v", cfg)
	}
	if !contains(cfg.Stats.InclusionRegexps, `.*ioc\.audit_journal.*`) {
		t.Fatal("Istio default stats matcher hides journal qualification metrics")
	}
	if err := removeTemplate(got, BindingName("mas", "agent")); err != nil {
		t.Fatal(err)
	}
	if got.Spec.Template.Annotations["proxy.istio.io/config"] != `{"concurrency":2,"proxyMetadata":{"FOREIGN":"keep"}}` {
		t.Fatal("de-adoption did not restore the original proxy config")
	}
}

func TestInvalidProfileNeverPatchesDeployment(t *testing.T) {
	r, c, dep, _ := fixture(t)
	profile := &corev1.ConfigMap{}
	_ = c.Get(context.Background(), types.NamespacedName{Namespace: "operator", Name: "trusted"}, profile)
	profile.Data["agent.sidecar-spec.yaml"] = "mediation: {}"
	_ = c.Update(context.Background(), profile)
	// A valid same-named tenant ConfigMap must not substitute for the protected one.
	_ = c.Create(context.Background(), &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "trusted", Namespace: "team"}, Data: map[string]string{"agent.sidecar-spec.yaml": spec}})
	reconcile(t, r)
	got := &appsv1.Deployment{}
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(dep), got)
	if len(got.Spec.Template.Spec.InitContainers) != 0 {
		t.Fatal("invalid catalog patched workload")
	}
}

func TestUnqualifiedReleaseAndInsecureDefaultRefuseAdoption(t *testing.T) {
	for _, kind := range []string{"abi", "plaintext"} {
		t.Run(kind, func(t *testing.T) {
			r, c, dep, _ := fixture(t)
			if kind == "abi" {
				r.Config.Release.ABIQualified = false
			} else {
				r.Config.AllowInsecureDevelopment = false
			}
			reconcile(t, r)
			got := &appsv1.Deployment{}
			_ = c.Get(context.Background(), client.ObjectKeyFromObject(dep), got)
			if len(got.Spec.Template.Spec.InitContainers) != 0 {
				t.Fatal("invalid prerequisites patched workload")
			}
		})
	}
}

func TestOrphanRetainsAdoptionAndHashAuthorizedDeAdoptPreservesForeignFields(t *testing.T) {
	r, c, dep, mas := fixture(t)
	reconcile(t, r)
	b := Object(BindingGVK, "team", BindingName("mas", "agent"))
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(b), b)
	_ = c.Delete(context.Background(), mas)
	reconcile(t, r)
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(b), b)
	if condition(b, "Qualified") != "False" {
		t.Fatalf("orphan condition missing or qualified: %+v", b.Object)
	}
	b.SetAnnotations(map[string]string{DeAdoptAnnotation: "stale"})
	_ = c.Update(context.Background(), b)
	reconcile(t, r)
	got := &appsv1.Deployment{}
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(dep), got)
	if len(got.Spec.Template.Spec.InitContainers) != 2 {
		t.Fatal("stale hash removed mediation")
	}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(b), b); err != nil {
		t.Fatal(err)
	}
	hash, _, _ := unstructured.NestedString(b.Object, "spec", "configurationHash")
	b.SetAnnotations(map[string]string{DeAdoptAnnotation: hash})
	if err := c.Update(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	reconcile(t, r)
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(dep), got)
	if len(got.Spec.Template.Spec.InitContainers) != 0 || got.Spec.Template.Annotations["foreign"] != "keep" {
		t.Fatal("cleanup did not preserve unrelated fields")
	}
}
