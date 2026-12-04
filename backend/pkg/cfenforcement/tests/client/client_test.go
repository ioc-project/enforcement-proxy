// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package cfenforcement_test

import (
	"context"
	cfenforcement "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"

	"errors"
	"fmt"
	api "github.com/ioc-project/cognition-fabric/api/enforcement/v1"
	"google.golang.org/protobuf/proto"

	"net"
	"reflect"

	"sync/atomic"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/google/uuid"
	cfpb "github.com/ioc-project/cognition-fabric/api/enforcement/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"

	"google.golang.org/grpc/status"

	"google.golang.org/protobuf/encoding/protojson"
)

func TestRetryingClientRecoversWhenCFBecomesReachable(t *testing.T) {
	attempts := 0
	client := cfenforcement.NewRetryingClientWithDialer(cfenforcement.Config{}, func(context.Context, cfenforcement.Config) (cfenforcement.Client, error) {
		attempts++
		if attempts == 1 {
			return nil, errors.New("connection refused")
		}
		return fakeClient{action: req.ActionAllow}, nil
	})
	if _, err := client.GetDisposition(context.Background(), cfenforcement.Request{Extra: map[string]string{cfenforcement.KeyTransport: cfenforcement.TransportHTTP}}); status.Code(err) != codes.Unavailable {
		t.Fatalf("first error=%v", err)
	}
	got, err := client.GetDisposition(context.Background(), cfenforcement.Request{Extra: map[string]string{cfenforcement.KeyTransport: cfenforcement.TransportHTTP}})
	if err != nil || got != req.ActionAllow || attempts != 2 {
		t.Fatalf("action=%q err=%v attempts=%d", got, err, attempts)
	}
}

