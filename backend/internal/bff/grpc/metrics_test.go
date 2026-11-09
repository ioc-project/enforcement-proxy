// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package grpc

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/bff"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
)

type metricsStore struct {
	start, end time.Time
	bucket     string
	result     req.Metrics
	err        error
}

func (s *metricsStore) Metrics(_ context.Context, start, end time.Time, bucket string) (req.Metrics, error) {
	s.start, s.end, s.bucket = start, end, bucket
	return s.result, s.err
}

func TestGetMetricsRejectsUnsupportedWindow(t *testing.T) {
	store := &metricsStore{}
	server := NewMetricsServer(bff.MetricsService{Store: store})
	_, err := server.GetMetrics(context.Background(), &api.GetMetricsRequest{Window: "all"})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("code = %s, want InvalidArgument", status.Code(err))
	}
	if !store.start.IsZero() {
		t.Fatal("repository was called for an unsupported window")
	}
}

func TestGetMetricsSupportsDashboardWindows(t *testing.T) {
	now := time.Date(2026, time.October, 1, 12, 15, 0, 0, time.UTC)
	tests := []struct {
		window   string
		duration time.Duration
		bucket   string
	}{
		{window: "1h", duration: time.Hour, bucket: "hour"},
		{window: "12h", duration: 12 * time.Hour, bucket: "hour"},
		{window: "24h", duration: 24 * time.Hour, bucket: "hour"},
		{window: "3d", duration: 3 * 24 * time.Hour, bucket: "day"},
		{window: "7d", duration: 7 * 24 * time.Hour, bucket: "day"},
	}
	for _, test := range tests {
		t.Run(test.window, func(t *testing.T) {
			store := &metricsStore{}
			server := NewMetricsServer(bff.MetricsService{Store: store})
			server.now = func() time.Time { return now }

			out, err := server.GetMetrics(context.Background(), &api.GetMetricsRequest{Window: test.window})
			if err != nil {
				t.Fatal(err)
			}
			if store.bucket != test.bucket || !store.start.Equal(now.Add(-test.duration)) || !store.end.Equal(now) {
				t.Fatalf("query = (%s, %s, %q)", store.start, store.end, store.bucket)
			}
			if out.GetWindow() != test.window {
				t.Fatalf("window = %q, want %q", out.GetWindow(), test.window)
			}
		})
	}
}

func TestGetMetricsReturnsPersistedEvidenceCounts(t *testing.T) {
	now := time.Date(2026, time.October, 1, 12, 15, 0, 0, time.UTC)
	store := &metricsStore{result: req.Metrics{
		ObservedRecords: 3,
		Outcomes:        []req.MetricCount{{Value: "allowed", Count: 2}, {Value: "blocked", Count: 1}},
		Timeline:        []req.MetricBucket{{Start: now.Add(-time.Hour), Count: 3}},
	}}
	server := NewMetricsServer(bff.MetricsService{Store: store})
	server.now = func() time.Time { return now }

	out, err := server.GetMetrics(context.Background(), &api.GetMetricsRequest{Window: "24h"})
	if err != nil {
		t.Fatal(err)
	}
	if store.bucket != "hour" || !store.start.Equal(now.Add(-24*time.Hour)) || !store.end.Equal(now) {
		t.Fatalf("query = (%s, %s, %q)", store.start, store.end, store.bucket)
	}
	if out.GetObservedRecords() != 3 || len(out.GetOutcomes()) != 2 || out.GetOutcomes()[1].GetValue() != "blocked" || len(out.GetTimeline()) != 1 {
		t.Fatalf("snapshot = %v", out)
	}
}

func TestMetricsHTTPRouteAndRepositoryFailure(t *testing.T) {
	store := &metricsStore{err: errors.New("database unavailable")}
	server := NewMetricsServer(bff.MetricsService{Store: store})
	mux := runtime.NewServeMux()
	if err := api.RegisterMetricsServiceHandlerServer(context.Background(), mux, server); err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/metrics?window=7d", nil))
	if response.Code != http.StatusInternalServerError || store.bucket != "day" {
		t.Fatalf("HTTP %d, bucket %q: %s", response.Code, store.bucket, response.Body)
	}
	store.err = nil
	store.result.ObservedRecords = 4
	response = httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/metrics", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("HTTP %d: %s", response.Code, response.Body)
	}
	snapshot := &api.GetMetricsResponse{}
	if err := protojson.Unmarshal(response.Body.Bytes(), snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.GetWindow() != "24h" || snapshot.GetObservedRecords() != 4 {
		t.Fatalf("snapshot = %v", snapshot)
	}
}
