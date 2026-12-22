// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package runtimegate

import (
	"sync/atomic"
	"time"
)

const leaseMargin = 20 * time.Second

var maxLease atomic.Int64

func LeaseFor(cfTimeout time.Duration) time.Duration {
	return max(DefaultMaxLease, cfTimeout+leaseMargin)
}

// SetMaxLease is a process-wide setting: call it once at startup. Zero restores DefaultMaxLease.
func SetMaxLease(value time.Duration) { maxLease.Store(int64(value)) }

func MaxLease() time.Duration {
	if value := time.Duration(maxLease.Load()); value > 0 {
		return value
	}
	return DefaultMaxLease
}
