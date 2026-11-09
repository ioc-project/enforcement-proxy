// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package settings

import (
	"context"
	"errors"
	"fmt"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"sync"
	"testing"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
)

func TestParseMode(t *testing.T) {
	for _, tt := range []struct {
		raw  string
		want api.AuditPersistenceMode
	}{
		{"", 2}, {" \t", 2},
		{"AUDIT_PERSISTENCE_MODE_INTERNAL", 1},
		{" AUDIT_PERSISTENCE_MODE_CFN ", 2},
		{"AUDIT_PERSISTENCE_MODE_INTERNAL_AND_CFN", 3},
		{"AUDIT_PERSISTENCE_MODE_NONE", 4},
	} {
		t.Run(tt.raw, func(t *testing.T) {
			got, err := ParseMode(tt.raw)
			if err != nil || got != tt.want {
				t.Fatalf("ParseMode(%q) = %v, %v; want %v", tt.raw, got, err, tt.want)
			}
		})
	}
	for _, raw := range []string{"AUDIT_PERSISTENCE_MODE_UNSPECIFIED", "internal", "1", "NONE", "unknown"} {
		if _, err := ParseMode(raw); err == nil {
			t.Errorf("accepted invalid environment value %q", raw)
		}
	}
}

type writerFunc func(context.Context, req.Record) error

type unavailableWriter struct {
	writerFunc
	prepares int
}

func (w *unavailableWriter) Prepare(context.Context) error {
	w.prepares++
	return req.ErrStorageUnavailable
}

func TestNoDatabaseRequiredForNoneAndCfn(t *testing.T) {
	for _, mode := range []api.AuditPersistenceMode{2, 4} {
		writer := &unavailableWriter{writerFunc: func(context.Context, req.Record) error { t.Fatal("unexpected database write"); return nil }}
		store, err := newStore(context.Background(), mode, writer)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Create(context.Background(), req.Record{}); err != nil {
			t.Fatal(err)
		}
		if writer.prepares != 0 {
			t.Fatal("disabled storage tried to connect to the database")
		}
		for _, internal := range []api.AuditPersistenceMode{1, 3} {
			if err := store.Update(context.Background(), internal); !errors.Is(err, req.ErrStorageUnavailable) {
				t.Fatalf("enabling database: %v", err)
			}
			if store.Mode() != mode {
				t.Fatal("failed database initialization changed the active mode")
			}
			if _, err := newStore(context.Background(), internal, writer); !errors.Is(err, req.ErrStorageUnavailable) {
				t.Fatalf("internal boot: %v", err)
			}
		}
	}
}

func (f writerFunc) Prepare(context.Context) error { return nil }

func (f writerFunc) Create(ctx context.Context, record req.Record) error { return f(ctx, record) }

func TestModeUpdatesControlInternalWrites(t *testing.T) {
	var stored []string
	var sent []string
	writer := writerFunc(func(_ context.Context, record req.Record) error { stored = append(stored, record.ID); return nil })
	store, err := New(context.Background(), api.AuditPersistenceMode_AUDIT_PERSISTENCE_MODE_INTERNAL, writer,
		auditClientFunc(func(_ context.Context, record req.Record) error { sent = append(sent, record.ID); return nil }))
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []api.AuditPersistenceMode{1, 2, 3, 4} {
		if err := store.Update(context.Background(), mode); err != nil {
			t.Fatal(err)
		}
		if got := store.Mode(); got != mode {
			t.Fatalf("active mode = %v, want %v", got, mode)
		}
		if err := store.Create(context.Background(), req.Record{ID: mode.String()}); err != nil {
			t.Fatal(err)
		}
	}
	if len(stored) != 2 || stored[0] != "AUDIT_PERSISTENCE_MODE_INTERNAL" || stored[1] != "AUDIT_PERSISTENCE_MODE_INTERNAL_AND_CFN" {
		t.Fatalf("internal records = %v", stored)
	}
	if len(sent) != 2 || sent[0] != "AUDIT_PERSISTENCE_MODE_CFN" || sent[1] != "AUDIT_PERSISTENCE_MODE_INTERNAL_AND_CFN" {
		t.Fatalf("CFN-selected records = %v", sent)
	}
	for _, mode := range []api.AuditPersistenceMode{0, -1, 99} {
		if err := store.Update(context.Background(), mode); err == nil {
			t.Errorf("accepted invalid mode %v", mode)
		}
		if store.Mode() != 4 {
			t.Fatal("invalid update changed the active mode")
		}
		if _, err := newStore(context.Background(), mode, writer); err == nil {
			t.Errorf("accepted invalid boot mode %v", mode)
		}
	}
}

