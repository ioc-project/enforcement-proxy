// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package config_test

import (
	config "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/cmd/ioc-sidecar-core/config"
	"testing"

	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

const validPluginJSON = `{"spec_sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","activation_file":"/control/activation.json","activation_epoch":"epoch","activation_generation":"generation","spec_path":"/etc/sidecar/sidecar-spec.yaml","direction":"inbound"}`

func TestParseAcceptsEnvoyStringValue(t *testing.T) {
	any, err := anypb.New(wrapperspb.String(validPluginJSON))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Parse(any)
	if err != nil || cfg.Direction != "inbound" || cfg.SpecPath != "/etc/sidecar/sidecar-spec.yaml" {
		t.Fatalf("config=%#v err=%v", cfg, err)
	}
}

func TestParseRejectsNilAny(t *testing.T) {
	if _, err := config.Parse(nil); err == nil {
		t.Fatal("expected error for nil Any")
	}
}

func TestParseAcceptsRawJSONBytes(t *testing.T) {
	raw := &anypb.Any{TypeUrl: "type.googleapis.com/google.protobuf.BytesValue", Value: []byte(validPluginJSON)}
	cfg, err := config.Parse(raw)
	if err != nil || cfg.Direction != "inbound" || cfg.SpecPath != "/etc/sidecar/sidecar-spec.yaml" {
		t.Fatalf("config=%#v err=%v", cfg, err)
	}
}

func TestParseRejectsInvalidRawJSON(t *testing.T) {
	raw := &anypb.Any{TypeUrl: "type.googleapis.com/google.protobuf.BytesValue", Value: []byte(`not json`)}
	if _, err := config.Parse(raw); err == nil {
		t.Fatal("expected error for invalid JSON in raw bytes")
	}
}

func TestParseRejectsMissingSpecPathAndInvalidDirection(t *testing.T) {
	for _, raw := range []string{
		`{"direction":"inbound"}`,
		`{"spec_sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","spec_path":"/etc/sidecar/sidecar-spec.yaml","direction":"both"}`,
	} {
		any, err := anypb.New(wrapperspb.String(raw))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := config.Parse(any); err == nil {
			t.Fatalf("expected invalid plugin config to fail: %s", raw)
		}
	}
}

func TestParseActiveSpanBridgeOptIn(t *testing.T) {
	any, err := anypb.New(wrapperspb.String(`{"spec_sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","activation_file":"/control/activation.json","activation_epoch":"epoch","activation_generation":"generation","spec_path":"/etc/sidecar/profile/sidecar-spec.yaml","direction":"inbound","active_span_bridge":true}`))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Parse(any)
	if err != nil || !cfg.ActiveSpanBridge {
		t.Fatalf("active-span opt-in lost: %+v %v", cfg, err)
	}
	legacy, _ := anypb.New(wrapperspb.String(validPluginJSON))
	cfg, err = config.Parse(legacy)
	if err != nil || cfg.ActiveSpanBridge {
		t.Fatalf("configured bootstrap changed: %+v %v", cfg, err)
	}
}
