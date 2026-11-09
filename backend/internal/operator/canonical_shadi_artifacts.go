// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// A recreated protected declaration retains its exact prior installation-owned
// binding. Revoke before rotating the credential epoch and recording the new
// source UID; generated artifacts and physical Pod receipts must then requalify.
func (r *Reconciler) canonicalSHADiBinding(ctx context.Context, source *corev1.ConfigMap) (*unstructured.Unstructured, error) {
	namespace := source.Data["namespace"]
	if source.UID == "" || source.DeletionTimestamp != nil {
		return nil, fmt.Errorf("SHADi source is unavailable")
	}
	candidates, err := r.canonicalBindings(ctx, source.Name)
	if err != nil {
		return nil, err
	}
	var binding *unstructured.Unstructured
	for i := range candidates {
		candidate := &candidates[i]
		if candidate.GetNamespace() != namespace || candidate.GetAnnotations()[shadiCredentialEpoch] == "" {
			continue
		}
		if binding != nil {
			return nil, fmt.Errorf("ambiguous SHADi binding ownership")
		}
		binding = candidate
	}
	if binding == nil {
		name := "ioc-shadi-" + hash([]byte(r.Config.Installation + "|" + namespace + "|" + string(source.UID)))[:20]
		binding = Object(BindingGVK, namespace, name)
		if err := r.Get(ctx, client.ObjectKeyFromObject(binding), binding); apierrors.IsNotFound(err) {
			binding.SetAnnotations(map[string]string{canonicalSourceAnnotation: source.Name, shadiCredentialEpoch: "1"})
			binding.SetLabels(map[string]string{ownerLabel: name})
			binding.Object["spec"] = map[string]interface{}{"masName": source.Name, "masUID": string(source.UID), "workloadName": source.Name, "deploymentUID": string(source.UID), "profileName": source.Name, "configurationHash": "pending"}
			return binding, r.Create(ctx, binding)
		} else if err != nil {
			return nil, err
		}
	}
	oldUID, _, _ := unstructured.NestedString(binding.Object, "spec", "masUID")
	originalUID := binding.GetAnnotations()[shadiBindingSourceUID]
	if originalUID == "" {
		originalUID = oldUID
	}
	expected := "ioc-shadi-" + hash([]byte(r.Config.Installation + "|" + namespace + "|" + originalUID))[:20]
	if oldUID == "" || binding.GetName() != expected || binding.GetDeletionTimestamp() != nil || binding.GetAnnotations()[canonicalSourceAnnotation] != source.Name || binding.GetLabels()[ownerLabel] != binding.GetName() {
		return nil, fmt.Errorf("SHADi binding ownership differs")
	}
	for field, want := range map[string]string{"masName": source.Name, "workloadName": source.Name, "profileName": source.Name, "deploymentUID": oldUID} {
		got, _, _ := unstructured.NestedString(binding.Object, "spec", field)
		if got != want {
			return nil, fmt.Errorf("SHADi binding provenance differs")
		}
	}
	credentialEpoch, err := strconv.ParseUint(binding.GetAnnotations()[shadiCredentialEpoch], 10, 64)
	if err != nil || credentialEpoch == 0 || credentialEpoch == ^uint64(0) {
		return nil, fmt.Errorf("invalid SHADi credential epoch")
	}
	if oldUID == string(source.UID) {
		return binding, nil
	}
	if binding.GetUID() == "" {
		return nil, fmt.Errorf("SHADi binding UID is missing")
	}
	if err := r.writeCanonicalGrant(ctx, binding, nil, true, "Updating"); err != nil {
		return nil, err
	}
	before := binding.DeepCopy()
	annotations := binding.GetAnnotations()
	annotations[shadiBindingSourceUID] = originalUID
	annotations[shadiCredentialEpoch] = strconv.FormatUint(credentialEpoch+1, 10)
	binding.SetAnnotations(annotations)
	_ = unstructured.SetNestedField(binding.Object, string(source.UID), "spec", "masUID")
	_ = unstructured.SetNestedField(binding.Object, string(source.UID), "spec", "deploymentUID")
	if err := r.Patch(ctx, binding, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})); err != nil {
		return nil, err
	}
	return binding, nil
}

func shadiMaterialName(binding, generation string) string {
	return binding + "-material-" + generation[:12]
}
func shadiDirectoryName(binding, generation, host string) string {
	return binding + "-" + hash([]byte(host))[:8] + "-" + generation[:12]
}

