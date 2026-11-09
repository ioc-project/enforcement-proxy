// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/go-logr/logr"
	discoveryv1 "k8s.io/api/discovery/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	toolscache "k8s.io/client-go/tools/cache"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
	"sigs.k8s.io/controller-runtime/pkg/config"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/manager"
)

// Exercise SetupWithManager's real builder, event handler, queue and Reconcile.
// Only the API/cache boundaries are fakes; no Kubernetes API server is needed.
func TestBindingWatchFinishesLateDeletionAfterSourceAndWorkloadGone(t *testing.T) {
	r, c, dep, _ := fixture(t)
	if err := discoveryv1.AddToScheme(c.Scheme()); err != nil {
		t.Fatal(err)
	}
	r.Config.Installation = "installation"
	r.Config.WorkloadNamespaces = []string{dep.Namespace}
	ctx := context.Background()
	if err := c.Delete(ctx, dep); err != nil {
		t.Fatal(err)
	}
	binding := Object(BindingGVK, dep.Namespace, "retained-binding")
	binding.SetUID("binding-uid")
	binding.SetAnnotations(map[string]string{canonicalSourceAnnotation: "removed-source"})
	binding.SetFinalizers([]string{finalizer})
	binding.Object["spec"] = map[string]interface{}{"workloadName": dep.Name, "deploymentUID": string(dep.UID)}
	if err := c.Create(ctx, binding); err != nil {
		t.Fatal(err)
	}
	request := ctrl.Request{NamespacedName: client.ObjectKey{Namespace: r.Config.Namespace, Name: identityRequestPrefix + "removed-source"}}
	result, err := r.Reconcile(ctx, request)
	if err != nil || result.RequeueAfter != 0 {
		t.Fatalf("initial retirement = %v, %v", result, err)
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	if !contains(binding.GetFinalizers(), finalizer) {
		t.Fatal("retained retirement record lost its finalizer before deletion")
	}
	phase, _, _ := unstructured.NestedString(binding.Object, "status", "phase")
	if phase != "Retired" {
		t.Fatalf("binding phase = %q, want Retired", phase)
	}
	old := binding.DeepCopy()
	if err := c.Delete(ctx, binding); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	if binding.GetDeletionTimestamp() == nil {
		t.Fatal("fake API did not retain the finalizing binding")
	}

	watchCache := &bindingWatchCache{scheme: c.Scheme(), handlers: make(map[schema.GroupVersionKind][]toolscache.ResourceEventHandler)}
	mapper := meta.NewDefaultRESTMapper(nil)
	for _, gvk := range resourceGVKs {
		mapper.Add(gvk, meta.RESTScopeNamespace)
	}
	mgr := &bindingWatchManager{watchCache: watchCache, scheme: c.Scheme(), reader: c, mapper: mapper}
	if err := r.SetupWithManager(mgr); err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- mgr.controller.Start(runCtx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("controller shutdown: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("controller did not shut down")
		}
	})
	deadline := time.Now().Add(time.Second)
	var handlers []toolscache.ResourceEventHandler
	for time.Now().Before(deadline) {
		watchCache.mu.Lock()
		handlers = append([]toolscache.ResourceEventHandler(nil), watchCache.handlers[BindingGVK]...)
		watchCache.mu.Unlock()
		if len(handlers) > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if len(handlers) == 0 {
		t.Fatal("SetupWithManager registered no MediationBinding watch")
	}
	// No source ConfigMap, Deployment, Pod or periodic requeue remains. The
	// binding's deletionTimestamp event must be sufficient to finish retirement.
	for _, handler := range handlers {
		handler.OnUpdate(old, binding)
	}
	deadline = time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		err := c.Get(ctx, client.ObjectKeyFromObject(binding), Object(BindingGVK, "", ""))
		if apierrors.IsNotFound(err) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("binding deletion event did not remove the cleanup finalizer")
}

type bindingWatchManager struct {
	ctrl.Manager
	watchCache *bindingWatchCache
	scheme     *runtime.Scheme
	reader     client.Reader
	mapper     meta.RESTMapper
	controller manager.Runnable
}

func (m *bindingWatchManager) GetCache() cache.Cache          { return m.watchCache }
func (m *bindingWatchManager) GetAPIReader() client.Reader    { return m.reader }
func (m *bindingWatchManager) GetScheme() *runtime.Scheme     { return m.scheme }
func (m *bindingWatchManager) GetRESTMapper() meta.RESTMapper { return m.mapper }
func (m *bindingWatchManager) GetLogger() logr.Logger         { return logr.Discard() }
func (m *bindingWatchManager) GetControllerOptions() config.Controller {
	skip := true
	return config.Controller{SkipNameValidation: &skip}
}
func (m *bindingWatchManager) Add(r manager.Runnable) error { m.controller = r; return nil }

type bindingWatchCache struct {
	cache.Cache
	scheme   *runtime.Scheme
	mu       sync.Mutex
	handlers map[schema.GroupVersionKind][]toolscache.ResourceEventHandler
}

func (c *bindingWatchCache) GetInformer(_ context.Context, object client.Object, _ ...cache.InformerGetOption) (cache.Informer, error) {
	gvk, err := apiutil.GVKForObject(object, c.scheme)
	if err != nil {
		return nil, err
	}
	return &bindingWatchInformer{owner: c, gvk: gvk}, nil
}
func (c *bindingWatchCache) WaitForCacheSync(context.Context) bool { return true }

type bindingWatchInformer struct {
	cache.Informer
	owner *bindingWatchCache
	gvk   schema.GroupVersionKind
}

func (i *bindingWatchInformer) AddEventHandlerWithOptions(handler toolscache.ResourceEventHandler, _ toolscache.HandlerOptions) (toolscache.ResourceEventHandlerRegistration, error) {
	i.owner.mu.Lock()
	defer i.owner.mu.Unlock()
	i.owner.handlers[i.gvk] = append(i.owner.handlers[i.gvk], handler)
	return bindingWatchRegistration{}, nil
}

type bindingWatchRegistration struct{}

func (bindingWatchRegistration) HasSynced() bool { return true }

func TestBindingWatchPredicate(t *testing.T) {
	base := Object(BindingGVK, "team", "binding")
	base.SetResourceVersion("1")
	base.SetFinalizers([]string{finalizer})
	base.SetAnnotations(map[string]string{canonicalSourceAnnotation: "source"})
	base.Object["spec"] = map[string]interface{}{"workloadName": "agent"}
	p := bindingWatchPredicate()
	for _, test := range []struct {
		name   string
		change func(*unstructured.Unstructured)
		want   bool
	}{
		{"resync", func(*unstructured.Unstructured) {}, false},
		{"lease renewal", func(b *unstructured.Unstructured) {
			b.SetResourceVersion("2")
			b.Object["status"] = map[string]interface{}{"runtimeGate": map[string]interface{}{"revision": int64(2), "expiresAt": "later"}}
			b.SetManagedFields([]metav1.ManagedFieldsEntry{{Manager: "controller", Subresource: "status"}})
		}, false},
		{"deletion timestamp", func(b *unstructured.Unstructured) { now := metav1.Now(); b.SetDeletionTimestamp(&now) }, true},
		{"finalizers", func(b *unstructured.Unstructured) { b.SetFinalizers(nil) }, true},
		{"spec without generation change", func(b *unstructured.Unstructured) { b.Object["spec"].(map[string]interface{})["workloadName"] = "next" }, true},
		{"source", func(b *unstructured.Unstructured) {
			b.SetAnnotations(map[string]string{canonicalSourceAnnotation: "next"})
		}, true},
		{"labels", func(b *unstructured.Unstructured) { b.SetLabels(map[string]string{"repair": "required"}) }, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			next := base.DeepCopy()
			test.change(next)
			if got := p.Update(event.UpdateEvent{ObjectOld: base, ObjectNew: next}); got != test.want {
				t.Fatalf("Update = %v, want %v", got, test.want)
			}
		})
	}
	if !p.Create(event.CreateEvent{Object: base}) || !p.Delete(event.DeleteEvent{Object: base}) || !p.Generic(event.GenericEvent{Object: base}) {
		t.Fatal("binding create/delete/generic events must remain enabled")
	}
}
