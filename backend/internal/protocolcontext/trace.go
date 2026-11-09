// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package protocolcontext resolves application-owned activity references without
// publishing content, creating spans, or changing transport carriers.
package protocolcontext

import (
	"encoding/hex"
	"strings"
)

func ValidTraceparent(value string) (string, bool) {
	parts := strings.Split(value, "-")
	if len(parts) != 4 || len(parts[0]) != 2 || len(parts[1]) != 32 || len(parts[2]) != 16 || len(parts[3]) != 2 || strings.EqualFold(parts[0], "ff") {
		return "", false
	}
	if _, err := hex.DecodeString(parts[0] + parts[1] + parts[2] + parts[3]); err != nil || strings.Trim(parts[1], "0") == "" || strings.Trim(parts[2], "0") == "" {
		return "", false
	}
	return parts[1], true
}

// A2ACarriers returns independent paths for duplicate-carrier admission checks.
func A2ACarriers() [][]string {
	paths := make([][]string, len(a2aShapes))
	for i, shape := range a2aShapes {
		paths[i] = append([]string(nil), shape.carrier...)
	}
	return paths
}
