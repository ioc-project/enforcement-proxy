// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package protocolcontext_test

import (
	protocolcontext "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/protocolcontext"
	"strings"
	"testing"
)

func TestObjectRejectsExcessiveDepthAndDuplicates(t *testing.T) {
	for _, body := range []string{
		`{"method":"tools/call","nested":` + strings.Repeat("[", 10001) + "0" + strings.Repeat("]", 10001) + "}",
		`{"method":"ping","method":"tools/call"}`,
		`{"method":"tools/call"} {}`,
	} {
		if _, err := protocolcontext.Object([]byte(body)); err == nil {
			t.Fatal("accepted ambiguous or over-nested object")
		}
	}
}
