// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package auditpipeline connects adapter tests to the real asynchronous journal
// and controller gRPC validation, with an in-memory persistence boundary.
package auditpipeline

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditjournal"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditmtls"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/bff"
	controller "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/bff/grpc"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
)

type Pipeline struct {
	Journal        auditjournal.AuditJournal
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
		return req.ErrAlreadyExists
	}
	p.records <- record
	return nil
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
	api.RegisterAuditServiceServer(server, controller.NewAuditServer(bff.AuditService{}, p))
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	p.Journal, err = auditjournal.DialAuditJournal(context.Background(), listener.Addr().String(), 16, time.Second, p, auditmtls.ClientConfig{}, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Record waits for the real evidence RPC to complete. The barrier itself
		// and its possible cancellation during Close are outside measured evidence.
		if p.dropped.Load() != 0 || p.failures.Load() != 0 {
			t.Errorf("journal dropped=%d failures=%d", p.dropped.Load(), p.failures.Load())
		}
		_ = p.Journal.Close()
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
		if err := p.Journal.Create(context.Background(), barrier); err != nil {
			t.Fatal(err)
		}
		select {
		case <-p.drained:
			return r
		case <-time.After(3 * time.Second):
			t.Fatal("journal did not finish the adapter record RPC before the barrier")
			return req.Record{}
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("controller accepted no record: dropped=%d failures=%d", p.dropped.Load(), p.failures.Load())
		return req.Record{}
	}
}
