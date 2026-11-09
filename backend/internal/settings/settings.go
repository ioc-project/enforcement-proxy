// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package settings owns process-local mediation-core settings and audit routing.
package settings

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type Store struct {
	mode   atomic.Int32
	writer LocalWriter
	cfn    cfenforcement.AuditClient
}

type LocalWriter interface {
	req.Writer
	Prepare(context.Context) error
}

func ParseMode(raw string) (api.AuditPersistenceMode, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return api.AuditPersistenceMode_AUDIT_PERSISTENCE_MODE_CFN, nil
	}
	value, ok := api.AuditPersistenceMode_value[raw]
	mode := api.AuditPersistenceMode(value)
	if !ok || !validMode(mode) {
		return 0, fmt.Errorf("AUDIT_PERSISTENCE_MODE must be INTERNAL, CFN, INTERNAL_AND_CFN or NONE using the full AUDIT_PERSISTENCE_MODE_ enum symbol")
	}
	return mode, nil
}

func New(ctx context.Context, mode api.AuditPersistenceMode, writer LocalWriter, cfn cfenforcement.AuditClient) (*Store, error) {
	if !validMode(mode) {
		return nil, fmt.Errorf("invalid audit persistence mode %d", mode)
	}
	if writer == nil {
		return nil, fmt.Errorf("internal audit writer is required")
	}
	if cfn == nil {
		return nil, fmt.Errorf("CFN audit client is required")
	}
	store := &Store{writer: writer, cfn: cfn}
	if err := store.Update(ctx, mode); err != nil {
		return nil, err
	}
	return store, nil
}

func (s *Store) Mode() api.AuditPersistenceMode { return api.AuditPersistenceMode(s.mode.Load()) }

func (s *Store) Update(ctx context.Context, mode api.AuditPersistenceMode) error {
	if !validMode(mode) {
		return fmt.Errorf("invalid audit persistence mode %d", mode)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if mode == api.AuditPersistenceMode_AUDIT_PERSISTENCE_MODE_CFN || mode == api.AuditPersistenceMode_AUDIT_PERSISTENCE_MODE_INTERNAL_AND_CFN {
		if validator, ok := s.cfn.(interface{ ValidateAuditDestination() error }); ok {
			if err := validator.ValidateAuditDestination(); err != nil {
				return err
			}
		}
	}
	if mode == api.AuditPersistenceMode_AUDIT_PERSISTENCE_MODE_INTERNAL || mode == api.AuditPersistenceMode_AUDIT_PERSISTENCE_MODE_INTERNAL_AND_CFN {
		if err := s.writer.Prepare(ctx); err != nil {
			return err
		}
	}
	if previous := s.mode.Swap(int32(mode)); previous != int32(mode) {
		logMode(mode)
	}
	return nil
}

// Create snapshots the active mode once. Updates do not interrupt a write that
// has already selected the internal destination. No additional queue is added.
func (s *Store) Create(ctx context.Context, record req.Record) error {
	mode := s.Mode()
	var localErr error
	if mode == api.AuditPersistenceMode_AUDIT_PERSISTENCE_MODE_INTERNAL || mode == api.AuditPersistenceMode_AUDIT_PERSISTENCE_MODE_INTERNAL_AND_CFN {
		localErr = s.writer.Create(ctx, record)
		if errors.Is(localErr, req.ErrRecordConflict) {
			return localErr
		}
	}
	if mode == api.AuditPersistenceMode_AUDIT_PERSISTENCE_MODE_CFN || mode == api.AuditPersistenceMode_AUDIT_PERSISTENCE_MODE_INTERNAL_AND_CFN {
		// A local duplicate must not mask a remote failure on a partial-write retry.
		remoteErr := s.cfn.AppendAuditRecord(ctx, record)
		if remoteErr != nil {
			return remoteErr
		}
		if errors.Is(localErr, req.ErrAlreadyExists) {
			return nil
		}
	}

	return localErr
}

func validMode(mode api.AuditPersistenceMode) bool {
	switch mode {
	case api.AuditPersistenceMode_AUDIT_PERSISTENCE_MODE_INTERNAL,
		api.AuditPersistenceMode_AUDIT_PERSISTENCE_MODE_CFN,
		api.AuditPersistenceMode_AUDIT_PERSISTENCE_MODE_INTERNAL_AND_CFN,
		api.AuditPersistenceMode_AUDIT_PERSISTENCE_MODE_NONE:
		return true
	default:
		return false
	}
}

func logMode(mode api.AuditPersistenceMode) {
	slog.Info("audit persistence mode activated", "mode", mode.String())
}
