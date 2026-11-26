// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"
	appsv1 "k8s.io/api/apps/v1"
	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	fixture "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/tests/internal/fixture"
	watches "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/watches"
)

// TestOperatorKubernetesLifecycle is opt-in because it creates a temporary
// namespace on an existing cluster. It installs no CRDs or mesh components.
// Its successful Probe only isolates controller convergence; it proves no
// deployed Envoy, CFN, transport security, or policy qualification.
func TestOperatorKubernetesLifecycle(t *testing.T) {
	kubeContext := os.Getenv("TEST_OPERATOR_KUBECONTEXT")
	if kubeContext == "" {
		t.Skip("set TEST_OPERATOR_KUBECONTEXT to qualify the real API/cache/watch/RBAC path")
	}
	if _, err := exec.LookPath("helm"); err != nil {
		t.Fatal("Helm is required to use the chart's actual operator RBAC")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	adminConfig, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(clientcmd.NewDefaultClientConfigLoadingRules(), &clientcmd.ConfigOverrides{CurrentContext: kubeContext}).ClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := appsv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	for _, register := range []func(*runtime.Scheme) error{discoveryv1.AddToScheme, networkingv1.AddToScheme, rbacv1.AddToScheme} {
		if err := register(scheme); err != nil {
			t.Fatal(err)
		}
	}
	admin, err := client.New(adminConfig, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	// Discovery and existing CRD checks precede the first mutation.
	for _, gvk := range append([]schema.GroupVersionKind{fixture.BindingGVK}, fixture.ResourceGVKs...) {
		if _, err := admin.RESTMapper().RESTMapping(gvk.GroupKind(), gvk.Version); err != nil {
			t.Fatalf("existing %s CRD required: %v", gvk.Kind, err)
		}
	}
	namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "ioc-operator-qualification-", Labels: map[string]string{"istio-injection": "disabled"}}}
	if err := admin.Create(ctx, namespace); err != nil {
		t.Fatal(err)
	}
	ns := namespace.Name
	catalogNamespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "ioc-operator-catalog-qualification-", Labels: map[string]string{"istio-injection": "disabled"}}}
	t.Logf("context=%s isolated_namespace=%s", kubeContext, ns)
	managerCtx, stopManager := context.WithCancel(ctx)
	var managerDone chan error
	t.Cleanup(func() {
		stopManager()
		if managerDone != nil {
			select {
			case err := <-managerDone:
				if err != nil {
					t.Errorf("manager shutdown: %v", err)
				}
			case <-time.After(10 * time.Second):
				t.Error("manager did not stop")
			}
		}
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cleanupCancel()
		bindings := &unstructured.UnstructuredList{}
		bindings.SetGroupVersionKind(fixture.BindingGVK.GroupVersion().WithKind("MediationBindingList"))
		if err := admin.List(cleanupCtx, bindings, client.InNamespace(ns)); err != nil {
			t.Errorf("list cleanup bindings: %v", err)
		} else {
			for i := range bindings.Items {
				bindings.Items[i].SetFinalizers(nil)
				if err := admin.Update(cleanupCtx, &bindings.Items[i]); err != nil {
					t.Errorf("clear isolated test finalizers: %v", err)
				}
			}
		}
		if err := admin.DeleteAllOf(cleanupCtx, &corev1.Pod{}, client.InNamespace(ns), client.GracePeriodSeconds(0)); err != nil {
			t.Errorf("delete isolated test Pods: %v", err)
		}
		for _, selected := range []*corev1.Namespace{namespace, catalogNamespace} {
			if selected.UID == "" {
				continue
			}
			if err := admin.Delete(cleanupCtx, selected); err != nil && !apierrors.IsNotFound(err) {
				t.Errorf("delete isolated namespace: %v", err)
				continue
			}
			if err := wait.PollUntilContextCancel(cleanupCtx, 100*time.Millisecond, true, func(ctx context.Context) (bool, error) {
				err := admin.Get(ctx, types.NamespacedName{Name: selected.Name}, &corev1.Namespace{})
				if apierrors.IsNotFound(err) {
					return true, nil
				}
				return false, err
			}); err != nil {
				t.Errorf("namespace cleanup: %v", err)
			} else {
				t.Logf("removed isolated namespace %s", selected.Name)
			}
		}

	})

	if err := admin.Create(ctx, catalogNamespace); err != nil {
		t.Fatal(err)
	}
	catalogNS := catalogNamespace.Name
	t.Logf("protected_catalog_namespace=%s workload_namespace=%s", catalogNS, ns)
	serviceAccount := installQualificationRBAC(t, ctx, admin, catalogNS, ns)
	kube, err := kubernetes.NewForConfig(adminConfig)
	if err != nil {
		t.Fatal(err)
	}
	expiration := int64(600)
	token, err := kube.CoreV1().ServiceAccounts(catalogNS).CreateToken(ctx, serviceAccount, &authenticationv1.TokenRequest{Spec: authenticationv1.TokenRequestSpec{ExpirationSeconds: &expiration}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	restrictedConfig := rest.CopyConfig(adminConfig)
	restrictedConfig.BearerToken = token.Status.Token
	restrictedConfig.BearerTokenFile, restrictedConfig.Username, restrictedConfig.Password = "", "", ""
	restrictedConfig.CertFile, restrictedConfig.KeyFile = "", ""
	restrictedConfig.CertData, restrictedConfig.KeyData = nil, nil
	restrictedConfig.ExecProvider, restrictedConfig.AuthProvider = nil, nil
	restrictedConfig.Impersonate = rest.ImpersonationConfig{}
	restricted, err := client.New(restrictedConfig, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	if err := restricted.Get(ctx, types.NamespacedName{Namespace: "default", Name: "outside-scope"}, &corev1.ConfigMap{}); !apierrors.IsForbidden(err) {
		t.Fatalf("cross-namespace ConfigMap access = %v; want Forbidden", err)
	}
	if err := restricted.Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: ns + "-write-forbidden"}}); !apierrors.IsForbidden(err) {
		t.Fatalf("out-of-scope Secret creation = %v; want Forbidden", err)
	}
	if err := restricted.Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "scoped-credential"}}); err != nil {
		t.Fatalf("canonical scoped credential creation: %v", err)
	}
	t.Log("chart RBAC permits scoped canonical credentials and denies out-of-scope reads/writes")

	bundleRaw, err := json.Marshal(fixture.ReleaseBundle())
	if err != nil {
		t.Fatal(err)
	}
	bundle := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: catalogNS, Name: "release"}, Data: map[string]string{"bundle.json": string(bundleRaw)}}
	for _, object := range []client.Object{
		bundle,
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: catalogNS, Name: "runtime"}, Data: fixture.RuntimeValues()},
	} {
		if err := admin.Create(ctx, object); err != nil {
			t.Fatal(err)
		}
	}
	disabled := false
	dep := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "agent"}, Spec: appsv1.DeploymentSpec{Paused: true, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "agent"}}, Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "agent"}}, Spec: corev1.PodSpec{ServiceAccountName: "agent", Containers: []corev1.Container{{Name: "app", Image: "registry.invalid/qualification:unused", Env: []corev1.EnvVar{{Name: "OPENAI_BASE_URL", Value: "http://provider:8000/v1"}}, SecurityContext: &corev1.SecurityContext{AllowPrivilegeEscalation: &disabled, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}}}}}}}
	if err := admin.Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "agent"}}); err != nil {
		t.Fatal(err)
	}
	if err := admin.Create(ctx, dep); err != nil {
		t.Fatal(err)
	}
	if dep.Spec.Replicas == nil || *dep.Spec.Replicas != 1 || dep.Spec.Template.Spec.DNSPolicy != corev1.DNSClusterFirst {
		t.Fatal("real API did not default Deployment replicas/DNS policy")
	}
	source := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: catalogNS, Name: "canonical", Labels: map[string]string{fixture.IdentityConfigLabel: "true"}, Annotations: map[string]string{"ioc.cisco.com/installation-owner": catalogNS + "/qualification-installation"}}, Data: map[string]string{"namespace": ns, "adapter": "envoy", "identity.yaml": "workspace: default\nmas_id: qualification-mas\nworkloads:\n- workload_ref: kubernetes:" + ns + "/Deployment:agent\n  kind: agent\n  agent_id: qualification-agent\nexternal_destinations:\n- setting: OPENAI_BASE_URL\n  agent_id: qualification-provider\n"}}
	if err := admin.Create(ctx, source); err != nil {
		t.Fatal(err)
	}
	ctrl.SetLogger(logr.FromSlogHandler(slog.NewTextHandler(os.Stderr, nil)))
	manager, err := ctrl.NewManager(restrictedConfig, ctrl.Options{Scheme: scheme, Cache: cache.Options{DefaultNamespaces: map[string]cache.Config{ns: {}}, ByObject: map[client.Object]cache.ByObject{&corev1.ConfigMap{}: {Namespaces: map[string]cache.Config{ns: {}, catalogNS: {}}}}}, Metrics: metricsserver.Options{BindAddress: "0"}, HealthProbeBindAddress: "0"})
	if err != nil {
		t.Fatal(err)
	}
	visits := make(chan types.NamespacedName, 1000)
	partialSeen := make(chan struct{}, 1)
	r := &fixture.Reconciler{Client: qualificationObservedClient{Client: manager.GetClient(), visits: visits, partialSeen: partialSeen}, Config: fixture.Config{Installation: "qualification-installation", WorkloadNamespaces: []string{ns}, Namespace: catalogNS, RuntimeConfigMap: "runtime", ReleaseBundleConfigMap: "release", TelemetryProvider: "otel", AllowInsecureDevelopment: true}, Probe: fixture.QualificationProbe{}}
	if err := r.SetupWithManager(manager); err != nil {
		t.Fatal(err)
	}
	// Production reconciliation reads directly from the API; instrument that
	// boundary rather than mistaking cache-client reads for fresh observations.
	r.APIReader = qualificationObservedClient{Client: restricted, visits: visits, partialSeen: partialSeen}
	managerDone = make(chan error, 1)
	go func() { managerDone <- manager.Start(managerCtx) }()
	if !manager.GetCache().WaitForCacheSync(ctx) {
		t.Fatal("manager cache failed to synchronize")
	}
	binding := fixture.Object(fixture.BindingGVK, ns, fixture.BindingName(source.Name, "agent"))
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		diagnosticCtx, diagnosticCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer diagnosticCancel()
		currentSource := &corev1.ConfigMap{}
		sourceErr := admin.Get(diagnosticCtx, client.ObjectKeyFromObject(source), currentSource)
		currentBinding := fixture.Object(fixture.BindingGVK, ns, binding.GetName())
		bindingErr := admin.Get(diagnosticCtx, client.ObjectKeyFromObject(currentBinding), currentBinding)
		t.Logf("reconcile visits=%d source_annotations=%v source_error=%v binding=%v binding_error=%v", len(visits), currentSource.Annotations, sourceErr, currentBinding.Object["status"], bindingErr)
	})
	liveEventually(t, ctx, "adoption through cache/index/watch and chart RBAC", func() (bool, error) {
		if err := admin.Get(ctx, client.ObjectKeyFromObject(dep), dep); err != nil {
			return false, err
		}
		return dep.Spec.Template.Annotations[fixture.HashAnnotation] != "", nil
	})
	firstHash := dep.Spec.Template.Annotations[fixture.HashAnnotation]
	if dep.Spec.Template.Spec.InitContainers[0].TerminationMessagePolicy == "" {
		t.Fatal("real API did not default owned init container fields")
	}
	t.Log("real API defaults and cache-driven adoption converged")
	profile := &corev1.ConfigMap{}
	profileKey := types.NamespacedName{Namespace: ns, Name: binding.GetName() + "-profile"}
	if err := admin.Get(ctx, profileKey, profile); err != nil {
		t.Fatal(err)
	}
	generatedProfile := profile.Data["sidecar-spec.yaml"]
	if !strings.Contains(generatedProfile, "qualification-mas") || !strings.Contains(generatedProfile, "qualification-provider") {
		t.Fatal("generated profile does not carry canonical owner IDs")
	}
	profile.Data = nil
	if err := admin.Update(ctx, profile); err != nil {
		t.Fatal(err)
	}
	liveEventually(t, ctx, "nil-data owned ConfigMap drift repair", func() (bool, error) {
		if err := admin.Get(ctx, profileKey, profile); err != nil {
			return false, err
		}
		return profile.Data["sidecar-spec.yaml"] == generatedProfile, nil
	})
	t.Log("owned ConfigMap nil-data drift recovered through its watch")
	next := fixture.ReleaseBundle()
	next.ID, next.ProxyImage = "next-release", "registry/proxy@sha256:"+strings.Repeat("c", 64)
	bundleRaw, err = json.Marshal(next)
	if err != nil {
		t.Fatal(err)
	}
	bundle.Data["bundle.json"] = string(bundleRaw)
	if err := admin.Update(ctx, bundle); err != nil {
		t.Fatal(err)
	}
	liveEventually(t, ctx, "same-name release bundle watch rollout", func() (bool, error) {
		if err := admin.Get(ctx, client.ObjectKeyFromObject(dep), dep); err != nil {
			return false, err
		}
		return dep.Spec.Template.Annotations[fixture.HashAnnotation] != firstHash && dep.Spec.Template.Annotations["sidecar.istio.io/proxyImage"] == next.ProxyImage, nil
	})
	t.Log("selected mutable release ConfigMap update changed the workload artifact/hash without operator restart")

	// Reconcile visits cannot identify the event that queued them: owned-resource
	// changes and periodic requeues can arrive while unrelated events are tested.
	// Check each event's production mapping against actual cached objects instead.
	other := dep.DeepCopy()
	other.ObjectMeta = metav1.ObjectMeta{Namespace: ns, Name: "unrelated"}
	other.Spec.Template.Labels = map[string]string{"app": "unrelated"}
	other.Spec.Selector.MatchLabels = map[string]string{"app": "unrelated"}
	other.Spec.Template.Annotations = nil
	other.Spec.Template.Spec.InitContainers = nil
	other.Spec.Template.Spec.Volumes = nil
	// The unrelated workload must not borrow the adopted app's protected
	// runtime ServiceAccount; that would correctly suspend canonical admission.
	other.Spec.Template.Spec.ServiceAccountName = ""
	other.Spec.Template.Spec.DeprecatedServiceAccount = ""
	other.Status = appsv1.DeploymentStatus{}
	unrelated := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "unrelated", Labels: map[string]string{"sidecar.istio.io/inject": "false"}}, Spec: corev1.PodSpec{SchedulerName: "qualification-no-scheduler", Containers: []corev1.Container{{Name: "unused", Image: "registry.invalid/qualification:unused"}}}}
	unrelatedObjects := []client.Object{unrelated, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "unrelated"}}, other}
	for _, object := range unrelatedObjects {
		if err := admin.Create(ctx, object); err != nil {
			t.Fatal(err)
		}
	}
	cachedObjects := make([]client.Object, 0, len(unrelatedObjects))
	for _, object := range unrelatedObjects {
		cached := object.DeepCopyObject().(client.Object)
		liveEventually(t, ctx, "unrelated object reaching the real cache", func() (bool, error) {
			err := manager.GetClient().Get(ctx, client.ObjectKeyFromObject(object), cached)
			if apierrors.IsNotFound(err) {
				return false, nil
			}
			return err == nil && cached.GetUID() == object.GetUID(), err
		})
		cachedObjects = append(cachedObjects, cached)
	}
	// Canonical topology watches intentionally enqueue scoped declarations for
	// same-namespace events; authoritative direct reads decide whether to update.
	for _, object := range append([]client.Object{dep, source}, cachedObjects...) {
		requests := (&watches.Mapper{Reader: r, Config: r.Config}).Requests(ctx, object)
		if len(requests) != 1 || requests[0].NamespacedName != (types.NamespacedName{Namespace: catalogNS, Name: fixture.IdentityRequestPrefix + source.Name}) {
			t.Fatalf("scoped %T %s mapped to %v", object, client.ObjectKeyFromObject(object), requests)
		}
	}
	outside := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "outside"}}
	if requests := (&watches.Mapper{Reader: r, Config: r.Config}).Requests(ctx, outside); len(requests) != 0 {
		t.Fatalf("out-of-scope event mapped to %v", requests)
	}
	t.Log("production watch mapping selects only explicit canonical namespace scope")

	// A synthetic ready Pod and successful test Probe make the 1/3 case able
	// to expose a controller bug. The Deployment is paused, so no real proxy
	// is scheduled and no deployed proxy/CFN evidence is claimed.
	three := int32(3)
	if err := admin.Get(ctx, client.ObjectKeyFromObject(dep), dep); err != nil {
		t.Fatal(err)
	}
	dep.Spec.Replicas = &three
	if err := admin.Update(ctx, dep); err != nil {
		t.Fatal(err)
	}
	pod := unrelated.DeepCopy()
	pod.ObjectMeta = metav1.ObjectMeta{Namespace: ns, Name: "partial-ready", Labels: map[string]string{fixture.OwnerLabel: binding.GetName(), "sidecar.istio.io/inject": "false"}, Annotations: map[string]string{fixture.HashAnnotation: dep.Spec.Template.Annotations[fixture.HashAnnotation]}}
	if err := admin.Create(ctx, pod); err != nil {
		t.Fatal(err)
	}
	pod.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}
	if err := admin.Status().Update(ctx, pod); err != nil {
		t.Fatal(err)
	}
	liveEventually(t, ctx, "ready synthetic Pod reaching cache", func() (bool, error) {
		cached := &corev1.Pod{}
		if err := manager.GetClient().Get(ctx, client.ObjectKeyFromObject(pod), cached); err != nil {
			return false, client.IgnoreNotFound(err)
		}
		return len(cached.Status.Conditions) == 1 && cached.Status.Conditions[0].Status == corev1.ConditionTrue, nil
	})
	liveEventually(t, ctx, "controller observing partial 1/3 rollout", func() (bool, error) {
		if err := admin.Get(ctx, client.ObjectKeyFromObject(dep), dep); err != nil {
			return false, err
		}
		dep.Status = appsv1.DeploymentStatus{ObservedGeneration: dep.Generation, Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1}
		if err := admin.Status().Update(ctx, dep); err != nil {
			if apierrors.IsConflict(err) {
				return false, nil
			}
			return false, err
		}
		select {
		case <-partialSeen:
			return true, nil
		default:
			return false, nil
		}
	})
	until := time.Now().Add(time.Second)
	for time.Now().Before(until) {
		if err := admin.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
			t.Fatal(err)
		}
		if fixture.Condition(binding, "ProfileResolved") != "True" || fixture.Condition(binding, "DeploymentPatched") != "True" {
			t.Fatalf("partial rollout did not reach qualification: %v", binding.Object["status"])
		}
		if fixture.Condition(binding, "Qualified") != "False" {
			t.Fatal("partial 1/3 rollout qualified")
		}
		select {
		case <-time.After(20 * time.Millisecond):
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	t.Log("actual reconciler observed a 1/3 rollout and held qualification false despite successful test Probe")
}

