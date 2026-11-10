// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package state

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	nativeopenshell "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell"
	native "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/native"
)

func ReadReceipt(ctx context.Context, r client.Reader, b *unstructured.Unstructured) (Receipt, bool, error) {
	var receipt Receipt
	secret := &corev1.Secret{}
	err := r.Get(ctx, client.ObjectKey{Namespace: b.GetNamespace(), Name: b.GetName() + "-receipt"}, secret)
	if apierrors.IsNotFound(err) {
		if b.GetAnnotations()["ioc.cisco.com/openshell-receipt-issued"] == "true" {
			return receipt, false, errors.New("issued native receipt is missing")
		}
		return receipt, false, nil
	}
	if err != nil {
		return receipt, false, err
	}
	if secret.UID == "" || secret.Labels[kube.OwnerLabel] != b.GetName() || secret.Annotations[nativeopenshell.BindingUIDAnnotation] != string(b.GetUID()) || secret.DeletionTimestamp != nil {
		return receipt, false, errors.New("native receipt ownership differs")
	}
	raw := secret.Data["receipt.json"]
	if len(raw) > 1<<20 || native.Decode(raw, &receipt) != nil {
		return receipt, false, errors.New("invalid native receipt")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&receipt) != nil {
		return receipt, false, errors.New("invalid native receipt fields")
	}
	if receipt.Version != 1 || receipt.Owner != Owner(b) || !common.Digest.MatchString(receipt.Generation) || receipt.Sandboxes == nil || receipt.Tunnels == nil || receipt.Gateway["gateway"] != "kubernetes" || receipt.Gateway["endpoint"] != "https://"+b.GetName()+"-gateway."+b.GetNamespace()+".svc:8080" {
		return receipt, false, errors.New("native receipt provenance differs")
	}
	seen := map[string]bool{}
	for key, s := range receipt.Sandboxes {
		if !kube.SafeName(key) || s.Service == "" || s.WorkloadRef != "kubernetes:"+b.GetNamespace()+"/Deployment:"+s.Service || len(s.Name) > 19 || !kube.SafeName(s.Name) || seen[s.Name] || (s.ID != "" && !native.UUID.MatchString(s.ID)) {
			return receipt, false, errors.New("invalid native sandbox receipt")
		}
		seen[s.Name] = true
	}
	return receipt, true, nil
}

func SaveReceipt(ctx context.Context, r client.Client, b *unstructured.Unstructured, receipt Receipt) error {
	raw, err := json.Marshal(receipt)
	if err != nil || len(raw) > 1<<20 {
		return errors.New("native receipt exceeds limit")
	}
	key := client.ObjectKey{Namespace: b.GetNamespace(), Name: b.GetName() + "-receipt"}
	secret := &corev1.Secret{}
	err = r.Get(ctx, key, secret)
	if apierrors.IsNotFound(err) {
		if b.GetAnnotations()["ioc.cisco.com/openshell-receipt-issued"] == "true" {
			return errors.New("native receipt recovery required")
		}
		secret = &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name, Labels: map[string]string{kube.OwnerLabel: b.GetName()}, Annotations: map[string]string{nativeopenshell.BindingUIDAnnotation: string(b.GetUID())}}, Data: map[string][]byte{"receipt.json": raw}}
		if err := r.Create(ctx, secret); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else {
		if secret.Labels[kube.OwnerLabel] != b.GetName() || secret.Annotations[nativeopenshell.BindingUIDAnnotation] != string(b.GetUID()) || secret.DeletionTimestamp != nil {
			return errors.New("native receipt ownership differs")
		}
		if !bytes.Equal(secret.Data["receipt.json"], raw) {
			before := secret.DeepCopy()
			secret.Data = map[string][]byte{"receipt.json": raw}
			if err := r.Patch(ctx, secret, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})); err != nil {
				return err
			}
		}
	}
	if b.GetAnnotations()["ioc.cisco.com/openshell-receipt-issued"] != "true" {
		before := b.DeepCopy()
		annotations := b.GetAnnotations()
		if annotations == nil {
			annotations = map[string]string{}
		}
		annotations["ioc.cisco.com/openshell-receipt-issued"] = "true"
		b.SetAnnotations(annotations)
		return r.Patch(ctx, b, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
	}
	return nil
}
