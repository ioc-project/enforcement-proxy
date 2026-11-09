// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"time"
)

// Watches are wake-up hints. Activation is renewed only from direct, bounded
// API reads, so a disconnected informer cannot renew cached topology forever.
func (r *Reconciler) Get(ctx context.Context, key client.ObjectKey, object client.Object, options ...client.GetOption) error {
	reader := r.observationReader
	if reader == nil {
		reader = r.Client
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return reader.Get(ctx, key, object, options...)
}
func (r *Reconciler) List(ctx context.Context, list client.ObjectList, options ...client.ListOption) error {
	reader := r.observationReader
	if reader == nil {
		reader = r.Client
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return reader.List(ctx, list, options...)
}
