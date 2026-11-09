// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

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
	dep := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "agent", Namespace: "team", UID: "deployment-uid"}, Spec: appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "agent"}}, Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "agent"}, Annotations: map[string]string{"foreign": "keep"}}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: "app:test"}}}}}}
	cfg := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "runtime", Namespace: "operator"}, Data: runtimeValues()}
	c := fake.NewClientBuilder().WithScheme(s).
		WithObjects(dep, cfg).WithStatusSubresource(Object(BindingGVK, "", "")).Build()
	r := &Reconciler{Client: c, Config: Config{Namespace: "operator", RuntimeConfigMap: "runtime", Release: release(), AllowInsecureDevelopment: true, TelemetryProvider: "otel"}}
	return r, c, dep, nil
}

func TestFirstInjectionContainsRuntimeWithoutWaitingForIstiodCache(t *testing.T) {
	r, c, dep, source := canonicalInputFixture(t)
	dep.Spec.Template.Annotations["proxy.istio.io/config"] = `{"concurrency":2,"proxyMetadata":{"FOREIGN":"keep"}}`
	if err := c.Update(context.Background(), dep); err != nil {
		t.Fatal(err)
	}
	canonicalReconcile(t, r, source.Name)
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
	if err := removeTemplate(got, BindingName(source.Name, "agent")); err != nil {
		t.Fatal(err)
	}
	if got.Spec.Template.Annotations["proxy.istio.io/config"] != `{"concurrency":2,"proxyMetadata":{"FOREIGN":"keep"}}` {
		t.Fatal("de-adoption did not restore the original proxy config")
	}
}

func TestAPIDefaultsDoNotBreakReconciliationOrCleanup(t *testing.T) {
	_, c, dep, source := canonicalStageFixture(t)
	got := &appsv1.Deployment{}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(dep), got); err != nil {
		t.Fatal(err)
	}
	for i := range got.Spec.Template.Spec.InitContainers {
		got.Spec.Template.Spec.InitContainers[i].TerminationMessagePath = corev1.TerminationMessagePathDefault
		got.Spec.Template.Spec.InitContainers[i].TerminationMessagePolicy = corev1.TerminationMessageReadFile
	}
	mode := int32(0644)
	for i := range got.Spec.Template.Spec.Volumes {
		if v := got.Spec.Template.Spec.Volumes[i].ConfigMap; v != nil {
			v.DefaultMode = &mode
		}
		if v := got.Spec.Template.Spec.Volumes[i].DownwardAPI; v != nil {
			v.DefaultMode = &mode
		}
		if v := got.Spec.Template.Spec.Volumes[i].Secret; v != nil {
			v.DefaultMode = &mode
		}
	}
	if err := c.Update(context.Background(), got); err != nil {
		t.Fatal(err)
	}
	if err := patchTemplate(got, BindingName(source.Name, "agent"), "new-hash", BindingName(source.Name, "agent")+"-profile", "", release(), runtimeValues()); err != nil {
		t.Fatalf("API defaults broke update: %v", err)
	}
	if err := removeTemplate(got, BindingName(source.Name, "agent")); err != nil {
		t.Fatalf("API defaults broke cleanup: %v", err)
	}
}

func TestReconcileRestoresOwnedProfileAfterDataIsRemoved(t *testing.T) {
	r, c, _, source := canonicalStageFixture(t)
	cm := &corev1.ConfigMap{}
	key := types.NamespacedName{Namespace: "team", Name: BindingName(source.Name, "agent") + "-profile"}
	if err := c.Get(context.Background(), key, cm); err != nil {
		t.Fatal(err)
	}
	cm.Data = nil
	if err := c.Update(context.Background(), cm); err != nil {
		t.Fatal(err)
	}
	canonicalReconcile(t, r, source.Name)
	if err := c.Get(context.Background(), key, cm); err != nil {
		t.Fatal(err)
	}
	if cm.Data["sidecar-spec.yaml"] == "" || !strings.Contains(cm.Data["sidecar-spec.yaml"], "canonical-provider") {
		t.Fatal("owned profile was not restored")
	}
}

type qualificationProbe struct{}

func (qualificationProbe) Check(context.Context, corev1.Pod, Release) (bool, bool, error) {
	return true, true, nil
}