type qualificationObservedClient struct {
	client.Client
	visits      chan types.NamespacedName
	partialSeen chan struct{}
}

func (c qualificationObservedClient) Create(ctx context.Context, object client.Object, options ...client.CreateOption) error {
	err := c.Client.Create(ctx, object, options...)
	if err != nil {
		slog.Warn("qualification API create failed", "kind", object.GetObjectKind().GroupVersionKind().Kind, "object", client.ObjectKeyFromObject(object), "error", err)
	}
	return err
}

func (c qualificationObservedClient) Get(ctx context.Context, key client.ObjectKey, object client.Object, options ...client.GetOption) error {
	err := c.Client.Get(ctx, key, object, options...)
	if source, ok := object.(*corev1.ConfigMap); err == nil && ok && source.Labels[fixture.IdentityConfigLabel] == "true" {
		select {
		case c.visits <- key:
		default:
		}
	}
	if dep, ok := object.(*appsv1.Deployment); err == nil && ok && dep.Spec.Replicas != nil && *dep.Spec.Replicas == 3 && dep.Status.Replicas == 1 && dep.Status.ReadyReplicas == 1 && dep.Status.UpdatedReplicas == 1 && dep.Status.ObservedGeneration >= dep.Generation {
		select {
		case c.partialSeen <- struct{}{}:
		default:
		}
	}
	return err
}