type auditClientFunc func(context.Context, req.Record) error

func (f auditClientFunc) AppendAuditRecord(ctx context.Context, record req.Record) error {
	return f(ctx, record)
}

func TestBothDestinationsAreAttemptedIndependently(t *testing.T) {
	for _, localErr := range []error{nil, req.ErrAlreadyExists, errors.New("local failure")} {
		calls := 0
		remoteErr := errors.New("remote failure")
		store, err := New(context.Background(), 3, writerFunc(func(context.Context, req.Record) error { return localErr }),
			auditClientFunc(func(context.Context, req.Record) error { calls++; return remoteErr }))
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Create(context.Background(), req.Record{}); !errors.Is(err, remoteErr) || calls != 1 {
			t.Fatalf("both append = %v, remote attempts %d; want remote failure, 1", err, calls)
		}
		if err := store.Update(context.Background(), 2); err != nil {
			t.Fatal(err)
		}
		if err := store.Create(context.Background(), req.Record{}); !errors.Is(err, remoteErr) {
			t.Fatalf("CFN-only error = %v", err)
		}
	}
}

func TestDualDestinationRejectsLocalConflictsBeforeCFN(t *testing.T) {
	for _, conflict := range []error{req.ErrRecordConflict, fmt.Errorf("local append: %w", req.ErrRecordConflict)} {
		t.Run(conflict.Error(), func(t *testing.T) {
			original := req.Record{ID: "stable", Route: "/original"}
			var stored *req.Record
			remoteCalls := 0
			var delivered req.Record
			store, err := New(context.Background(), 3, writerFunc(func(_ context.Context, record req.Record) error {
				if stored != nil {
					if record.Route != stored.Route {
						return conflict
					}
					return req.ErrAlreadyExists
				}
				stored = &record
				return nil
			}), auditClientFunc(func(_ context.Context, record req.Record) error {
				remoteCalls++
				if remoteCalls == 1 {
					return status.Error(codes.Unavailable, "CFN offline")
				}
				delivered = record
				return nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			if err := store.Create(context.Background(), original); status.Code(err) != codes.Unavailable {
				t.Fatalf("initial partial write: %v", err)
			}
			changed := original
			changed.Route = "/changed"
			if err := store.Create(context.Background(), changed); !errors.Is(err, req.ErrRecordConflict) {
				t.Fatalf("conflict not preserved: %v", err)
			}
			if remoteCalls != 1 || stored.Route != original.Route || delivered.ID != "" {
				t.Fatalf("rejected record forwarded or local contents changed: calls=%d stored=%+v delivered=%+v", remoteCalls, stored, delivered)
			}
			if err := store.Create(context.Background(), original); err != nil {
				t.Fatalf("identical retry: %v", err)
			}
			if remoteCalls != 2 || delivered.ID != original.ID || delivered.Route != original.Route {
				t.Fatalf("identical retry not delivered: calls=%d record=%+v", remoteCalls, delivered)
			}
		})
	}
}

func TestRestartReinitializesFromEnvironment(t *testing.T) {
	raw := "AUDIT_PERSISTENCE_MODE_INTERNAL"
	mode, err := ParseMode(raw)
	if err != nil {
		t.Fatal(err)
	}
	writer := writerFunc(func(context.Context, req.Record) error { return nil })
	first, err := newStore(context.Background(), mode, writer)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Update(context.Background(), 4); err != nil {
		t.Fatal(err)
	}
	mode, err = ParseMode(raw)
	if err != nil {
		t.Fatal(err)
	}
	restarted, err := newStore(context.Background(), mode, writer)
	if err != nil {
		t.Fatal(err)
	}
	if first.Mode() != 4 || restarted.Mode() != 1 {
		t.Fatal("runtime override survived a new boot")
	}
}

func TestCanceledUpdateDoesNotChangeMode(t *testing.T) {
	store, err := newStore(context.Background(), 4, writerFunc(func(context.Context, req.Record) error { return nil }))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := store.Update(ctx, 2); !errors.Is(err, context.Canceled) || store.Mode() != 4 {
		t.Fatalf("canceled update: %v; mode %v", err, store.Mode())
	}
}

func TestInternalWriterErrorsArePreserved(t *testing.T) {
	for _, want := range []error{req.ErrAlreadyExists, errors.New("database unavailable")} {
		store, err := newStore(context.Background(), 1, writerFunc(func(context.Context, req.Record) error { return want }))
		if err != nil {
			t.Fatal(err)
		}
		for _, mode := range []api.AuditPersistenceMode{1} {
			if err := store.Update(context.Background(), mode); err != nil {
				t.Fatal(err)
			}
			if got := store.Create(context.Background(), req.Record{}); !errors.Is(got, want) {
				t.Fatalf("error = %v, want %v", got, want)
			}
		}
	}
}

func TestUpdateDoesNotRetargetAnInFlightAppend(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	store, err := newStore(context.Background(), 1, writerFunc(func(context.Context, req.Record) error { close(entered); <-release; return nil }))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- store.Create(context.Background(), req.Record{}) }()
	<-entered
	if err := store.Update(context.Background(), 4); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// A second append under NONE must not enter the internal writer again.
	if err := store.Create(context.Background(), req.Record{}); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentReadsUpdatesAndAppends(t *testing.T) {
	store, err := newStore(context.Background(), 1, writerFunc(func(context.Context, req.Record) error { return nil }))
	if err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	for n := 0; n < 8; n++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for n := 0; n < 100; n++ {
				if err := store.Update(context.Background(), api.AuditPersistenceMode(n%4+1)); err != nil {
					t.Error(err)
					return
				}
				if mode := store.Mode(); mode < 1 || mode > 4 {
					t.Errorf("invalid active mode %v", mode)
					return
				}
				if err := store.Create(context.Background(), req.Record{}); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	workers.Wait()
}

func newStore(ctx context.Context, mode api.AuditPersistenceMode, writer LocalWriter) (*Store, error) {
	return New(ctx, mode, writer, auditClientFunc(func(context.Context, req.Record) error { return nil }))
}

func TestDualDestinationPartialWritesNeedBothReceipts(t *testing.T) {
	for _, first := range []string{"local", "CFN"} {
		t.Run(first, func(t *testing.T) {
			localStored, remoteStored := false, false
			attempt := 0
			store, err := New(context.Background(), 3, writerFunc(func(context.Context, req.Record) error {
				if attempt == 1 && first == "CFN" {
					return status.Error(codes.Unavailable, "local offline")
				}
				if localStored {
					return req.ErrAlreadyExists
				}
				localStored = true
				return nil
			}), auditClientFunc(func(context.Context, req.Record) error {
				if attempt == 1 && first == "local" {
					return status.Error(codes.Unavailable, "CF offline")
				}
				remoteStored = true
				return nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			attempt = 1
			if err = store.Create(context.Background(), req.Record{ID: "stable"}); status.Code(err) != codes.Unavailable {
				t.Fatalf("partial write acknowledged: %v", err)
			}
			attempt = 2
			if err = store.Create(context.Background(), req.Record{ID: "stable"}); err != nil {
				t.Fatal(err)
			}
			if !localStored || !remoteStored {
				t.Fatal("missing destination")
			}
		})
	}
}

func TestCFNModeRequiresConfiguredDestination(t *testing.T) {
	writer := writerFunc(func(context.Context, req.Record) error { return nil })
	client := cfenforcement.NewRetryingClient(cfenforcement.Config{})
	defer client.Close()
	store, err := New(context.Background(), 4, writer, client)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Update(context.Background(), 2); status.Code(err) != codes.FailedPrecondition || store.Mode() != 4 {
		t.Fatalf("unconfigured destination activated: %v, %v", err, store.Mode())
	}
	if _, err = New(context.Background(), 3, writer, client); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("unconfigured dual boot accepted: %v", err)
	}
}
