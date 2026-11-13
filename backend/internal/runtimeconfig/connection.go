// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtimeconfig

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

// ConnectionConfig contains the shared CF connection and bounded audit delivery settings.
// It does not configure body capture, failure posture or activity publication.
type ConnectionConfig struct {
	CF                 cf.Config
	AuditQueueCapacity int
	AuditRPCTimeout    time.Duration
}

// ConnectionFromEnv loads CF connection and audit delivery without capture settings.
func ConnectionFromEnv(getenv func(string) string) (ConnectionConfig, error) {
	if strings.TrimSpace(getenv("CF_ENFORCEMENT_ADDRESS")) == "" {
		return ConnectionConfig{}, fmt.Errorf("CF_ENFORCEMENT_ADDRESS is required")
	}
	c := ConnectionConfig{AuditQueueCapacity: 256, AuditRPCTimeout: 2 * time.Second}
	if raw := strings.TrimSpace(getenv("AUDIT_QUEUE_CAPACITY")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value <= 0 {
			return ConnectionConfig{}, fmt.Errorf("AUDIT_QUEUE_CAPACITY must be a positive integer")
		}
		c.AuditQueueCapacity = value
	}
	if raw := strings.TrimSpace(getenv("AUDIT_RPC_TIMEOUT")); raw != "" {
		value, err := time.ParseDuration(raw)
		if err != nil || value <= 0 {
			return ConnectionConfig{}, fmt.Errorf("AUDIT_RPC_TIMEOUT must be a positive duration")
		}
		c.AuditRPCTimeout = value
	}
	var err error
	c.CF, err = cf.ConfigFromEnv(getenv)
	if err != nil {
		return ConnectionConfig{}, err
	}
	return c, nil
}
