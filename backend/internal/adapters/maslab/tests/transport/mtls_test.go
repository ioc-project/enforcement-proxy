// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package transport_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	api "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
	support "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/maslab/tests/internal/testsupport"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/transporttls"
)

func TestPrivateHTTPSRequiresTrustedBoundClient(t *testing.T) {
	certs := support.NewCertificates(t)
	tlsConfig, err := transporttls.ServerTLSConfig(certs.CAFile, certs.CertFile, certs.KeyFile)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int64
	h, _ := support.Handler(t, func(context.Context, *api.GetDispositionRequest) (*api.GetDispositionResponse, error) {
		calls.Add(1)
		return &api.GetDispositionResponse{Action: api.GetDispositionResponse_ACTION_ALLOW}, nil
	}, time.Second)
	server := httptest.NewUnstartedServer(h)
	server.TLS = tlsConfig
	server.StartTLS()
	defer server.Close()
	for _, tc := range []struct {
		name, identity string
		trusted        bool
		status         int
	}{
		{"missing", "", true, 0},
		{"untrusted issuer", "spiffe://test/sender", false, 0},
		{"unregistered", "spiffe://test/outsider", true, 403},
		{"destination certificate", "spiffe://test/peer", true, 403},
		{"allowed", "spiffe://test/sender", true, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := calls.Load()
			raw, _ := json.Marshal(support.Request())
			r, err := certs.Client(t, tc.identity, tc.trusted).Post(server.URL+"/evaluate", "application/json", bytes.NewReader(raw))
			if tc.status == 0 {
				if err == nil {
					r.Body.Close()
					t.Fatal("untrusted TLS connection accepted")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				r.Body.Close()
				if r.StatusCode != tc.status {
					t.Fatalf("status=%d", r.StatusCode)
				}
			}
			want := before
			if tc.status == 200 {
				want++
			}
			if calls.Load() != want {
				t.Fatal("untrusted request reached CF")
			}
		})
	}
}
