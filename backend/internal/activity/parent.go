// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package activity

import "context"

type parentReferenceKey struct{}

// WithParentReference provides IDs solely for boundary evidence parent linkage.
// It carries no sampled decision or serialized transport carrier. The boundary
// publisher's explicit AlwaysSample policy remains authoritative for evidence.
func WithParentReference(ctx context.Context, ref Reference) context.Context {
	return context.WithValue(ctx, parentReferenceKey{}, ref)
}
