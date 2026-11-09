// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package bff exposes proxy-local read-only AuditRecord queries.
package bff

import (
	"context"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
)

type AuditService struct{ Store req.Reader }

func (s AuditService) List(ctx context.Context, q req.Query) (req.Page, error) {
	return s.Store.List(ctx, q)
}
func (s AuditService) Get(ctx context.Context, id string) (req.Record, error) {
	return s.Store.Get(ctx, id)
}
func (s AuditService) Filters(ctx context.Context) (req.Filters, error) { return s.Store.Filters(ctx) }
