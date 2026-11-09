// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package bff

import (
	"context"
	"testing"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
)

type fakeStore struct{ record req.Record }

func (f fakeStore) Create(context.Context, req.Record) error        { return nil }
func (f fakeStore) Update(context.Context, req.Record) error        { return nil }
func (f fakeStore) Get(context.Context, string) (req.Record, error) { return f.record, nil }
func (f fakeStore) List(context.Context, req.Query) (req.Page, error) {
	return req.Page{Records: []req.Record{f.record}, Total: 1}, nil
}
func (f fakeStore) Filters(context.Context) (req.Filters, error) {
	return req.Filters{Outcomes: []req.FilterOption{{Value: "blocked", Count: 1}}}, nil
}

func TestAuditServiceIsReadOnlyQueryLayer(t *testing.T) {
	svc := AuditService{Store: fakeStore{record: req.Record{ID: "audit"}}}
	page, err := svc.List(context.Background(), req.Query{})
	if err != nil || page.Total != 1 {
		t.Fatalf("page=%#v err=%v", page, err)
	}
	if _, err := svc.Get(context.Background(), "audit"); err != nil {
		t.Fatal(err)
	}
	if filters, err := svc.Filters(context.Background()); err != nil || len(filters.Outcomes) != 1 {
		t.Fatalf("filters=%#v err=%v", filters, err)
	}
}
