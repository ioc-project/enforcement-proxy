// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package activity defines the inputs and references for proposed activity publication.
package activity

import (
	"context"
	"errors"
)

var ErrUnavailable = errors.New("activity: collector unavailable")

type Reference struct{ TraceID, SpanID string }

// Snapshot is private to the held item. It contains no credential headers.
type Snapshot struct {
	Body                                                             []byte
	MASID, Source, Destination, Method, Path, Authority, ContentType string
}
type Publisher interface {
	Publish(context.Context, Snapshot, string) (Reference, error)
}