func TestQualificationRequiresDesiredReplicaAndPodCounts(t *testing.T) {
	one, three, zero := int32(1), int32(3), int32(0)
	for _, tt := range []struct {
		name     string
		desired  *int32
		replicas int32
		pods     int
		observed int64
		want     bool
	}{
		{name: "partial scale up", desired: &three, replicas: 1, pods: 1, observed: 2},
		{name: "missing pods", desired: &three, replicas: 3, pods: 1, observed: 2},
		{name: "unobserved generation", desired: &one, replicas: 1, pods: 1, observed: 1},
		{name: "default one", replicas: 1, pods: 1, observed: 2, want: true},
		{name: "complete three", desired: &three, replicas: 3, pods: 3, observed: 2, want: true},
		{name: "scaled to zero", desired: &zero, observed: 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, c, dep, _ := fixture(t)
			r.Probe = qualificationProbe{}
			if err := c.Create(context.Background(), &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "team", Name: "binding-profile"}}); err != nil {
				t.Fatal(err)
			}
			dep.Generation = 2
			dep.Spec.Replicas = tt.desired
			dep.Status = appsv1.DeploymentStatus{ObservedGeneration: tt.observed, Replicas: tt.replicas, UpdatedReplicas: tt.replicas, ReadyReplicas: tt.replicas}
			for i := 0; i < tt.pods; i++ {
				pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "team", Name: fmt.Sprintf("agent-%d", i), Labels: map[string]string{ownerLabel: "binding"}, Annotations: map[string]string{hashAnnotation: "hash"}}, Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}
				if err := c.Create(context.Background(), pod); err != nil {
					t.Fatal(err)
				}
			}
			ready, journal, err := r.qualify(context.Background(), dep, "binding", "hash")
			if err != nil || (ready && journal) != tt.want {
				t.Fatalf("qualification = %v, %v, %v; want %v", ready, journal, err, tt.want)
			}
		})
	}
}

func TestSelectedReleaseBundleUpdatesAndInvalidBundleFailsClosed(t *testing.T) {
	ctx := context.Background()
	r, c, dep, source := canonicalInputFixture(t)
	r.Config.ReleaseBundleConfigMap = "selected-release"
	bundle := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "selected-release", Namespace: "operator"}}
	setBundle := func(value Release) {
		t.Helper()
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		bundle.Data = map[string]string{"bundle.json": string(raw)}
	}
	setBundle(release())
	if err := c.Create(ctx, bundle); err != nil {
		t.Fatal(err)
	}
	canonicalReconcile(t, r, source.Name)
	got := &appsv1.Deployment{}
	if err := c.Get(ctx, client.ObjectKeyFromObject(dep), got); err != nil {
		t.Fatal(err)
	}
	originalHash := got.Spec.Template.Annotations[hashAnnotation]
	next := release()
	next.ID = "next-release"
	next.ProxyImage = "registry/proxy@sha256:" + strings.Repeat("c", 64)
	setBundle(next)
	if err := c.Update(ctx, bundle); err != nil {
		t.Fatal(err)
	}
	canonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(dep), got); err != nil {
		t.Fatal(err)
	}
	if got.Spec.Template.Annotations[hashAnnotation] == originalHash || got.Spec.Template.Annotations["sidecar.istio.io/proxyImage"] != next.ProxyImage {
		t.Fatal("same-named release update did not roll workload to the selected bundle")
	}
	if r.Config.Release.ID != "test-release" {
		t.Fatal("reconciliation mutated shared release configuration")
	}
	before := got.Spec.DeepCopy()
	bundle.Data["bundle.json"] = `{"abiQualified": false}`
	if err := c.Update(ctx, bundle); err != nil {
		t.Fatal(err)
	}
	canonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(dep), got); err != nil {
		t.Fatal(err)
	}
	b := Object(BindingGVK, "team", BindingName(source.Name, "agent"))
	if err := c.Get(ctx, client.ObjectKeyFromObject(b), b); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, &got.Spec) || condition(b, "Qualified") != "False" || condition(b, "ProfileResolved") != "False" {
		t.Fatal("invalid selected bundle did not fail closed")
	}
}

// This regression catches discarded validation context and accidental disclosure
// of user-controlled values through binding conditions or warning events.

func TestLocalPodProtectionRejectsMissingContainersAndHostNetwork(t *testing.T) {
	pod := corev1.Pod{}
	if err := validateLocalPodProtection(pod); err == nil {
		t.Fatal("empty Pod accepted")
	}
	pod.Spec.HostNetwork = true
	if err := validateLocalPodProtection(pod); err == nil {
		t.Fatal("hostNetwork accepted")
	}
}

