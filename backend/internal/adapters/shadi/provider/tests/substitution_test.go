// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package provider_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/activity"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type publisherFunc func(context.Context, activity.Snapshot, string) (activity.Reference, error)

func (f publisherFunc) Publish(ctx context.Context, s activity.Snapshot, p string) (activity.Reference, error) {
	return f(ctx, s, p)
}

func TestProviderActivitySubstitutionCannotAuthorizeDifferentContent(t *testing.T) {
	var effects atomic.Int32
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { effects.Add(1) }))
	defer receiver.Close()
	published := map[string]string{}
	var sequence int
	publisher := publisherFunc(func(ctx context.Context, s activity.Snapshot, parent string) (activity.Reference, error) {
		sequence++
		span := fmt.Sprintf("%016x", sequence)
		published[span] = string(s.Body)
		return activity.Reference{TraceID: strings.Repeat("1", 32), SpanID: span}, nil
	})
	h, _, _ := fixtureWithPublisher(t, receiver.URL+"/v1/chat/completions", func(ctx context.Context, r cf.Request) (req.Action, error) {
		body, ok := published[r.SpanID]
		if !ok {
			t.Fatal("authorization did not use freshly published held content")
		}
		if strings.Contains(body, "sensitive") {
			return req.ActionBlock, nil
		}
		return req.ActionAllow, nil
	}, publisher)
	defer h.Close()
	for i, body := range []string{`{"messages":[{"role":"user","content":"neutral"}]}`, `{"messages":[{"role":"user","content":"sensitive"}]}`, `{"messages":[{"role":"user","content":"sensitive"}]}`} {
		r := request()
		r.Body = io.NopCloser(strings.NewReader(body))
		if i == 2 {
			r.Header.Set("Traceparent", "00-"+strings.Repeat("1", 32)+"-0000000000000001-01")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		want := http.StatusForbidden
		if i == 0 {
			want = http.StatusOK
		}
		if w.Code != want {
			t.Fatalf("request %d status=%d want=%d", i, w.Code, want)
		}
	}
	if effects.Load() != 1 || len(published) != 3 {
		t.Fatalf("effects=%d publications=%d", effects.Load(), len(published))
	}
}

func TestProviderExportFailureNeverCallsCFOrUpstream(t *testing.T) {
	var decisions, effects atomic.Int32
	receiver := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		effects.Add(1)
	}))
	defer receiver.Close()
	publisher := publisherFunc(func(context.Context, activity.Snapshot, string) (activity.Reference, error) {
		return activity.Reference{}, activity.ErrUnavailable
	})
	h, _, _ := fixtureWithPublisher(t, receiver.URL+"/v1/chat/completions",
		func(context.Context, cf.Request) (req.Action, error) {
			decisions.Add(1)
			return req.ActionAllow, nil
		}, publisher)
	defer h.Close()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, request())
	if w.Code != http.StatusServiceUnavailable || decisions.Load() != 0 || effects.Load() != 0 {
		t.Fatalf("publication failure escaped: status=%d decisions=%d effects=%d",
			w.Code, decisions.Load(), effects.Load())
	}
}
