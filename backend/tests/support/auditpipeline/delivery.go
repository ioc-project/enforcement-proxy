// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package auditpipeline connects adapter tests to the real asynchronous CFN
// delivery queue and an in-memory test receiver on the enforcement RPC.
package auditpipeline

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"

	api "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditdelivery"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type Pipeline struct {
	api.UnimplementedEnforcementServer
	Delivery       auditdelivery.Delivery
	records        chan req.Record
	dropped        atomic.Int64
	failures       atomic.Int64
	barrierID      string
	barrierPending atomic.Bool
	drained        chan struct{}
}

func (p *Pipeline) Create(_ context.Context, record req.Record) error {
	if record.ID == p.barrierID {
		// The barrier is control traffic, not another adapter evidence record.
		return nil
	}
	p.records <- record
	return nil
}
func (p *Pipeline) AppendAuditRecord(ctx context.Context, in *api.AppendAuditRecordRequest) (*api.AppendAuditRecordResponse, error) {
	record, err := auditcodec.FromProto(in.Record)
	if err != nil {
		return nil, err
	}
	if err = p.Create(ctx, record); err != nil {
		return nil, err
	}
	return &api.AppendAuditRecordResponse{AuditRecordId: record.ID}, nil
}
func (p *Pipeline) Dropped(n int64)     { p.dropped.Add(n) }
func (p *Pipeline) DeliveryFailure()    { p.failures.Add(1) }
func (p *Pipeline) QueueCapacity(int64) {}
func (p *Pipeline) QueueDepth(depth int64) {
	if depth == 0 && p.barrierPending.CompareAndSwap(true, false) {
		// The single worker cannot dequeue this barrier until the preceding
		// adapter record's RPC has returned successfully.
		close(p.drained)
	}
}

func New(t *testing.T) *Pipeline {
	t.Helper()
	p := &Pipeline{records: make(chan req.Record, 16), barrierID: uuid.NewString(), drained: make(chan struct{})}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	api.RegisterEnforcementServer(server, p)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	client := cf.NewRetryingClient(cf.Config{Address: listener.Addr().String(), AllowPlaintext: true, Timeout: time.Second})
	t.Cleanup(func() { _ = client.Close() })
	p.Delivery, err = auditdelivery.New(context.Background(), client, 16, time.Second, p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Record waits for the real evidence RPC to complete. The barrier itself
		// and its possible cancellation during Close are outside measured evidence.
		if p.dropped.Load() != 0 || p.failures.Load() != 0 {
			t.Errorf("delivery dropped=%d failures=%d", p.dropped.Load(), p.failures.Load())
		}
		_ = p.Delivery.Close()
	})
	return p
}
func (p *Pipeline) Record(t *testing.T) req.Record {
	t.Helper()
	select {
	case r := <-p.records:
		barrier := r
		barrier.ID = p.barrierID
		p.barrierPending.Store(true)
		if err := p.Delivery.Create(context.Background(), barrier); err != nil {
			t.Fatal(err)
		}
		select {
		case <-p.drained:
			return r
		case <-time.After(3 * time.Second):
			t.Fatal("delivery did not finish the adapter record RPC before the barrier")
			return req.Record{}
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("controller accepted no record: dropped=%d failures=%d", p.dropped.Load(), p.failures.Load())
		return req.Record{}
	}
}
