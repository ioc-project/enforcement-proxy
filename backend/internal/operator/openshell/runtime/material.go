// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"context"
	"encoding/json"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	nativeopenshell "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell"
)

func (r *Runtime) Material(ctx context.Context, b *unstructured.Unstructured) (nativeopenshell.Material, error) {
	m := nativeopenshell.Material{Name: b.GetName(), Namespace: b.GetNamespace(), GatewayID: b.GetName(), Audience: "urn:ioc:openshell:" + b.GetName()}
	if b.GetUID() == "" {
		return m, fmt.Errorf("OpenShell material requires protected binding UID")
	}
	secret := &corev1.Secret{}
	err := r.Get(ctx, types.NamespacedName{Namespace: m.Namespace, Name: m.Name + "-trust"}, secret)
	if apierrors.IsNotFound(err) {
		if b.GetAnnotations()[nativeopenshell.MaterialIssuedAnnotation] == "true" {
			return m, fmt.Errorf("OpenShell signing trust lost; recovery required")
		}
		data, err := nativeopenshell.NewTrust(m.Name, m.Namespace)
		if err != nil {
			return m, err
		}
		secret = &corev1.Secret{ObjectMeta: nativeopenshell.ObjectMeta(b, m.Name+"-trust"), Data: data, Immutable: boolPointer(true)}
		raw, _ := json.Marshal(data)
		secret.Annotations[nativeopenshell.TrustHashAnnotation] = common.Hash(raw)
		if err = r.Create(ctx, secret); err != nil {
			return m, err
		}
	} else if err != nil {
		return m, err
	}
	if secret.Labels[kube.OwnerLabel] != m.Name || secret.Annotations[nativeopenshell.BindingUIDAnnotation] != string(b.GetUID()) || secret.Immutable == nil || !*secret.Immutable {
		return m, fmt.Errorf("OpenShell trust ownership differs")
	}
	raw, _ := json.Marshal(secret.Data)
	if secret.Annotations[nativeopenshell.TrustHashAnnotation] != common.Hash(raw) {
		return m, fmt.Errorf("OpenShell trust integrity differs")
	}
	expiry, err := nativeopenshell.ValidateTrust(secret.Data, m.Name, m.Namespace)
	if err != nil {
		return m, err
	}
	if b.GetAnnotations()[nativeopenshell.MaterialIssuedAnnotation] != "true" {
		before := b.DeepCopy()
		annotations := b.GetAnnotations()
		if annotations == nil {
			annotations = map[string]string{}
		}
		annotations[nativeopenshell.MaterialIssuedAnnotation] = "true"
		b.SetAnnotations(annotations)
		if err = r.Patch(ctx, b, client.MergeFrom(before)); err != nil {
			return m, err
		}
	}
	m.Trust = secret
	m.ExpiresAt = expiry
	return m, nil
}

func boolPointer(v bool) *bool { return &v }
