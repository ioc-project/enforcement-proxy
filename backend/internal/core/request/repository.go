// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package request

import "context"

// Writer accepts final evidence without requiring a persistence implementation.
type Writer interface {
	Create(context.Context, Record) error
}
