// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package cfenforcement_test

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
)

func TestGetDispositionAgainstConfiguredCF(t *testing.T) {
	address := os.Getenv("TEST_CF_ENFORCEMENT_ADDRESS")
	if address == "" {
		t.Skip("TEST_CF_ENFORCEMENT_ADDRESS is not configured")
	}
	plaintext, err := strconv.ParseBool(optionalEnv("TEST_CF_ENFORCEMENT_ALLOW_PLAINTEXT", "false"))
	if err != nil {
		t.Fatalf("TEST_CF_ENFORCEMENT_ALLOW_PLAINTEXT: %v", err)
	}
	client, err := cfenforcement.Dial(context.Background(), cfenforcement.Config{Address: address, Timeout: 2 * time.Second, AllowPlaintext: plaintext})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()
	action, err := client.GetDisposition(context.Background(), cfenforcement.Request{
		Extra:              map[string]string{cfenforcement.KeyTransport: cfenforcement.TransportHTTP},
		MASID:              requiredTestEnv(t, "TEST_CF_ENFORCEMENT_MAS_ID"),
		SourceAgentID:      requiredTestEnv(t, "TEST_CF_ENFORCEMENT_SOURCE_AGENT_ID"),
		DestinationAgentID: requiredTestEnv(t, "TEST_CF_ENFORCEMENT_DESTINATION_AGENT_ID"),
		TraceID:            requiredTestEnv(t, "TEST_CF_ENFORCEMENT_TRACE_ID"),
		SpanID:             requiredTestEnv(t, "TEST_CF_ENFORCEMENT_SPAN_ID"),
	})
	if err != nil {
		t.Fatalf("GetDisposition: %v", err)
	}
	if action != req.ActionAllow && action != req.ActionBlock {
		t.Fatalf("action=%q, want allow or block", action)
	}
}

func requiredTestEnv(t *testing.T, key string) string {
	t.Helper()
	value := os.Getenv(key)
	if value == "" {
		t.Fatalf("%s is required when TEST_CF_ENFORCEMENT_ADDRESS is set", key)
	}
	return value
}

func optionalEnv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
