package operator

import (
	"context"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	masWorkloadIndex     = "ioc.mas.workload"
	masProfileIndex      = "ioc.mas.profile"
	bindingWorkloadIndex = "ioc.binding.workload"
)

func masWorkloads(object client.Object) []string {
	mas := object.(*unstructured.Unstructured)
	apps, _, _ := unstructured.NestedSlice(mas.Object, "spec", "apps")
	var names []string
	for _, value := range apps {
		if app, ok := value.(map[string]interface{}); ok {
			if name, ok := app["kubernetesWorkloadName"].(string); ok && name != "" {
				names = append(names, name)
			}
		}
	}
	return names
}
func masProfile(object client.Object) []string {
	return []string{object.GetAnnotations()[ProfileAnnotation]}
}
func bindingWorkload(object client.Object) []string {
	name, _, _ := unstructured.NestedString(object.(*unstructured.Unstructured).Object, "spec", "workloadName")
	return []string{name}
}

func (r *Reconciler) legacyRequestsForObject(ctx context.Context, object client.Object) []ctrl.Request {
	indexedReader := r.indexedReader
	if indexedReader == nil {
		// Unit clients can provide the same indexes without a manager.
		indexedReader = r.Client
	}
	requests := map[types.NamespacedName]struct{}{}
	add := func(namespace, name string) {
		if name != "" {
			requests[types.NamespacedName{Namespace: namespace, Name: name}] = struct{}{}
		}
	}
	addBinding := func(binding *unstructured.Unstructured) {
		name, _, _ := unstructured.NestedString(binding.Object, "spec", "masName")
		add(binding.GetNamespace(), name)
	}
	addMAS := func(options ...client.ListOption) {
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(MASGVK.GroupVersion().WithKind("MultiAgentSystemList"))
		if indexedReader.List(ctx, list, options...) == nil {
			for _, mas := range list.Items {
				add(mas.GetNamespace(), mas.GetName())
			}
		}
	}
	addBindings := func(options ...client.ListOption) {
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(BindingGVK.GroupVersion().WithKind("MediationBindingList"))
		if indexedReader.List(ctx, list, options...) == nil {
			for i := range list.Items {
				addBinding(&list.Items[i])
			}
		}
	}
	addWorkload := func(namespace, name string) {
		addMAS(client.InNamespace(namespace), client.MatchingFields{masWorkloadIndex: name})
		// Bindings also retain the request for orphaned/removed MAS apps.
		addBindings(client.InNamespace(namespace), client.MatchingFields{bindingWorkloadIndex: name})
	}
	if owner := object.GetLabels()[ownerLabel]; owner != "" {
		binding := Object(BindingGVK, object.GetNamespace(), owner)
		if r.Get(ctx, client.ObjectKeyFromObject(binding), binding) == nil {
			addBinding(binding)
		}
	}
	switch value := object.(type) {
	case *corev1.Pod:
		// Only binding-labelled Pods participate in qualification.
	case *appsv1.Deployment:
		addWorkload(value.Namespace, value.Name)
		// A foreign workload can newly overlap an adopted Deployment's selector.
		deployments := &appsv1.DeploymentList{}
		if r.List(ctx, deployments, client.InNamespace(value.Namespace)) == nil {
			for _, dep := range deployments.Items {
				selector, err := metav1.LabelSelectorAsSelector(dep.Spec.Selector)
				if err == nil && selector.Matches(labels.Set(value.Spec.Template.Labels)) {
					addWorkload(dep.Namespace, dep.Name)
				}
			}
		}
	case *corev1.Secret:
		// Resolve protected profile references even before missing credentials
		// allow a Deployment to be patched and acquire its Secret mount.
		profiles := &corev1.ConfigMapList{}
		if r.List(ctx, profiles, client.InNamespace(r.Config.Namespace)) == nil {
			for _, profile := range profiles.Items {
				for key, name := range profile.Data {
					if strings.HasSuffix(key, ".journal-secret") && name == value.Name {
						list := &unstructured.UnstructuredList{}
						list.SetGroupVersionKind(MASGVK.GroupVersion().WithKind("MultiAgentSystemList"))
						if indexedReader.List(ctx, list, client.InNamespace(value.Namespace), client.MatchingFields{masProfileIndex: profile.Name}) == nil {
							workload := strings.TrimSuffix(key, ".journal-secret")
							for i := range list.Items {
								if contains(masWorkloads(&list.Items[i]), workload) {
									add(value.Namespace, list.Items[i].GetName())
								}
							}
						}
					}
				}
			}
		}
	case *corev1.ConfigMap:
		if value.Namespace == r.Config.Namespace {
			if value.Name == r.Config.RuntimeConfigMap || value.Name == r.Config.ReleaseBundleConfigMap {
				addMAS()
				addBindings()
			} else {
				addMAS(client.MatchingFields{masProfileIndex: value.Name})
			}
		}
	case *unstructured.Unstructured:
		if value.GroupVersionKind() == BindingGVK {
			addBinding(value)
			break
		}
		// Foreign Istio selector edits affect only matching workloads. A
		// namespace-wide selector intentionally invalidates that namespace.
		path := []string{"spec", "selector", "matchLabels"}
		if value.GetKind() == "EnvoyFilter" {
			path = []string{"spec", "workloadSelector", "labels"}
		}
		selector, found, err := unstructured.NestedStringMap(value.Object, path...)
		if err != nil || !found || len(selector) == 0 {
			addMAS(client.InNamespace(value.GetNamespace()))
			addBindings(client.InNamespace(value.GetNamespace()))
		} else {
			deployments := &appsv1.DeploymentList{}
			if r.List(ctx, deployments, client.InNamespace(value.GetNamespace())) == nil {
				for _, dep := range deployments.Items {
					if labels.SelectorFromSet(selector).Matches(labels.Set(dep.Spec.Template.Labels)) {
						addWorkload(dep.Namespace, dep.Name)
					}
				}
			}
		}
	}
	result := make([]ctrl.Request, 0, len(requests))
	for key := range requests {
		result = append(result, ctrl.Request{NamespacedName: key})
	}
	return result
}