func TestUpsertProjectsLocalBindingData(t *testing.T) {
	r, c, _, _ := fixture(t)
	ctx := context.Background()
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "binding-profile", Namespace: "team", Labels: map[string]string{ownerLabel: "binding"}}, Data: map[string]string{"sidecar-spec.yaml": "unchanged", "local-workload.json": "empty"}}
	if err := r.upsert(ctx, cm, "binding"); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"approved", "revoked"} {
		cm.Data["local-workload.json"] = value
		if err := r.upsert(ctx, cm, "binding"); err != nil {
			t.Fatal(err)
		}
		got := &corev1.ConfigMap{}
		if err := c.Get(ctx, client.ObjectKeyFromObject(cm), got); err != nil {
			t.Fatal(err)
		}
		if got.Data["local-workload.json"] != value {
			t.Fatal("approval change was not projected")
		}
	}
}

func TestProtectedVolumeAliasesCompareReferencedObjects(t *testing.T) {
	protected := corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: "profile"}}}
	projected := corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{Sources: []corev1.VolumeProjection{{ConfigMap: &corev1.ConfigMapProjection{LocalObjectReference: corev1.LocalObjectReference{Name: "profile"}, Items: []corev1.KeyToPath{{Key: "secret", Path: "x"}}}}}}}
	if !sharesCredentialSource(protected, projected) {
		t.Fatal("projection alias missed")
	}
	if sharesCredentialSource(corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}, corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}) {
		t.Fatal("independent emptyDirs conflated")
	}
}

