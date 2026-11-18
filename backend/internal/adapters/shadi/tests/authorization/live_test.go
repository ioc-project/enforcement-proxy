// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package authorization_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	shadi "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi"
	support "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/tests/internal/testsupport"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditdelivery"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"google.golang.org/protobuf/encoding/protojson"
)

type liveAppendResult struct {
	record req.Record
	err    error
}

type liveAppender struct {
	cf.AuditClient
	completed chan liveAppendResult
}

func (a liveAppender) AppendAuditRecord(ctx context.Context, record req.Record) error {
	err := a.AuditClient.AppendAuditRecord(ctx, record)
	a.completed <- liveAppendResult{record, err}
	return err
}

type liveMetrics struct{}

func (liveMetrics) Dropped(int64)       {}
func (liveMetrics) DeliveryFailure()    {}
func (liveMetrics) QueueDepth(int64)    {}
func (liveMetrics) QueueCapacity(int64) {}

// TestLiveActivationRetirementAfterCFAllow requires a real, already-published
// allowed activity from Example MAS. Only fault timing is controlled here:
// CF supplies the disposition and receives the authorization through the real
// delivery worker/client. The caller independently reads the receipt from CFN.
// This exercises the handler with authenticated-host test input, not SLIM or
// mTLS transport, and is deliberately skipped in the ordinary unit suite.
func TestLiveActivationRetirementAfterCFAllow(t *testing.T) {
	if os.Getenv("RGV5_LIVE") != "1" {
		t.Skip("requires explicit real CF/Example MAS qualification inputs")
	}
	required := func(key string) string {
		value := os.Getenv(key)
		if value == "" {
			t.Fatalf("missing %s", key)
		}
		return value
	}
	config, err := cf.ConfigFromEnv(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	client, err := cf.Dial(context.Background(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	path := filepath.Join(t.TempDir(), "activation.json")
	state := runtimegate.State{Epoch: "rgv5-live", Generation: "qualification", Revision: 1, ExpiresAt: time.Now().Add(20 * time.Second)}
	writeState := func() {
		raw, err := json.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeState()
	gate, err := runtimegate.NewFile(path, state.Epoch, state.Generation)
	if err != nil {
		t.Fatal(err)
	}
	appender := liveAppender{client.(cf.AuditClient), make(chan liveAppendResult, 1)}
	delivery, err := auditdelivery.New(context.Background(), appender, 8, 5*time.Second, liveMetrics{})
	if err != nil {
		t.Fatal(err)
	}
	defer delivery.Close()
	c := support.Config()
	c.Hosts[0].MASID, c.Hosts[1].MASID = required("RGV5_MAS_ID"), required("RGV5_MAS_ID")
	c.Hosts[0].AgentID, c.Hosts[1].AgentID = required("RGV5_SOURCE_ID"), required("RGV5_DESTINATION_ID")
	cfCalls := 0
	decisionClient := support.CFFunc(func(ctx context.Context, input cf.Request) (req.Action, error) {
		cfCalls++
		action, err := client.GetDisposition(ctx, input)
		if err != nil || action != req.ActionAllow {
			t.Fatalf("real CF must return ALLOW before invalidation: action=%s err=%v", action, err)
		}
		state.Revision++
		state.Revoked = true
		writeState()
		return action, nil
	})
	handler, err := shadi.NewHandler(c, mediation.Service{CF: decisionClient, Store: delivery}, 4096, 3500*time.Millisecond, shadi.Dependencies{ActivationGate: gate})
	if err != nil {
		t.Fatal(err)
	}
	event := support.Request()
	event.TraceID, event.SendTraceID, event.SpanID = required("RGV5_TRACE_ID"), required("RGV5_TRACE_ID"), required("RGV5_SPAN_ID")
	event.ApplicationEvidence = true
	w := support.Serve(handler, "/evaluate", event, "spiffe://test/sender")
	var response shadi.Response
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if cfCalls != 1 || w.Code != 503 || response.Decision != "deny" || response.Activation != nil || response.ReturnedDisposition != req.ActionAllow || response.DegradationReason != "activation_expired_or_replaced" {
		t.Fatalf("invalid fail-closed receipt: calls=%d status=%d body=%s", cfCalls, w.Code, w.Body)
	}
	select {
	case result := <-appender.completed:
		if result.err != nil {
			t.Fatalf("real CFN append failed: %v", result.err)
		}
		r := result.record
		if r.ID != response.AuthorizationRecordID || r.Authorization == nil || r.Authorization.EvaluationID != event.EvaluationID || r.AppliedOutcome != req.OutcomeUnspecified || r.UpstreamInvocation != req.UpstreamUnspecified {
			t.Fatalf("invalid authorization record: %+v", r)
		}
		raw, err := protojson.Marshal(auditcodec.ToProto(r))
		if err != nil {
			t.Fatal(err)
		}
		fmt.Printf("RGV5_COMMITTED_RECORD=%s\n", raw)
	case <-time.After(10 * time.Second):
		t.Fatal("no CFN append result")
	}
}
