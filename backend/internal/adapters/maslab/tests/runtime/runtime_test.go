// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/maslab"
	support "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/maslab/tests/internal/testsupport"
	api "github.com/ioc-project/cognition-fabric/api/enforcement/v1"
	cfaudit "github.com/ioc-project/cognition-fabric/cfn/pkg/audit"
	"google.golang.org/grpc"
)

type fabric struct {
	api.UnimplementedEnforcementServer
	records chan *api.AuditRecord
	entered chan struct{}
	hold    atomic.Bool
}

func (f *fabric) GetDisposition(ctx context.Context, _ *api.GetDispositionRequest) (*api.GetDispositionResponse, error) {
	if f.hold.Load() {
		close(f.entered)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return &api.GetDispositionResponse{Action: api.GetDispositionResponse_ACTION_ALLOW}, nil
}

func (f *fabric) AppendAuditRecord(ctx context.Context, r *api.AppendAuditRecordRequest) (*api.AppendAuditRecordResponse, error) {
	if err := cfaudit.ValidateProxyRecord(r.Record); err != nil {
		return nil, err
	}
	select {
	case f.records <- r.Record:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return &api.AppendAuditRecordResponse{AuditRecordId: r.Record.AuditRecordId}, nil
}

func runtimeConfig(t *testing.T) (map[string]string, *support.Certificates) {
	t.Helper()
	certs := support.NewCertificates(t)
	raw, _ := json.Marshal(support.Config())
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return map[string]string{
		"CF_ENFORCEMENT_ADDRESS": "127.0.0.1:1", "CF_ENFORCEMENT_ALLOW_PLAINTEXT": "true",
		"CF_ENFORCEMENT_TIMEOUT": "100ms",
		"MASLAB_ADAPTER_CONFIG":  path, "MASLAB_ADAPTER_TIMEOUT": "500ms",
		"MASLAB_ADAPTER_TLS_CA_FILE": certs.CAFile, "MASLAB_ADAPTER_TLS_CERT_FILE": certs.CertFile,
		"MASLAB_ADAPTER_TLS_KEY_FILE": certs.KeyFile,
	}, certs
}

func TestRuntimeRejectsInvalidConfigurationBeforeServing(t *testing.T) {
	for key, value := range map[string]string{
		"CF_ENFORCEMENT_ADDRESS": "", "ENFORCEMENT_FAILURE_POSTURE": "fail_open",
		"MASLAB_ADAPTER_CONFIG": "/nonexistent/config.json", "MASLAB_ADAPTER_TLS_CA_FILE": "",
		"BOUNDARY_ACTIVITY_ENABLED":    "true",
		"MASLAB_ADAPTER_TLS_CERT_FILE": "", "MASLAB_ADAPTER_TLS_KEY_FILE": "",
	} {
		t.Run(key, func(t *testing.T) {
			values, _ := runtimeConfig(t)
			values[key] = value
			if err := maslab.Run(context.Background(), func(k string) string { return values[k] }); err == nil || !strings.Contains(err.Error(), key) {
				t.Fatal("invalid runtime configuration accepted")
			}
		})
	}
	for _, timeout := range []string{"invalid", "50ms", "61s"} {
		values, _ := runtimeConfig(t)
		values["MASLAB_ADAPTER_TIMEOUT"] = timeout
		if err := maslab.Run(context.Background(), func(k string) string { return values[k] }); err == nil || !strings.Contains(err.Error(), "MASLAB_ADAPTER_TIMEOUT") {
			t.Fatalf("invalid timeout %q accepted", timeout)
		}
	}
}

func TestRuntimeSharesCFConnectionForDecisionAuditAndCancelsHeldCalls(t *testing.T) {
	cfListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cfServer := grpc.NewServer()
	fixture := &fabric{records: make(chan *api.AuditRecord, 4), entered: make(chan struct{})}
	api.RegisterEnforcementServer(cfServer, fixture)
	go func() { _ = cfServer.Serve(cfListener) }()
	defer cfServer.Stop()
	values, certs := runtimeConfig(t)
	values["CF_ENFORCEMENT_ADDRESS"] = cfListener.Addr().String()
	values["CF_ENFORCEMENT_TIMEOUT"] = "5s"
	values["MASLAB_ADAPTER_TIMEOUT"] = "10s"
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := probe.Addr().String()
	probe.Close()
	values["MASLAB_ADAPTER_ADDRESS"] = address
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- maslab.Run(ctx, func(k string) string { return values[k] }) }()
	defer stop()
	client := certs.Client(t, "spiffe://test/sender", true)
	url := "https://" + address
	deadline := time.After(3 * time.Second)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
ready:
	for {
		select {
		case <-deadline:
			t.Fatal("private listener did not become ready")
		case err := <-done:
			t.Fatalf("runtime stopped before readiness: %v", err)
		case <-tick.C:
			r, err := client.Get(url + "/healthz")
			if err == nil {
				r.Body.Close()
				if r.StatusCode == http.StatusOK {
					break ready
				}
			}
		}
	}
	raw, _ := json.Marshal(support.Request())
	r, err := client.Post(url+"/evaluate", "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	var result maslab.Response
	err = json.NewDecoder(r.Body).Decode(&result)
	r.Body.Close()
	if err != nil || r.StatusCode != http.StatusOK || result.Decision != "allow" {
		t.Fatalf("authorization: %+v %v", result, err)
	}
	select {
	case record := <-fixture.records:
		if record.AuditRecordId != result.AuthorizationRecordID || record.GetAuthorization() == nil || record.GetUpstreamInvocation() != api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_UNSPECIFIED {
			t.Fatalf("incorrect authorization audit: %v", record)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("CFN received no audit record")
	}
	fixture.hold.Store(true)
	requestDone := make(chan struct{})
	go func() {
		defer close(requestDone)
		r, err := client.Post(url+"/evaluate", "application/json", bytes.NewReader(raw))
		if err == nil {
			defer r.Body.Close()
			var response maslab.Response
			if json.NewDecoder(r.Body).Decode(&response) == nil && response.Decision == "allow" {
				t.Error("shutdown released a held authorization")
			}
		}
	}()
	select {
	case <-fixture.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("held authorization did not enter CF")
	}
	stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown waited for the full authorization deadline")
	}
	select {
	case <-requestDone:
	case <-time.After(3 * time.Second):
		t.Fatal("held request did not finish")
	}
	if conn, err := net.DialTimeout("tcp", address, time.Second); err == nil {
		conn.Close()
		t.Fatal("listener survived shutdown")
	}
}