func TestAdmittedLocalArtifactsRejectAdmissionRewrites(t *testing.T) {
	r, c, dep, pod, _ := canonicalPodFixture(t)
	ctx := context.Background()
	if err := c.Get(ctx, types.NamespacedName{Namespace: "team", Name: "agent"}, dep); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, types.NamespacedName{Namespace: "team", Name: pod.Name}, pod); err != nil {
		t.Fatal(err)
	}
	if err := validateAdmittedLocalArtifacts(*pod, dep, r.Config.Release); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*corev1.Pod){
		"identity field": func(p *corev1.Pod) {
			for i := range p.Spec.Volumes {
				if p.Spec.Volumes[i].Name == "ioc-pod" {
					p.Spec.Volumes[i].DownwardAPI.Items[1].FieldRef.FieldPath = "metadata.name"
				}
			}
		},
		"identity file path": func(p *corev1.Pod) {
			for i := range p.Spec.Volumes {
				if p.Spec.Volumes[i].Name == "ioc-pod" {
					p.Spec.Volumes[i].DownwardAPI.Items[1].Path = "asserted-uid"
				}
			}
		},
		"profile source": func(p *corev1.Pod) {
			for i := range p.Spec.Volumes {
				if p.Spec.Volumes[i].Name == "ioc-profile" {
					p.Spec.Volumes[i].ConfigMap.Name = "foreign"
				}
			}
		},
		"proxy mount writable":     func(p *corev1.Pod) { p.Spec.Containers[1].VolumeMounts[0].ReadOnly = false },
		"proxy mount moved":        func(p *corev1.Pod) { p.Spec.Containers[1].VolumeMounts[0].MountPath = "/asserted" },
		"proxy subpath":            func(p *corev1.Pod) { p.Spec.Containers[1].VolumeMounts[0].SubPath = "uid" },
		"proxy subpath expression": func(p *corev1.Pod) { p.Spec.Containers[1].VolumeMounts[0].SubPathExpr = "$(UID)" },
		"proxy missing mount":      func(p *corev1.Pod) { p.Spec.Containers[1].VolumeMounts = p.Spec.Containers[1].VolumeMounts[1:] },
		"shadow directory": func(p *corev1.Pod) {
			p.Spec.Containers[1].VolumeMounts = append(p.Spec.Containers[1].VolumeMounts, corev1.VolumeMount{Name: "other", MountPath: "/etc/sidecar"})
		},
		"shadow file": func(p *corev1.Pod) {
			p.Spec.Containers[1].VolumeMounts = append(p.Spec.Containers[1].VolumeMounts, corev1.VolumeMount{Name: "other", MountPath: "/etc/sidecar/pod/uid"})
		},
		"proxy image":     func(p *corev1.Pod) { p.Spec.Containers[1].Image = "foreign" },
		"installer image": func(p *corev1.Pod) { p.Spec.InitContainers[0].Image = "foreign" },
		"installer restartable": func(p *corev1.Pod) {
			v := corev1.ContainerRestartPolicyAlways
			p.Spec.InitContainers[0].RestartPolicy = &v
		},
		"installer lifecycle": func(p *corev1.Pod) {
			p.Spec.InitContainers[0].Lifecycle = &corev1.Lifecycle{PostStart: &corev1.LifecycleHandler{Exec: &corev1.ExecAction{Command: []string{"sh", "-c", "other"}}}}
		},
		"installer readiness": func(p *corev1.Pod) {
			p.Spec.InitContainers[0].ReadinessProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"other"}}}}
		},
		"installer liveness": func(p *corev1.Pod) {
			p.Spec.InitContainers[0].LivenessProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"other"}}}}
		},
		"installer startup": func(p *corev1.Pod) {
			p.Spec.InitContainers[0].StartupProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"other"}}}}
		},
		"installer command":     func(p *corev1.Pod) { p.Spec.InitContainers[0].Command = []string{"other"} },
		"installer args":        func(p *corev1.Pod) { p.Spec.InitContainers[0].Args = []string{"other"} },
		"installer environment": func(p *corev1.Pod) { p.Spec.InitContainers[0].Env = []corev1.EnvVar{{Name: "OTHER", Value: "x"}} },
		"installer mount":       func(p *corev1.Pod) { p.Spec.InitContainers[0].VolumeMounts[0].SubPath = "other" },
		"installer missing":     func(p *corev1.Pod) { p.Spec.InitContainers = p.Spec.InitContainers[1:] },
		"installer privilege": func(p *corev1.Pod) {
			enabled := true
			p.Spec.InitContainers[0].SecurityContext = &corev1.SecurityContext{Privileged: &enabled}
		},
		"CNI bypass": func(p *corev1.Pod) {
			p.Spec.InitContainers = append(p.Spec.InitContainers, corev1.Container{Name: "istio-init"})
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			changed := pod.DeepCopy()
			mutate(changed)
			if err := validateAdmittedLocalArtifacts(*changed, dep, r.Config.Release); err == nil {
				t.Fatal("admission rewrite accepted")
			}
		})
	}
	// Kubernetes' default service-account mount is expected admission behavior.
	admitted := pod.DeepCopy()
	admitted.Spec.InitContainers[0].VolumeMounts = append(admitted.Spec.InitContainers[0].VolumeMounts, corev1.VolumeMount{Name: "kube-api-access-default", MountPath: "/var/run/secrets/kubernetes.io/serviceaccount", ReadOnly: true})
	if err := validateAdmittedLocalArtifacts(*admitted, dep, r.Config.Release); err != nil {
		t.Fatal(err)
	}
}

func TestApplicationPrivilegeAndIsolationChecks(t *testing.T) {
	disabled := false
	pod := corev1.Pod{Spec: corev1.PodSpec{SecurityContext: qualifiedApplicationTestSecurityContext(), Containers: []corev1.Container{{Name: "istio-proxy", SecurityContext: qualifiedProxyTestSecurityContext()}, {Name: "app", SecurityContext: &corev1.SecurityContext{AllowPrivilegeEscalation: &disabled, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}}}}}
	if err := validateLocalPodProtection(pod); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*corev1.Pod){
		"capability added": func(p *corev1.Pod) {
			p.Spec.Containers[1].SecurityContext.Capabilities.Add = []corev1.Capability{"NET_ADMIN"}
		},
		"capabilities retained": func(p *corev1.Pod) { p.Spec.Containers[1].SecurityContext.Capabilities.Drop = nil },
		"privilege escalation": func(p *corev1.Pod) {
			enabled := true
			p.Spec.Containers[1].SecurityContext.AllowPrivilegeEscalation = &enabled
		},
		"privileged":               func(p *corev1.Pod) { enabled := true; p.Spec.Containers[1].SecurityContext.Privileged = &enabled },
		"missing security context": func(p *corev1.Pod) { p.Spec.Containers[1].SecurityContext = nil },
		"host network":             func(p *corev1.Pod) { p.Spec.HostNetwork = true },
		"host PID":                 func(p *corev1.Pod) { p.Spec.HostPID = true },
		"host IPC":                 func(p *corev1.Pod) { p.Spec.HostIPC = true },
		"shared process namespace": func(p *corev1.Pod) { enabled := true; p.Spec.ShareProcessNamespace = &enabled },
		"ephemeral container":      func(p *corev1.Pod) { p.Spec.EphemeralContainers = []corev1.EphemeralContainer{{}} },
		"host path": func(p *corev1.Pod) {
			p.Spec.Volumes = []corev1.Volume{{Name: "host", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/"}}}}
		},
		"protected mount": func(p *corev1.Pod) {
			p.Spec.Containers[1].VolumeMounts = []corev1.VolumeMount{{Name: "ioc-pod", MountPath: "/identity"}}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			changed := pod.DeepCopy()
			mutate(changed)
			if err := validateLocalPodProtection(*changed); err == nil {
				t.Fatal("unsafe application accepted")
			}
		})
	}
}