func (r *Reconciler) canonicalSHADiArtifacts(ctx context.Context, b *unstructured.Unstructured, p reconciler.HTTPPlan, opts reconciler.SHADiOptions, activation *runtimegate.Reference) (map[string][]byte, time.Time, error) {
	signerName := "ioc-shadi-signer-" + hash([]byte(r.Config.Installation))[:20]
	signer := &corev1.Secret{}
	key := types.NamespacedName{Namespace: r.Config.Namespace, Name: signerName}
	if err := r.Get(ctx, key, signer); apierrors.IsNotFound(err) {
		ca, private, e := reconciler.NewSHADiSigner(r.Config.Installation)
		if e != nil {
			return nil, time.Time{}, e
		}
		signer = &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace, Labels: map[string]string{"ioc.cisco.com/installation": hash([]byte(r.Config.Installation))[:20]}}, Data: map[string][]byte{"ca.crt": ca, "ca.key": private}, Immutable: boolPointer(true)}
		if e = r.Create(ctx, signer); e != nil {
			return nil, time.Time{}, e
		}
	} else if err != nil {
		return nil, time.Time{}, err
	}
	if signer.Labels["ioc.cisco.com/installation"] != hash([]byte(r.Config.Installation))[:20] {
		return nil, time.Time{}, fmt.Errorf("signer ownership differs")
	}
	material := &corev1.Secret{}
	key = types.NamespacedName{Namespace: r.Config.Namespace, Name: shadiMaterialName(b.GetName(), p.Generation)}
	if err := r.Get(ctx, key, material); err == nil {
		if material.Labels[ownerLabel] != b.GetName() || material.Immutable == nil || !*material.Immutable {
			return nil, time.Time{}, fmt.Errorf("generation ownership differs")
		}
		expiry, e := time.Parse(time.RFC3339Nano, material.Annotations["expires-at"])
		if e != nil {
			return nil, time.Time{}, e
		}
		files := map[string][]byte{}
		for name, raw := range material.Data {
			files[strings.ReplaceAll(name, "__", "/")] = raw
		}
		return files, expiry, nil
	} else if !apierrors.IsNotFound(err) {
		return nil, time.Time{}, err
	}
	files, expiry, err := reconciler.IssueSHADiArtifacts(p, opts, signer.Data["ca.crt"], signer.Data["ca.key"], activation)
	if err != nil {
		return nil, time.Time{}, err
	}
	data := map[string][]byte{}
	for name, raw := range files {
		if name == "compose.override.json" {
			continue
		}
		data[strings.ReplaceAll(name, "/", "__")] = raw
	}
	material = &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace, Labels: map[string]string{ownerLabel: b.GetName()}, Annotations: map[string]string{"issued-at": time.Now().UTC().Format(time.RFC3339Nano), "expires-at": expiry.UTC().Format(time.RFC3339Nano)}}, Immutable: boolPointer(true), Data: data}
	return files, expiry, r.Create(ctx, material)
}

func (r *Reconciler) publishSHADiDirectory(ctx context.Context, namespace, binding, generation, host, prefix string, files map[string][]byte) error {
	if prefix != "verifier/" {
		return fmt.Errorf("SHADi host credentials require protected per-Pod installation")
	}
	data, public := map[string][]byte{}, map[string]string{}
	for path, raw := range files {
		if strings.HasPrefix(path, prefix) {
			name := strings.TrimPrefix(path, prefix)
			if name == "config.json" || name == "host.json" || name == "mcp.json" {
				public[name] = string(raw)
			} else {
				data[name] = raw
			}
		}
	}
	if len(data) == 0 || len(public) == 0 {
		return fmt.Errorf("incomplete SHADi generated directory")
	}
	meta := metav1.ObjectMeta{Name: shadiDirectoryName(binding, generation, host), Namespace: namespace, Labels: map[string]string{ownerLabel: binding}, Annotations: map[string]string{hashAnnotation: generation}}
	for _, object := range []client.Object{&corev1.Secret{ObjectMeta: meta, Data: data, Immutable: boolPointer(true)}, &corev1.ConfigMap{ObjectMeta: meta, Data: public, Immutable: boolPointer(true)}} {
		if err := r.upsertSHADiObject(ctx, object, binding); err != nil {
			return err
		}
	}
	return nil
}

func (r *Reconciler) upsertSHADiObject(ctx context.Context, desired client.Object, binding string) error {
	existing := desired.DeepCopyObject().(client.Object)
	err := r.Get(ctx, client.ObjectKeyFromObject(desired), existing)
	if apierrors.IsNotFound(err) {
		return r.Create(ctx, desired)
	}
	if err != nil {
		return err
	}
	if existing.GetLabels()[ownerLabel] != binding {
		return fmt.Errorf("SHADi resource ownership collision")
	}
	before := existing.DeepCopyObject().(client.Object)
	switch value := existing.(type) {
	case *appsv1.Deployment:
		value.Spec = desired.(*appsv1.Deployment).Spec
	case *corev1.Service:
		d := desired.(*corev1.Service)
		value.Spec.Selector = d.Spec.Selector
		value.Spec.Ports = d.Spec.Ports
	case *corev1.Secret:
		if !reflect.DeepEqual(value.Data, desired.(*corev1.Secret).Data) {
			return fmt.Errorf("immutable SHADi credential drift")
		}
	case *corev1.ConfigMap:
		if !reflect.DeepEqual(value.Data, desired.(*corev1.ConfigMap).Data) {
			return fmt.Errorf("immutable SHADi configuration drift")
		}
	case *networkingv1.NetworkPolicy:
		value.Spec = desired.(*networkingv1.NetworkPolicy).Spec
	}
	if reflect.DeepEqual(existing, before) {
		return nil
	}
	return r.Patch(ctx, existing, client.MergeFrom(before))
}
