// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package logging_test

import (
	"bytes"
	"encoding/json"
	logging "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/logging"
	"strings"
	"testing"
)

func TestFormatsLevelsAndColors(t *testing.T) {
	for _, format := range []string{"console", "json"} {
		var output bytes.Buffer
		logger, err := logging.New(&output, format, "info", true)
		if err != nil {
			t.Fatal(err)
		}
		logger.Debug("hidden")
		logger.Info("flow", "stage", "enforcement.applied", "outcome", "ALLOW")
		if strings.Contains(output.String(), "hidden") || strings.Contains(output.String(), "\x1b") || !strings.Contains(output.String(), "ALLOW") {
			t.Fatalf("format %s: %s", format, output.String())
		}
		if format == "json" && !json.Valid(output.Bytes()) {
			t.Fatal("invalid JSON")
		}
	}
	for _, config := range [][2]string{{"xml", "info"}, {"json", "noisy"}} {
		if _, err := logging.New(&bytes.Buffer{}, config[0], config[1], false); err == nil {
			t.Fatalf("accepted %v", config)
		}
	}
	var colored bytes.Buffer
	logger, err := logging.New(&colored, "console", "debug", false)
	if err != nil {
		t.Fatal(err)
	}
	logger.Info("flow", "outcome", "DENY")
	if !strings.Contains(colored.String(), "\x1b[") {
		t.Fatal("missing color")
	}
}
