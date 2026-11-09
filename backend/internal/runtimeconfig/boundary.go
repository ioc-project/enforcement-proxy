// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtimeconfig

import (
	"fmt"
	"strconv"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/activity"
)

type Boundary struct {
	Publisher                                 activity.Config
	HoldBudget, ExportBudget, DecisionReserve time.Duration
	MaxConcurrent                             int
}

func boundaryConfig(get func(string) string) (*Boundary, error) {
	enabled, err := strconv.ParseBool(defaultValue(get("BOUNDARY_ACTIVITY_ENABLED"), "false"))
	if err != nil {
		return nil, fmt.Errorf("invalid BOUNDARY_ACTIVITY_ENABLED")
	}
	if !enabled {
		return nil, nil
	}
	duration := func(key, def string) (time.Duration, error) {
		value, err := time.ParseDuration(defaultValue(get(key), def))
		if err != nil || value <= 0 {
			return 0, fmt.Errorf("%s must be a positive duration", key)
		}
		return value, nil
	}
	hold, err := duration("BOUNDARY_HOLD_TIMEOUT", "5s")
	if err != nil {
		return nil, err
	}
	export, err := duration("BOUNDARY_EXPORT_TIMEOUT", "1s")
	if err != nil {
		return nil, err
	}
	reserve, err := duration("BOUNDARY_DECISION_RESERVE", "1s")
	if err != nil {
		return nil, err
	}
	if export+reserve > hold {
		return nil, fmt.Errorf("boundary export and decision reserve exceed hold timeout")
	}
	concurrent, err := strconv.Atoi(defaultValue(get("BOUNDARY_MAX_CONCURRENT"), "32"))
	if err != nil || concurrent <= 0 {
		return nil, fmt.Errorf("BOUNDARY_MAX_CONCURRENT must be positive")
	}
	insecure, err := strconv.ParseBool(defaultValue(get("BOUNDARY_OTLP_ALLOW_INSECURE_LOCAL"), "false"))
	if err != nil {
		return nil, fmt.Errorf("invalid BOUNDARY_OTLP_ALLOW_INSECURE_LOCAL")
	}
	cfg := activity.Config{Endpoint: get("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT"), ServiceName: defaultValue(get("OTEL_SERVICE_NAME"), "ioc-enforcement-boundary"), AllowInsecure: insecure, MaxConcurrent: concurrent}
	// Validate without making a Collector request. Connections happen at export.
	if err := activity.ValidateConfig(cfg); err != nil {
		return nil, err
	}
	return &Boundary{Publisher: cfg, HoldBudget: hold, ExportBudget: export, DecisionReserve: reserve, MaxConcurrent: concurrent}, nil
}