// This regression catches discarded validation context and accidental disclosure
// of user-controlled values through binding conditions or warning events.
func TestReconcileReportsSafeValidationDiagnostics(t *testing.T) {
	const privateValue = "private-customer-token"
	for _, tt := range []struct {
		name, bundle, reason, diagnostic string
		configure                        func(*Config)
	}{
		{name: "bundle syntax", bundle: `{"` + privateValue + `":`, reason: "InvalidRelease", diagnostic: "valid JSON"},
		{name: "bundle unknown field", bundle: `{"` + privateValue + `":true}`, reason: "InvalidRelease", diagnostic: "unknown field"},
		{name: "bundle field type", bundle: `{"proxyImage":{"` + privateValue + `":true}}`, reason: "InvalidRelease", diagnostic: "proxyImage"},
		{name: "bundle trailing object", bundle: `{} {"` + privateValue + `":true}`, reason: "InvalidRelease", diagnostic: "one JSON object"},
		{name: "bundle qualification", bundle: `{"abiQualified":false}`, reason: "InvalidRelease", diagnostic: "ABI qualification"},
		{name: "release artifacts", configure: func(c *Config) { c.Release.ProxyImage = privateValue }, reason: "InvalidRelease", diagnostic: "immutable sha256 digests"},
		{name: "release checksum", configure: func(c *Config) { c.Release.WasmSHA256 = privateValue }, reason: "InvalidRelease", diagnostic: "Wasm file checksum"},
		{name: "operator config", configure: func(c *Config) { c.TelemetryProvider = "" }, reason: "InvalidRelease", diagnostic: "telemetry provider"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, c, dep, source := canonicalInputFixture(t)
			events := record.NewFakeRecorder(10)
			r.Recorder = events
			if tt.configure != nil {
				tt.configure(&r.Config)
			}
			if tt.bundle != "" {
				r.Config.ReleaseBundleConfigMap = "selected-release"
				if err := c.Create(context.Background(), &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "selected-release", Namespace: "operator"}, Data: map[string]string{"bundle.json": tt.bundle}}); err != nil {
					t.Fatal(err)
				}
			}
			canonicalReconcile(t, r, source.Name)
			binding := Object(BindingGVK, "team", BindingName(source.Name, "agent"))
			if err := c.Get(context.Background(), client.ObjectKeyFromObject(binding), binding); err != nil {
				t.Fatal(err)
			}
			conditions, _, _ := unstructured.NestedSlice(binding.Object, "status", "conditions")
			if len(conditions) != 5 {
				t.Fatalf("got %d conditions; want all five qualification conditions", len(conditions))
			}
			for _, item := range conditions {
				condition := item.(map[string]interface{})
				message, _ := condition["message"].(string)
				if condition["status"] != "False" || condition["reason"] != tt.reason || !strings.Contains(message, tt.diagnostic) {
					t.Errorf("missing diagnostic %q with stable reason %s: %+v", tt.diagnostic, tt.reason, condition)
				}
				if strings.Contains(message, privateValue) {
					t.Error("condition disclosed private input")
				}
			}
			select {
			case event := <-events.Events:
				if !strings.Contains(event, tt.reason) || !strings.Contains(event, tt.diagnostic) || strings.Contains(event, privateValue) {
					t.Errorf("unsafe or unhelpful event: %s", event)
				}
			default:
				t.Error("missing validation warning event")
			}
			got := &appsv1.Deployment{}
			if err := c.Get(context.Background(), client.ObjectKeyFromObject(dep), got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Spec, dep.Spec) {
				t.Error("invalid prerequisites patched workload")
			}
		})
	}
}
