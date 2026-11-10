// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"context"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
)

const shadiPodCustodyAnnotation = "ioc.cisco.com/shadi-pod-custody"

// Older candidates published stable host identities in the workload namespace.
// Remove only their exact immutable directory objects, after retiring admission
// and durably rotating the identity epoch. Host seeds now remain in protected
// controller storage and reach a qualified Pod only through its private init.
func (r *Runtime) RetirePublishedHosts(ctx context.Context, binding *unstructured.Unstructured) (bool, error) {
	options := []client.ListOption{client.InNamespace(binding.GetNamespace()), client.MatchingLabels{kube.OwnerLabel: binding.GetName()}}
	secrets, configs := &corev1.SecretList{}, &corev1.ConfigMapList{}
	if err := r.List(ctx, secrets, options...); err != nil {
		return false, err
	}
	if err := r.List(ctx, configs, options...); err != nil {
		return false, err
	}
	var retired []client.Object
	for i := range secrets.Items {
		secret := &secrets.Items[i]
		if secret.Immutable != nil && *secret.Immutable && ownedDirectory(secret, binding.GetName()) && len(secret.Data["seed"]) > 0 && len(secret.Data["did"]) > 0 && len(secret.Data["members"]) > 0 {
			retired = append(retired, secret)
		}
	}
	for i := range configs.Items {
		config := &configs.Items[i]
		if config.Immutable != nil && *config.Immutable && ownedDirectory(config, binding.GetName()) && (config.Data["host.json"] != "" || config.Data["mcp.json"] != "") {
			retired = append(retired, config)
		}
	}
	if len(retired) == 0 {
		return false, nil
	}
	if err := r.Revoke(ctx, binding, "Updating"); err != nil {
		return false, err
	}
	if binding.GetAnnotations()[shadiPodCustodyAnnotation] != "v1" {
		before := binding.DeepCopy()
		annotations := binding.GetAnnotations()
		if annotations == nil {
			annotations = map[string]string{}
		}
		epoch := annotations[shadiCredentialEpoch]
		if epoch == "" {
			epoch = "1"
		}
		n, err := strconv.ParseUint(epoch, 10, 64)
		if err != nil || n == ^uint64(0) {
			return false, fmt.Errorf("invalid SHADi credential epoch during custody retirement")
		}
		annotations[shadiCredentialEpoch] = strconv.FormatUint(n+1, 10)
		annotations[shadiPodCustodyAnnotation] = "v1"
		binding.SetAnnotations(annotations)
		if err := r.Patch(ctx, binding, client.MergeFrom(before)); err != nil {
			return false, err
		}
	}
	for _, object := range retired {
		uid, version := object.GetUID(), object.GetResourceVersion()
		if err := r.Delete(ctx, object, client.Preconditions{UID: &uid, ResourceVersion: &version}); err != nil && !apierrors.IsNotFound(err) {
			return false, err
		}
	}
	return true, nil
}

func ownedDirectory(object client.Object, binding string) bool {
	generation := object.GetAnnotations()[kube.HashAnnotation]
	if object.GetLabels()[kube.OwnerLabel] != binding || len(generation) != 64 {
		return false
	}
	if _, err := hex.DecodeString(generation); err != nil {
		return false
	}
	name := strings.TrimPrefix(object.GetName(), binding+"-")
	if name == object.GetName() || len(name) != 21 || name[8:] != "-"+generation[:12] {
		return false
	}
	_, err := hex.DecodeString(name[:8])
	return err == nil
}
