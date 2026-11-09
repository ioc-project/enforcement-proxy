// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package request

import (
	"context"
	"errors"
	"time"
)

var (
	ErrNotFound           = errors.New("audit record not found")
	ErrRecordConflict     = errors.New("audit record ID has different contents")
	ErrAlreadyExists      = errors.New("audit record already exists")
	ErrStorageUnavailable = errors.New("internal audit database is unavailable")
)

type Writer interface {
	Create(context.Context, Record) error
}

type Reader interface {
	Get(context.Context, string) (Record, error)
	List(context.Context, Query) (Page, error)
	Filters(context.Context) (Filters, error)
}

type MetricsReader interface {
	Metrics(context.Context, time.Time, time.Time, string) (Metrics, error)
}

type Repository interface {
	Writer
	Reader
}
