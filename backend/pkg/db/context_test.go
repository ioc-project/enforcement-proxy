// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package db

import (
	"context"
	"errors"
	"testing"
)

func TestNewContextFromEnvRejectsLegacyDSNWithoutDBHost(t *testing.T) {
	t.Setenv("DB_HOST", "")
	t.Setenv("IOC_REQUEST_STORE_DSN", "postgres://legacy")

	if _, err := NewContextFromEnv(); err == nil {
		t.Fatal("expected DB_HOST to be required when only the legacy DSN is configured")
	}
}

func TestConnectContextHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	database := NewContext("127.0.0.1", "1", "test", "test", "test", false)
	if err := database.ConnectContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled connect: %v", err)
	}
}
