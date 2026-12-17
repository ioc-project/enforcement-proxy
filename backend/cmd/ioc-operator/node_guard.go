// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	typedapps "k8s.io/client-go/kubernetes/typed/apps/v1"
)

// CNI ADD runs once. A workload created before the installer is ready cannot
// acquire its signed receipt by restarting the init container.
func waitForNodeGuard(ctx context.Context, sets typedapps.DaemonSetInterface, name, revision string) error {
	if name == "" && revision == "" {
		return nil
	}
	if name == "" || revision == "" {
		return fmt.Errorf("node guard requires both DaemonSet name and revision")
	}
	err := wait.PollUntilContextTimeout(ctx, 2*time.Second, 4*time.Minute, true, func(ctx context.Context) (bool, error) {
		ds, err := sets.Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return guardInstalled(ds, revision), nil
	})
	if err != nil {
		return fmt.Errorf("waiting for node guard DaemonSet %s: %w", name, err)
	}
	return nil
}

func guardInstalled(ds *appsv1.DaemonSet, revision string) bool {
	s := ds.Status
	n := s.DesiredNumberScheduled
	return ds.DeletionTimestamp == nil && ds.Spec.Template.Annotations["ioc.cisco.com/node-guard-revision"] == revision &&
		s.ObservedGeneration == ds.Generation && n > 0 && s.CurrentNumberScheduled == n &&
		s.UpdatedNumberScheduled == n && s.NumberReady == n && s.NumberAvailable == n && s.NumberUnavailable == 0 && s.NumberMisscheduled == 0
}
