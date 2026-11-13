// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package native_test

import (
	"k8s.io/apimachinery/pkg/util/validation"
	"strings"
	"testing"

	native "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/native"
)

func TestOpenShellRequiresActualPinnedKubernetesDriver(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		valid bool
	}{
		{`{"status":"healthy","version":"0.1.6","compute_drivers":[{"name":"kubernetes","capabilities":{"driver_name":"kubernetes","driver_version":"0.1.6"}}]}`, true},
		{`{"status":"healthy","version":"0.1.6","compute_drivers":[{"name":"docker","capabilities":{"driver_name":"docker","driver_version":"0.1.6"}}]}`, false},
		{`{"status":"healthy","version":"0.1.6","compute_drivers":[{"name":"kubernetes","capabilities":{"driver_name":"kubernetes","driver_version":"0.1.7"}}]}`, false},
		{`{"status":"healthy","status":"unhealthy","version":"0.1.6","compute_drivers":[]}`, false},
	} {
		if got := native.ValidateKubernetesGateway([]byte(tc.raw)); (got == nil) != tc.valid {
			t.Fatalf("gateway validation = %v, valid=%v", got, tc.valid)
		}
	}
}

func TestOpenShellNativeReceiptCannotBorrowForeignSandbox(t *testing.T) {
	s := native.Sandbox{ID: "3269da15-4bf5-481d-8dd6-240804ccbc4a", Name: "ioc-native", Workspace: "default", Labels: map[string]string{native.OwnerLabel: "owner", native.GenerationLabel: "generation", native.WorkloadLabel: "agent"}}
	want := native.Binding{ID: s.ID, Name: s.Name, Service: "agent", WorkloadRef: "kubernetes:team/Deployment:agent"}
	if err := s.Owned(want, "owner", "generation"); err != nil {
		t.Fatal(err)
	}
	s.Labels[native.OwnerLabel] = "foreign"
	if err := s.Owned(want, "owner", "generation"); err == nil {
		t.Fatal("foreign sandbox admitted")
	}
}

func TestGenerationHashFitsNativeLabelAndStillBindsOwnership(t *testing.T) {
	generation := strings.Repeat("a", 64)
	label := native.GenerationLabelValue(generation)
	if errors := validation.IsValidLabelValue(label); len(errors) != 0 || len(label) != 63 {
		t.Fatalf("invalid native generation label %q: %v", label, errors)
	}
	s := native.Sandbox{ID: "3269da15-4bf5-481d-8dd6-240804ccbc4a", Name: "ioc-native", Workspace: "default", Labels: map[string]string{native.OwnerLabel: "owner", native.GenerationLabel: label, native.WorkloadLabel: "agent"}}
	want := native.Binding{ID: s.ID, Name: s.Name, Service: "agent"}
	if err := s.Owned(want, "owner", generation); err != nil {
		t.Fatal(err)
	}
	if err := s.Owned(want, "owner", strings.Repeat("b", 64)); err == nil {
		t.Fatal("foreign generation accepted")
	}
}
