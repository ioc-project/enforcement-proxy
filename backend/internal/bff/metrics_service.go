// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package bff

import (
	"context"
	"time"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
)

// MetricsService reads aggregates from the controller's persisted evidence.
type MetricsService struct{ Store req.MetricsReader }

func (s MetricsService) Get(ctx context.Context, start, end time.Time, bucket string) (req.Metrics, error) {
	return s.Store.Metrics(ctx, start, end, bucket)
}