// Canonical discovery reads complete owner inventories through List.
func (c qualificationObservedClient) List(ctx context.Context, list client.ObjectList, options ...client.ListOption) error {
	err := c.Client.List(ctx, list, options...)
	if deps, ok := list.(*appsv1.DeploymentList); err == nil && ok {
		for _, dep := range deps.Items {
			if dep.Spec.Replicas != nil && *dep.Spec.Replicas == 3 && dep.Status.Replicas == 1 && dep.Status.ReadyReplicas == 1 && dep.Status.UpdatedReplicas == 1 && dep.Status.ObservedGeneration >= dep.Generation {
				select {
				case c.partialSeen <- struct{}{}:
				default:
				}
			}
		}
	}
	return err
}

func liveEventually(t *testing.T, ctx context.Context, description string, condition func() (bool, error)) {
	t.Helper()
	if err := wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 15*time.Second, true, func(context.Context) (bool, error) { return condition() }); err != nil {
		t.Fatalf("%s: %v", description, err)
	}
}

func installQualificationRBAC(t *testing.T, ctx context.Context, admin client.Client, catalogNamespace, namespace string) string {
	t.Helper()
	chart := filepath.Join("..", "..", "..", "..", "..", "..", "deployments", "helm", "ioc-enforcement-proxy")
	command := exec.CommandContext(ctx, "helm", "template", "qualification", chart, "--namespace", catalogNamespace, "-f", filepath.Join(chart, "tests", "operator-values.yaml"), "--set-json", `operator.workloadNamespaces=["`+namespace+`"]`)
	raw, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("render actual operator RBAC: %v: %s", err, raw)
	}
	decoder := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(raw), 4096)
	serviceAccount := ""
	for {
		object := &unstructured.Unstructured{}
		err := decoder.Decode(object)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		switch object.GetKind() {
		case "ServiceAccount":
			serviceAccount = object.GetName()
		case "Role", "RoleBinding":
		default:
			continue
		}
		if object.GetNamespace() == "" {
			object.SetNamespace(catalogNamespace)
		}
		if object.GetNamespace() != namespace && object.GetNamespace() != catalogNamespace {
			t.Fatalf("RBAC escaped isolated namespace: %s", object.GetNamespace())
		}
		if err := admin.Create(ctx, object); err != nil {
			t.Fatal(err)
		}
	}
	if serviceAccount == "" {
		t.Fatal("operator chart did not render its ServiceAccount")
	}
	return serviceAccount
}
