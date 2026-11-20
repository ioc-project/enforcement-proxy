// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package install

import (
	"context"
	"fmt"
	"reflect"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
)

type Store struct{ client.Client }

func (r *Store) Upsert(ctx context.Context, desired client.Object, binding string) error {
	existing := desired.DeepCopyObject().(client.Object)
	err := r.Get(ctx, client.ObjectKeyFromObject(desired), existing)
	if apierrors.IsNotFound(err) {
		return r.Create(ctx, desired)
	}
	if err != nil {
		return err
	}
	if existing.GetLabels()[kube.OwnerLabel] != binding {
		return fmt.Errorf("resource ownership collision")
	}
	before := existing.DeepCopyObject().(client.Object)
	switch target := existing.(type) {
	case *corev1.ConfigMap:
		if target.Data == nil {
			target.Data = map[string]string{}
		}
		target.Data["sidecar-spec.yaml"] = desired.(*corev1.ConfigMap).Data["sidecar-spec.yaml"]
		if value, present := desired.(*corev1.ConfigMap).Data["mcp-loopback.json"]; present {
			target.Data["mcp-loopback.json"] = value
		} else {
			delete(target.Data, "mcp-loopback.json")
		}
		if value, present := desired.(*corev1.ConfigMap).Data["activation-kubernetes.json"]; present {
			target.Data["activation-kubernetes.json"] = value
		} else {
			delete(target.Data, "activation-kubernetes.json")
		}
		if value, present := desired.(*corev1.ConfigMap).Data["provider-tls.json"]; present {
			target.Data["provider-tls.json"] = value
		} else {
			delete(target.Data, "provider-tls.json")
		}
		if value, present := desired.(*corev1.ConfigMap).Data["local-workload.json"]; present {
			target.Data["local-workload.json"] = value
		} else {
			delete(target.Data, "local-workload.json")
		}
	case *unstructured.Unstructured:
		target.Object["spec"] = desired.(*unstructured.Unstructured).Object["spec"]
	}
	if reflect.DeepEqual(existing, before) {
		return nil
	}
	return r.Patch(ctx, existing, client.MergeFrom(before))
}
