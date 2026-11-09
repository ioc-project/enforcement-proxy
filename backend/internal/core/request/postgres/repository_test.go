// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package postgres

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/settings"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"github.com/google/uuid"
	driverpostgres "gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestOptionsRejectsUnknownColumn(t *testing.T) {
	r := &Repository{}
	_, err := r.options(context.Background(), "malicious_column")
	if err == nil {
		t.Fatal("options: expected error for unknown column, got nil")
	}
}

// Losing this map would leave persisted evidence unable to identify the SLIM
// session that was submitted to CF.
func TestModelRoundTripPreservesAuditMetadata(t *testing.T) {
	for name, record := range map[string]req.Record{
		"extra": {ID: "audit-extra", RecordedAt: time.Date(2026, time.September, 15, 12, 0, 0, 0, time.UTC),
			Extra: map[string]string{"ioc.transport": "slim", "ioc.slim.session_id": "session-42"}},
		"boundary": {ID: "audit-boundary", BoundaryEvidence: map[string]string{"export_outcome": "accepted", "producer": "envoy_boundary"}},
	} {
		t.Run(name, func(t *testing.T) {
			got := fromModel(toModel(record), nil)
			if !maps.Equal(got.Extra, record.Extra) || !maps.Equal(got.BoundaryEvidence, record.BoundaryEvidence) {
				t.Fatalf("metadata lost: got=%+v want=%+v", got, record)
			}
		})
	}
}

func TestAuditFlowSummaryPreservesEndpointRoles(t *testing.T) {
	row := auditFlowRow{
		Sources:      json.RawMessage(`["planner","executor","planner",""]`),
		Destinations: json.RawMessage(`["tool","executor","tool",null]`),
	}
	summary := row.summary()
	if !reflect.DeepEqual(summary.SourceAgentIDs, []string{"executor", "planner"}) {
		t.Fatalf("sources = %v", summary.SourceAgentIDs)
	}
	if !reflect.DeepEqual(summary.DestinationAgentIDs, []string{"executor", "tool"}) {
		t.Fatalf("destinations = %v", summary.DestinationAgentIDs)
	}
	if !reflect.DeepEqual(summary.AgentIDs, []string{"executor", "planner", "tool"}) {
		t.Fatalf("agents = %v", summary.AgentIDs)
	}
}

type availabilityDriver struct{ down *atomic.Bool }
type availabilityConn struct{ down *atomic.Bool }

func (d availabilityDriver) Open(string) (driver.Conn, error) { return availabilityConn(d), nil }
func (c availabilityConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("queries not supported by ping fixture")
}
func (c availabilityConn) Close() error { return nil }
func (c availabilityConn) Begin() (driver.Tx, error) {
	return nil, errors.New("transactions not supported by ping fixture")
}
func (c availabilityConn) Ping(context.Context) error {
	if c.down.Load() {
		return errors.New("database went offline")
	}
	return nil
}

func TestInternalReactivationChecksPreviouslyOpenedDatabase(t *testing.T) {
	var down atomic.Bool
	name := "audit-availability-" + uuid.NewString()
	sql.Register(name, availabilityDriver{down: &down})
	pool, err := sql.Open(name, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	client, err := gorm.Open(driverpostgres.New(driverpostgres.Config{Conn: pool}), &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	store, err := settings.New(context.Background(), 1, NewRepository(client), cfenforcement.NewRetryingClient(cfenforcement.Config{}))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(context.Background(), 4); err != nil {
		t.Fatal(err)
	}
	down.Store(true)
	if err := store.Update(context.Background(), 1); !errors.Is(err, req.ErrStorageUnavailable) {
		t.Fatalf("reactivation with offline database: %v", err)
	}
	if store.Mode() != 4 {
		t.Fatal("failed reactivation changed the mode")
	}
	down.Store(false)
	if err := store.Update(context.Background(), 1); err != nil {
		t.Fatalf("database recovery: %v", err)
	}
}

func TestLazyRepositoryDefersConfigurationAndReportsUnavailableReads(t *testing.T) {
	t.Setenv("DB_HOST", "")
	repo := NewLazyRepository()
	if repo.db != nil {
		t.Fatal("constructor opened a database")
	}
	ctx := context.Background()
	reads := []func() error{
		func() error { _, err := repo.Get(ctx, "record"); return err },
		func() error { _, err := repo.List(ctx, req.Query{}); return err },
		func() error { _, err := repo.Filters(ctx); return err },
		func() error { _, err := repo.Metrics(ctx, time.Now(), time.Now(), "hour"); return err },
		func() error { _, err := repo.ListAuditFlows(ctx, req.AuditFlowQuery{}); return err },
		func() error { _, err := repo.GetAuditFlow(ctx, "trace"); return err },
		func() error { _, err := repo.AuditFlowFilters(ctx, req.AuditFlowQuery{}); return err },
		func() error { _, err := repo.ListAuditFlowRecords(ctx, "trace", 10, 0); return err },
	}
	for _, read := range reads {
		if err := read(); !errors.Is(err, req.ErrStorageUnavailable) {
			t.Fatalf("read without database: %v", err)
		}
	}
	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestLazyRepositoryRetriesInitializationAndSerializesConcurrentOpens(t *testing.T) {
	calls := 0
	repo := &Repository{open: func(context.Context) (*gorm.DB, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("temporary database outage")
		}
		return &gorm.DB{}, nil
	}}
	if err := repo.ensure(context.Background()); !errors.Is(err, req.ErrStorageUnavailable) {
		t.Fatalf("initial outage: %v", err)
	}
	var workers sync.WaitGroup
	for n := 0; n < 12; n++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			if err := repo.ensure(context.Background()); err != nil {
				t.Error(err)
			}
		}()
	}
	workers.Wait()
	if calls != 2 {
		t.Fatalf("database initialization attempts = %d, want 2", calls)
	}
}

func TestLazyRepositoryCanceledPreparationDoesNotConnect(t *testing.T) {
	repo := &Repository{open: func(context.Context) (*gorm.DB, error) {
		t.Fatal("canceled preparation opened a database")
		return nil, nil
	}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := repo.Prepare(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation = %v", err)
	}
}

func TestWaitingForInitializationHonorsCallerCancellation(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	repo := &Repository{open: func(context.Context) (*gorm.DB, error) {
		close(entered)
		<-release
		return nil, errors.New("database unavailable")
	}}
	done := make(chan error, 1)
	go func() { done <- repo.ensure(context.Background()) }()
	<-entered
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	waiting := make(chan error, 1)
	go func() { waiting <- repo.ensure(ctx) }()
	select {
	case err := <-waiting:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("waiting initialization: %v", err)
		}
	case <-time.After(time.Second):
		t.Error("initialization wait ignored its caller deadline")
	}
	close(release)
	<-done
}
