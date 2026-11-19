// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package authorization_test

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/maslab"
	support "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/maslab/tests/internal/testsupport"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/auditpipeline"
	api "github.com/ioc-project/cognition-fabric/api/enforcement/v1"
)

func TestToolNamesRemainDistinctInCFNAudit(t *testing.T) {
	for _, name := range []string{"read", "write"} {
		t.Run(name, func(t *testing.T) {
			c := support.Config()
			c.Routes = append(c.Routes, maslab.Route{Source: "sender", Destination: "peer", Kind: "tool", Transport: "http", Tool: "read"})
			pipeline := auditpipeline.New(t)
			client := support.Client(func(context.Context, *api.GetDispositionRequest) (*api.GetDispositionResponse, error) {
				return &api.GetDispositionResponse{Action: api.GetDispositionResponse_ACTION_ALLOW}, nil
			})
			h, err := maslab.NewHandler(c, mediation.Service{CF: client, Store: pipeline.Delivery}, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			in := support.Request()
			in.Kind, in.Tool = "tool", name
			if w := support.Serve(h, in, "spiffe://test/sender"); w.Code != http.StatusOK {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			record := pipeline.Record(t)
			if record.Route != "sender->peer/tools/call/"+name {
				t.Fatalf("lost tool identity: %q", record.Route)
			}
		})
	}
}

func TestHandlerOwnsIdentityAndRouteSnapshot(t *testing.T) {
	for _, mutation := range []string{"ids", "certificate", "route"} {
		t.Run(mutation, func(t *testing.T) {
			c := support.Config()
			var calls atomic.Int64
			client := support.Client(func(_ context.Context, r *api.GetDispositionRequest) (*api.GetDispositionResponse, error) {
				calls.Add(1)
				if r.Payload.SourceAgentId != "agent-1" || r.Payload.DestinationAgentId != "agent-2" {
					t.Errorf("mutated identities reached CF: %v", r)
				}
				return &api.GetDispositionResponse{Action: api.GetDispositionResponse_ACTION_ALLOW}, nil
			})
			h, err := maslab.NewHandler(c, mediation.Service{CF: client, Store: new(support.Records)}, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			switch mutation {
			case "ids":
				c.Identities[0].ID = "replacement-source"
				c.Identities[1].ID = "replacement-destination"
			case "certificate":
				c.Identities[0].CertificateURI = "spiffe://test/replacement"
			case "route":
				c.Routes[0].Kind = "tool"
				c.Routes[0].Tool = "erase"
			}
			if w := support.Serve(h, support.Request(), "spiffe://test/sender"); w.Code != http.StatusOK {
				t.Fatalf("constructor configuration changed: %d %s", w.Code, w.Body)
			}
			if support.Serve(h, support.Request(), "spiffe://test/replacement").Code != http.StatusForbidden {
				t.Fatal("replacement certificate admitted")
			}
			in := support.Request()
			in.Kind = "tool"
			in.Tool = "erase"
			if support.Serve(h, in, "spiffe://test/sender").Code != http.StatusForbidden {
				t.Fatal("replacement route admitted")
			}
			if calls.Load() != 1 {
				t.Fatalf("CF calls=%d", calls.Load())
			}
		})
	}
}

func TestActivityAndAuthorizationReferencesRemainDistinct(t *testing.T) {
	for _, name := range []string{"identical", "same-trace", "same-span-label"} {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int64
			h, _ := support.Handler(t, func(context.Context, *api.GetDispositionRequest) (*api.GetDispositionResponse, error) {
				calls.Add(1)
				return &api.GetDispositionResponse{Action: api.GetDispositionResponse_ACTION_ALLOW}, nil
			}, time.Second)
			in := support.Request()
			switch name {
			case "identical":
				in.SendTraceID = in.TraceID
				in.SendSpanID = in.SpanID
			case "same-trace":
				in.SendTraceID = in.TraceID
			case "same-span-label":
				in.SendSpanID = in.SpanID
			}
			w := support.Serve(h, in, "spiffe://test/sender")
			if name == "identical" {
				if w.Code != http.StatusBadRequest || calls.Load() != 0 {
					t.Fatalf("identical references reached CF: %d calls=%d", w.Code, calls.Load())
				}
			} else if w.Code != http.StatusOK || calls.Load() != 1 {
				t.Fatalf("distinct pair rejected: %d calls=%d", w.Code, calls.Load())
			}
		})
	}
}

func TestOperationTransportMatrix(t *testing.T) {
	for _, kind := range []string{"delegation", "tool", "release"} {
		for _, transport := range []string{"http", "stdio"} {
			t.Run(kind+"/"+transport, func(t *testing.T) {
				c := support.Config()
				route := maslab.Route{Source: "sender", Destination: "peer", Kind: kind, Transport: transport}
				if kind == "tool" {
					route.Tool = "write"
				}
				c.Routes = []maslab.Route{route}
				allowed := transport == "http" || kind == "tool"
				if !allowed {
					if c.Validate() == nil {
						t.Fatal("unsupported configured combination accepted")
					}
					return
				}
				var calls atomic.Int64
				h, err := maslab.NewHandler(c, mediation.Service{CF: support.Client(func(_ context.Context, r *api.GetDispositionRequest) (*api.GetDispositionResponse, error) {
					calls.Add(1)
					if r.Extra["ioc.transport"] != transport {
						t.Errorf("transport lost: %v", r.Extra)
					}
					return &api.GetDispositionResponse{Action: api.GetDispositionResponse_ACTION_ALLOW}, nil
				}), Store: new(support.Records)}, time.Second)
				if err != nil {
					t.Fatal(err)
				}
				in := support.Request()
				in.Kind = kind
				in.Transport = transport
				in.Tool = route.Tool
				if w := support.Serve(h, in, "spiffe://test/sender"); w.Code != http.StatusOK || calls.Load() != 1 {
					t.Fatalf("valid combination rejected: %d calls=%d", w.Code, calls.Load())
				}
			})
		}
	}
}

func TestUnregisteredOrUnsupportedTransportsNeverReachCF(t *testing.T) {
	var calls atomic.Int64
	h, _ := support.Handler(t, func(context.Context, *api.GetDispositionRequest) (*api.GetDispositionResponse, error) {
		calls.Add(1)
		return nil, nil
	}, time.Second)
	for _, transport := range []string{"", "grpc", "slim", "stdio"} {
		in := support.Request()
		in.Transport = transport
		if w := support.Serve(h, in, "spiffe://test/sender"); w.Code != http.StatusBadRequest {
			t.Fatalf("unsupported delegation transport %q: %d", transport, w.Code)
		}
	}
	in := support.Request()
	in.Kind = "tool"
	in.Tool = "write"
	in.Transport = "stdio"
	if w := support.Serve(h, in, "spiffe://test/sender"); w.Code != http.StatusForbidden {
		t.Fatalf("unregistered transport: %d", w.Code)
	}
	if calls.Load() != 0 {
		t.Fatalf("invalid calls submitted to CF: %d", calls.Load())
	}
}
