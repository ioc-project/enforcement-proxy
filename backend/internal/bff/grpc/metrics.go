// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package grpc

import (
	"context"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/bff"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
)

type MetricsServer struct {
	api.UnimplementedMetricsServiceServer
	svc bff.MetricsService
	now func() time.Time
}

func NewMetricsServer(s bff.MetricsService) *MetricsServer {
	return &MetricsServer{svc: s, now: time.Now}
}

func (s *MetricsServer) GetMetrics(ctx context.Context, in *api.GetMetricsRequest) (*api.GetMetricsResponse, error) {
	window := in.GetWindow()
	if window == "" {
		window = "24h"
	}
	var duration time.Duration
	var bucket string
	switch window {
	case "1h":
		duration, bucket = time.Hour, "hour"
	case "12h":
		duration, bucket = 12*time.Hour, "hour"
	case "24h":
		duration, bucket = 24*time.Hour, "hour"
	case "3d":
		duration, bucket = 3*24*time.Hour, "day"
	case "7d":
		duration, bucket = 7*24*time.Hour, "day"
	default:
		return nil, status.Error(codes.InvalidArgument, "window must be 1h, 12h, 24h, 3d, or 7d")
	}
	end := s.now().UTC()
	start := end.Add(-duration)
	metrics, err := s.svc.Get(ctx, start, end, bucket)
	if err != nil {
		return nil, storageError(ctx, err)
	}
	out := &api.GetMetricsResponse{
		Window: window, GeneratedAt: timestamppb.New(end), WindowStart: timestamppb.New(start),
		WindowEnd: timestamppb.New(end), ObservedRecords: metrics.ObservedRecords,
		Outcomes:            metricCountsToProto(metrics.Outcomes),
		Dispositions:        metricCountsToProto(metrics.Dispositions),
		UpstreamInvocations: metricCountsToProto(metrics.UpstreamInvocations),
		Protocols:           metricCountsToProto(metrics.Protocols),
	}
	for _, point := range metrics.Timeline {
		out.Timeline = append(out.Timeline, &api.MetricBucket{Start: timestamppb.New(point.Start), Count: point.Count})
	}
	return out, nil
}

func metricCountsToProto(counts []req.MetricCount) []*api.MetricCount {
	out := make([]*api.MetricCount, 0, len(counts))
	for _, count := range counts {
		out = append(out, &api.MetricCount{Value: count.Value, Count: count.Count})
	}
	return out
}
