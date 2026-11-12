// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package peer_test

import (
	"testing"

	envoy "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	support "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy/tests/internal/testsupport"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

func TestChangedDestinationCannotReuseAllowDisposition(t *testing.T) {
	client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
	audit := &support.Store{}
	cb := &support.ChangingPeerCallbacks{Callbacks: support.Callbacks{Result: make(chan int, 1)}}
	f := support.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), Mediation: mediation.Service{CF: client, Store: audit}}, cb)
	f.DecodeHeaders(support.Headers{":path": "/v1/chat"}, true)
	if code := <-cb.Result; code != 403 {
		t.Fatalf("reply=%d", code)
	}
	f.OnStreamComplete()
	if len(client.Requests) != 1 || len(audit.Records) != 1 || audit.Records[0].ReturnedDisposition != req.ActionAllow || audit.Records[0].UpstreamInvocation != req.UpstreamNotCalled {
		t.Fatalf("records=%+v", audit.Records)
	}
}

func TestPeerBindingRejectsBeforeCFDespiteFailOpenAndSpoofedHeaders(t *testing.T) {
	for _, peer := range []envoy.PeerInfo{
		{},
		{URISANs: []string{"spiffe://test/source"}, UpstreamCluster: "upstream"},
		{CertificateValidated: true, URISANs: []string{"spiffe://test/attacker"}, UpstreamCluster: "upstream"},
		{CertificateValidated: true, URISANs: []string{"spiffe://test/source"}, UpstreamCluster: "other"},
	} {
		client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
		audit := &support.Store{}
		cb := support.BoundCallbacks{Callbacks: support.Callbacks{Result: make(chan int, 1)}, Peer: peer}
		f := support.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), Mediation: mediation.Service{CF: client, Store: audit, FailurePosture: mediation.FailOpen}}, cb)
		f.DecodeHeaders(support.Headers{":path": "/v1/chat", "x-forwarded-client-cert": "URI=spiffe://test/source", "source_agent_id": "source", "upstream_cluster": "upstream"}, true)
		if code := <-cb.Result; code != 403 {
			t.Fatalf("reply=%d", code)
		}
		f.OnStreamComplete()
		f.OnDestroy()
		if len(client.Requests) != 0 {
			t.Fatal("invalid peer reached CF")
		}
		if len(audit.Records) != 1 || audit.Records[0].UpstreamInvocation != req.UpstreamNotCalled || audit.Records[0].ReturnedDisposition != req.ActionUnspecified || audit.Records[0].DegradationReason != "local_validation" {
			t.Fatalf("records=%+v", audit.Records)
		}
	}
}

func TestLocalMetadataErrorsReturnExplicitDenialDespiteFailOpen(t *testing.T) {
	for _, cause := range []error{cf.ErrInvalidExtra, cf.ErrUnregisteredExtraKey} {
		cb := support.Callbacks{Result: make(chan int, 1)}
		audit := &support.Store{}
		f := support.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), Mediation: mediation.Service{CF: support.CFClient{Err: cause}, Store: audit, FailurePosture: mediation.FailOpen}}, cb)
		f.DecodeHeaders(support.Headers{":path": "/v1/chat"}, true)
		if code := <-cb.Result; code != 403 {
			t.Fatalf("reply=%d", code)
		}
		f.OnStreamComplete()
		if len(audit.Records) != 1 || audit.Records[0].UpstreamInvocation != req.UpstreamNotCalled {
			t.Fatalf("records=%+v", audit.Records)
		}
	}
}

func TestRepeatedLocalPathUsesNativeDestinationBeforeCF(t *testing.T) {
	identity := &envoy.WorkloadIdentity{MASID: "mas", SourceAgentID: "src", Namespace: "team", ServiceAccount: "agent", DeploymentUID: "dep"}
	routes := envoy.RouteTable{Direction: "outbound"}
	for _, name := range []string{"one", "two"} {
		routes.Routes = append(routes.Routes, envoy.Route{Path: "/message:send", MASID: "mas", SourceAgentID: "src", DestinationAgentID: name, Protocol: "http", ItemKind: "tool_call", OperatingModel: "black-box", SourceMode: "istio_local_workload", LocalWorkload: identity, UpstreamCluster: "outbound|8000||" + name + ".team.svc.cluster.local"})
	}
	for _, destination := range []string{"one", "two", "attacker"} {
		t.Run(destination, func(t *testing.T) {
			client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
			cb := support.BoundCallbacks{Callbacks: support.Callbacks{Result: make(chan int, 1)}, Peer: envoy.PeerInfo{LocalWorkload: identity, UpstreamCluster: "outbound|8000||" + destination + ".team.svc.cluster.local"}}
			f := support.NewHTTPFilter(envoy.Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: &support.Store{}}}, cb)
			f.DecodeHeaders(support.Headers{":path": "/message:send", "upstream_cluster": "outbound|8000||one.team.svc.cluster.local"}, true)
			code := <-cb.Result
			if destination == "attacker" {
				if code != 403 || len(client.Requests) != 0 {
					t.Fatal("unexpected native cluster reached CF")
				}
			} else {
				if code != 0 || len(client.Requests) != 1 {
					t.Fatalf("reply=%d requests=%d", code, len(client.Requests))
				}
				request := <-client.Requests
				if request.DestinationAgentID != destination {
					t.Fatalf("wrong destination: %+v", request)
				}
			}
			f.OnDestroy()
		})
	}
}
