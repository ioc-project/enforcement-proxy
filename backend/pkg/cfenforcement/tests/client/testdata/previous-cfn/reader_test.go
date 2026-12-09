// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package previouscfn_test

import (
	"os"
	"testing"

	api "github.com/ioc-project/cognition-fabric/api/enforcement/v1"
	"github.com/ioc-project/cognition-fabric/cfn/pkg/audit"
	"google.golang.org/protobuf/proto"
)

func readWire(t *testing.T, name string, msg proto.Message) {
	t.Helper()
	wire, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := proto.Unmarshal(wire, msg); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyDispositionAndAudit(t *testing.T) {
	var disposition api.GetDispositionRequest
	readWire(t, "disposition.pb", &disposition)
	p := disposition.GetPayload()
	if p.ProtoReflect().Descriptor().Fields().ByName("destination_id") != nil {
		t.Fatal("compatibility reader must use the API preceding destination_id")
	}
	if p.GetMasId() != "mas" || p.GetSourceAgentId() != "caller" || p.GetDestinationAgentId() != "callee" ||
		p.GetTraceId() != "0123456789abcdef0123456789abcdef" || p.GetSpanId() != "0123456789abcdef" {
		t.Fatalf("legacy disposition lost routing or activity identifiers: %v", p)
	}

	var appendRequest api.AppendAuditRecordRequest
	readWire(t, "audit.pb", &appendRequest)
	r := appendRequest.GetRecord()
	if err := audit.ValidateProxyRecord(r); err != nil {
		t.Fatalf("previous CFN rejected the proxy audit: %v", err)
	}
	if r.GetMasId() != p.GetMasId() || r.GetSourceAgentId() != p.GetSourceAgentId() || r.GetDestinationAgentId() != p.GetDestinationAgentId() ||
		r.GetTraceId() != p.GetTraceId() || r.GetSpanId() != p.GetSpanId() || r.GetProtocol() != "a2a" ||
		r.GetReturnedDisposition() != api.DispositionAction_DISPOSITION_ACTION_BLOCK || r.GetAppliedOutcome() != api.AppliedOutcome_APPLIED_OUTCOME_BLOCKED {
		t.Fatalf("legacy audit lost routing, activity or decision fields: %v", r)
	}
}
