// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package postgres

import (
	"context"
	"fmt"
	"time"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/db"
	"gorm.io/gorm"
)

// NewLazyRepository defers configuration, connection and migration until internal
// storage is enabled or a historical read is requested. NONE/CFN need no DB_HOST.
func NewLazyRepository() *Repository {
	return &Repository{open: func(ctx context.Context) (*gorm.DB, error) {
		database, err := db.NewContextFromEnv()
		if err != nil {
			return nil, err
		}
		if err := database.ConnectContext(ctx); err != nil {
			return nil, err
		}
		client := database.Client()
		if err := client.WithContext(ctx).AutoMigrate(&AuditRecord{}, &AuditInjectedForm{}); err != nil {
			_ = database.Disconnect()
			return nil, err
		}
		return client, nil
	}}
}

// Prepare checks availability before an internal-storage mode is activated.
// Ordinary repository operations initialize once and rely on their own SQL errors.
func (r *Repository) Prepare(ctx context.Context) error {
	if err := r.ensure(ctx); err != nil {
		return err
	}
	checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	pool, err := r.db.DB()
	if err == nil {
		err = pool.PingContext(checkCtx)
	}
	if err != nil {
		return fmt.Errorf("%w: %w", req.ErrStorageUnavailable, err)
	}
	return nil
}

// Initialization does not hold the state mutex during network I/O. Other callers
// can stop waiting when their own request is canceled.
func (r *Repository) ensure(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			return req.ErrStorageUnavailable
		}
		if r.db != nil {
			r.mu.Unlock()
			return nil
		}
		if pending := r.opening; pending != nil {
			r.mu.Unlock()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-pending:
				continue
			}
		}
		if r.open == nil {
			r.mu.Unlock()
			return req.ErrStorageUnavailable
		}
		pending := make(chan struct{})
		r.opening = pending
		r.mu.Unlock()

		initCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		client, err := r.open(initCtx)
		if err == nil {
			err = initCtx.Err()
		}
		cancel()
		r.mu.Lock()
		if err == nil && (client == nil || r.closed) {
			err = req.ErrStorageUnavailable
		}
		if err == nil {
			r.db = client
		}
		r.opening = nil
		close(pending)
		r.mu.Unlock()
		if err != nil {
			if client != nil {
				if pool, poolErr := client.DB(); poolErr == nil {
					_ = pool.Close()
				}
			}
			return fmt.Errorf("%w: %w", req.ErrStorageUnavailable, err)
		}
		return nil
	}
}

func (r *Repository) Close() error {
	r.mu.Lock()
	r.closed = true
	client := r.db
	r.mu.Unlock()
	if client == nil {
		return nil
	}
	database, err := client.DB()
	if err != nil {
		return err
	}
	return database.Close()
}