func TestPublishedAuditConversionPreservesAllVariants(t *testing.T) {

	for _, response := range []bool{false, true} {
		r := auditVariants()[1]
		r.MiddlewareAuthorization = nil
		r.Protocol, r.Route = "http", "/rpc"
		ctx := req.MiddlewareContext{EvaluationID: uuid.NewString(), RequestID: "request", GatewayID: "gateway", SandboxID: "sandbox", Method: "POST", Scheme: "https", Host: "tool.example", Path: "/rpc", Port: 443}
		if response {
			r.ReturnedDisposition = req.ActionUnspecified
			r.SubmittedForm = req.CapturedForm{}
			r.MiddlewareResponseObservation = &req.MiddlewareResponseObservation{Context: ctx, AuthorizationRecordID: uuid.NewString(), StartedAt: r.RecordedAt, CompletedAt: r.RecordedAt.Add(time.Second), LatencyMs: 1000, StatusCode: 200, Terminal: "not_reported"}
		} else {
			r.MiddlewareAuthorization = &req.MiddlewareAuthorization{Context: ctx}
		}
		if _, err := auditcodec.Validate(r); err != nil {
			t.Fatalf("invalid local middleware fixture: %v", err)
		}
		wire, err := cfenforcement.AuditRequest(r)
		if err != nil {
			t.Fatalf("middleware variant response=%v rejected: %v", response, err)
		}
		restored, err := auditcodec.FromProto(wire.Record)
		if err != nil || !reflect.DeepEqual(restored, r) {
			t.Fatalf("middleware round trip lost evidence: %+v %v", restored, err)
		}
		rpc := &fakeRPC{append: func(_ context.Context, got *cfpb.AppendAuditRecordRequest) (*cfpb.AppendAuditRecordResponse, error) {
			if !proto.Equal(got, wire) {
				t.Fatal("append changed middleware evidence")
			}
			return &cfpb.AppendAuditRecordResponse{AuditRecordId: got.Record.AuditRecordId}, nil
		}}
		if err := cfenforcement.NewForClient(rpc, time.Second).(cfenforcement.AuditClient).AppendAuditRecord(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}

	for _, record := range auditVariants() {
		wire, err := cfenforcement.AuditRequest(record)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := protojson.Marshal(wire.Record)
		if err != nil {
			t.Fatal(err)
		}
		restored := new(api.AuditRecord)
		if err = protojson.Unmarshal(encoded, restored); err != nil {
			t.Fatal(err)
		}
		if !proto.Equal(restored, auditcodec.ToProto(record)) {
			t.Fatalf("conversion lost fields/presence: %v", restored)
		}
	}
}

func TestAuditAndDispositionShareConnectionAndCallerBudget(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	provider := &auditContractServer{}
	cfpb.RegisterEnforcementServer(server, provider)
	go server.Serve(listener)
	defer server.Stop()
	var dials atomic.Int32
	c := cfenforcement.NewRetryingClientWithDialer(cfenforcement.Config{Address: listener.Addr().String(), AllowPlaintext: true, Timeout: time.Second}, func(ctx context.Context, cfg cfenforcement.Config) (cfenforcement.Client, error) {
		dials.Add(1)
		return cfenforcement.Dial(ctx, cfg)
	})
	defer c.Close()

	if _, err = c.GetDisposition(context.Background(), cfenforcement.Request{Extra: map[string]string{cfenforcement.KeyTransport: cfenforcement.TransportHTTP}}); err != nil {
		t.Fatal(err)
	}
	provider.block.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	started := time.Now()
	if err = c.AppendAuditRecord(ctx, auditRecord()); status.Code(err) != codes.DeadlineExceeded {
		t.Fatalf("lost caller deadline: %v", err)
	}
	if time.Since(started) > 300*time.Millisecond {
		t.Fatal("audit reset caller timeout")
	}
	provider.block.Store(false)
	if err = c.AppendAuditRecord(context.Background(), auditRecord()); err != nil {
		t.Fatal(err)
	}
	if dials.Load() != 1 {
		t.Fatalf("RPCs used %d dials", dials.Load())
	}
	_ = c.Close()
	if err = c.AppendAuditRecord(context.Background(), auditRecord()); status.Code(err) != codes.Unavailable {
		t.Fatalf("closed client: %v", err)
	}
}

func TestCancelledAuditNeverStartsADial(t *testing.T) {
	started := make(chan struct{}, 1)
	c := cfenforcement.NewRetryingClientWithDialer(cfenforcement.Config{Address: "cf:9003"}, func(context.Context, cfenforcement.Config) (cfenforcement.Client, error) {
		started <- struct{}{}
		return nil, errors.New("should not dial")
	})
	defer c.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.AppendAuditRecord(ctx, auditRecord()); status.Code(err) != codes.Canceled {
		t.Fatalf("canceled audit: %v", err)
	}
	select {
	case <-started:
		t.Fatal("canceled append started a connection attempt")
	case <-time.After(20 * time.Millisecond):
	}
}

func TestAuditCallerDeadlineIsIndependentOfDispositionTimeout(t *testing.T) {
	rpc := &fakeRPC{append: func(ctx context.Context, in *cfpb.AppendAuditRecordRequest) (*cfpb.AppendAuditRecordResponse, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) < 50*time.Millisecond {
			t.Error("audit RPC inherited the shorter disposition timeout")
		}
		return &cfpb.AppendAuditRecordResponse{AuditRecordId: in.Record.AuditRecordId}, nil
	}}
	for _, retrying := range []bool{false, true} {
		t.Run(fmt.Sprint(retrying), func(t *testing.T) {
			direct := cfenforcement.NewForClient(rpc, 5*time.Millisecond)
			var audit cfenforcement.AuditClient = direct.(cfenforcement.AuditClient)
			if retrying {
				client := cfenforcement.NewRetryingClientWithDialer(cfenforcement.Config{Address: "cf:9003", Timeout: 5 * time.Millisecond}, func(context.Context, cfenforcement.Config) (cfenforcement.Client, error) { return direct, nil })
				defer client.Close()

				audit = client
			}
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			if err := audit.AppendAuditRecord(ctx, auditRecord()); err != nil {
				t.Fatal(err)
			}
		})
	}
}
