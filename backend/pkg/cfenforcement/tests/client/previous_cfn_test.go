// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package cfenforcement_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	api "github.com/ioc-project/cognition-fabric/api/enforcement/v1"
	"google.golang.org/protobuf/proto"
)

type compatibilityStore struct {
	cf.AuditClient
}

func (s compatibilityStore) Create(ctx context.Context, record req.Record) error {
	return s.AppendAuditRecord(ctx, record)
}

func TestPreviousCFNReadsCurrentProxy(t *testing.T) {
	dir := t.TempDir()
	// Compile the previous CFN reader in a separate process. The two API
	// revisions have the same module path and protobuf descriptor names.
	if err := os.CopyFS(dir, os.DirFS("testdata/previous-cfn")); err != nil {
		t.Fatal(err)
	}
	writeWire := func(name string, msg proto.Message) {
		t.Helper()
		wire, err := proto.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), wire, 0600); err != nil {
			t.Fatal(err)
		}
	}

	rpc := &fakeRPC{response: &api.GetDispositionResponse{Action: api.GetDispositionResponse_ACTION_BLOCK}}
	rpc.append = func(_ context.Context, in *api.AppendAuditRecordRequest) (*api.AppendAuditRecordResponse, error) {
		writeWire("audit.pb", in)
		return &api.AppendAuditRecordResponse{AuditRecordId: in.GetRecord().GetAuditRecordId()}, nil
	}
	client := cf.NewForClient(rpc, time.Second)
	service := mediation.Service{CF: client, Store: compatibilityStore{client.(cf.AuditClient)}}
	decision, err := service.Mediate(t.Context(), mediation.Input{
		Metadata: mediation.Metadata{
			MASID: "mas", SourceAgentID: "caller", DestinationAgentID: "callee",
			Protocol: "a2a", Transport: cf.TransportHTTP, ItemKind: cf.ItemKindL9Message,
		},
		TraceID: "0123456789abcdef0123456789abcdef", SpanID: "0123456789abcdef",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RecordFinal(t.Context(), decision.Record); err != nil {
		t.Fatal(err)
	}
	writeWire("disposition.pb", rpc.got)

	reader := exec.CommandContext(t.Context(), "go", "test", "-mod=readonly", "-count=1", ".")
	reader.Dir = dir
	reader.Env = append(reader.Environ(), "GOWORK=off")
	if output, err := reader.CombinedOutput(); err != nil {
		t.Fatalf("previous CFN reader: %v\n%s", err, output)
	}
}
