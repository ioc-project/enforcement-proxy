// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/environment"
)

func TestLiteralDotenvMatchesOwnerFileQuotingWithoutExecution(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "must-not-exist")
	raw := "export RUNTIME_ADAPTER : envoy # inline\nAPI_KEY='private # literal'\nEMPTY= # comment\nHASH=literal#hash\nDOUBLE=\"line\\nnext\\t\\\"quote\\\\end\" # trailing\nSINGLE='don\\'t \\\\ expand'\nMULTI=\"first\nsecond\"\nREPEATED=first\nREPEATED=second\nLITERAL=$(touch " + marker + ") ${HOME} `id`\ninvalid assignment ignored\n"
	got, err := environment.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"RUNTIME_ADAPTER": "envoy", "API_KEY": "private # literal", "EMPTY": "", "HASH": "literal#hash", "DOUBLE": "line\nnext\t\"quote\\end", "SINGLE": "don't \\\\ expand", "MULTI": "first\nsecond", "REPEATED": "second", "LITERAL": "$(touch " + marker + ") ${HOME} `id`"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("literal dotenv mismatch: keys=%v", slices.Sorted(maps.Keys(got)))
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("dotenv data was executed")
	}
	for _, raw := range []string{"KEY='unterminated", "KEY=\"value\" unexpected", "KEY='trailing newline\n"} {
		if _, err := environment.Parse(raw); err == nil {
			t.Fatal("incomplete quoted input accepted")
		}
	}
}
