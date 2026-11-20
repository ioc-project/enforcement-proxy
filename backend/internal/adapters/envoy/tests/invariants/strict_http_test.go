// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package invariants_test

import (
	"testing"
	"time"

	envoy "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

func strictTable(t *testing.T, rpc bool) envoy.RouteTable {
	t.Helper()
	table := routeConfig()
	table.UnmatchedAction = "deny"
	table.ControlRoutes = []envoy.ControlRoute{{Method: "GET", Path: "/health", UpstreamCluster: "upstream"}}
	if rpc {
		table.Routes[0].JSONRPCMethods = []string{"tools/call"}
		table.Routes[0].JSONRPCControlMethods = []string{"initialize", "notifications/initialized"}
		table.Routes[0].ControlHTTPMethods = []string{"GET", "DELETE"}
	}
	return table
}

func TestStrictHTTPUnmappedAndOperationalControls(t *testing.T) {
	for _, tc := range []struct {
		name, method, path, cluster string
		allowed                     bool
	}{
		{"unknown", "GET", "/unknown", "upstream", false},
		{"control", "GET", "/health", "upstream", true},
		{"control method", "POST", "/health", "upstream", false},
		{"control query", "GET", "/health?probe=1", "upstream", false},
		{"control prefix", "GET", "/health/extra", "upstream", false},
		{"control cluster", "GET", "/health", "other", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := captureCF{requests: make(chan cf.Request, 2)}
			cb := boundCallbacks{callbacks: callbacks{result: make(chan int, 2)}, peer: envoy.PeerInfo{UpstreamCluster: tc.cluster}}
			audit := new(store)
			f := envoy.NewHTTPFilter(envoy.Config{Routes: strictTable(t, false), Mediation: mediation.Service{CF: client, Store: audit, FailurePosture: mediation.FailOpen}}, cb)
			h := headers{":method": tc.method, ":path": tc.path, "x-ioc-source-agent-id": "forged"}
			got := f.DecodeHeaders(h, true)
			f.OnDestroy()
			if tc.allowed {
				if got != envoy.Continue {
					t.Fatalf("bootstrap control blocked: %v", got)
				}
			} else {
				if got != envoy.Running {
					t.Fatalf("unmapped request escaped: %v", got)
				}
				select {
				case code := <-cb.result:
					if code != 403 {
						t.Fatalf("status=%d", code)
					}
				default:
					t.Fatal("missing local403")
				}
			}
			if len(client.requests) != 0 || len(audit.records) != 0 || h.Get("traceparent") != "" {
				t.Fatal("unmapped/control request fabricated enforcement identity or invoked CF")
			}
		})
	}
}

func TestStrictJSONRPCOnlyExplicitControlsBypass(t *testing.T) {
	for _, tc := range []struct {
		name, method, body string
		peer               envoy.PeerInfo
		allowed, work      bool
		status             int
	}{
		{"unknown", "POST", `{"method":"evil"}`, validPeer(), false, false, 403},
		{"duplicate work control", "POST", `{"method":"tools/call","method":"initialize"}`, validPeer(), false, false, 400},
		{"duplicate control work", "POST", `{"method":"initialize","method":"tools/call"}`, validPeer(), false, false, 400},
		{"nested duplicate", "POST", `{"method":"initialize","params":{"x":1,"x":2}}`, validPeer(), false, false, 400},
		{"uppercase key", "POST", `{"METHOD":"initialize"}`, validPeer(), false, false, 400},
		{"control", "POST", `{"method":"initialize"}`, validPeer(), true, false, 0},
		{"work", "POST", `{"method":"tools/call"}`, validPeer(), false, true, 0},
		{"GET", "GET", "", validPeer(), true, false, 0},
		{"DELETE", "DELETE", "", validPeer(), true, false, 0},
		{"PUT", "PUT", "", validPeer(), false, false, 403},
		{"control bad cluster", "POST", `{"method":"initialize"}`, envoy.PeerInfo{CertificateValidated: true, URISANs: []string{"spiffe://test/source"}, UpstreamCluster: "other"}, false, false, 403},
		{"control bad SAN", "POST", `{"method":"initialize"}`, envoy.PeerInfo{CertificateValidated: true, URISANs: []string{"spiffe://test/evil"}, UpstreamCluster: "upstream"}, false, false, 403},
		{"GET bad SAN", "GET", "", envoy.PeerInfo{UpstreamCluster: "upstream"}, false, false, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := captureCF{requests: make(chan cf.Request, 2)}
			cb := boundCallbacks{callbacks: callbacks{result: make(chan int, 2)}, peer: tc.peer}
			cfg := envoy.Config{Routes: strictTable(t, true), Mediation: mediation.Service{CF: client, Store: new(store), FailurePosture: mediation.FailOpen}, MaxBodyBytes: 4096}
			var f *envoy.HTTPFilter
			if tc.work {
				f = newTestHTTPFilter(cfg, cb)
			} else {
				f = envoy.NewHTTPFilter(cfg, cb)
			}
			defer f.OnDestroy()
			got := f.DecodeHeaders(headers{":path": "/v1/chat", ":method": tc.method, "content-type": "application/json"}, tc.body == "")
			if tc.body != "" {
				got = f.DecodeData([]byte(tc.body), true)
			}
			if tc.allowed {
				if got != envoy.Continue {
					t.Fatalf("control blocked: %v", got)
				}
			} else {
				if got != envoy.Running {
					t.Fatalf("work/denial bypassed: %v", got)
				}
				select {
				case code := <-cb.result:
					if code != tc.status {
						t.Fatalf("status=%d want=%d", code, tc.status)
					}
				case <-time.After(time.Second):
					t.Fatal("missing terminal decision")
				}
			}
			if tc.work {
				if len(client.requests) != 1 {
					t.Fatal("work did not reach CF")
				}
			} else if len(client.requests) != 0 {
				t.Fatal("local control/rejection reached CF")
			}
		})
	}
}

func TestStrictBusinessHTTPRejectsSelectorChanges(t *testing.T) {
	for _, tc := range []struct {
		name, method, path, upgrade string
		end                         bool
	}{
		{"GET", "GET", "/v1/chat", "", true}, {"PUT", "PUT", "/v1/chat", "", true},
		{"CONNECT", "CONNECT", "/v1/chat", "", true}, {"upgrade", "POST", "/v1/chat", "websocket", true},
		{"query", "POST", "/v1/chat?method=other", "", true},
		{"fragment", "POST", "/v1/chat#other", "", true},
		{"body control", "GET", "/health", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := captureCF{requests: make(chan cf.Request, 2)}
			cb := callbacks{result: make(chan int, 2)}
			f := newTestHTTPFilter(envoy.Config{Routes: strictTable(t, false), Mediation: mediation.Service{CF: client, Store: new(store), FailurePosture: mediation.FailOpen}}, cb)
			defer f.OnDestroy()
			status := f.DecodeHeaders(headers{":path": tc.path, ":method": tc.method, "upgrade": tc.upgrade}, tc.end)
			if status != envoy.Running {
				t.Fatalf("selector escaped: %v", status)
			}
			select {
			case code := <-cb.result:
				if code != 403 {
					t.Fatalf("status=%d", code)
				}
			case <-time.After(time.Second):
				t.Fatal("no denial")
			}
			if len(client.requests) != 0 {
				t.Fatal("invalid request reached CF")
			}
		})
	}
}

func TestStrictKnownProtocolControlsBootstrapWithoutLocalReadyIdentity(t *testing.T) {
	table := strictTable(t, true)
	table.Routes[0].SourceMode = "istio_local_workload"
	table.Routes[0].SourceURISAN = ""
	table.Routes[0].LocalWorkload = &envoy.WorkloadIdentity{MASID: "mas", SourceAgentID: "source", Namespace: "team", ServiceAccount: "agent", DeploymentUID: "dep"}
	for _, method := range []string{"GET", "POST"} {
		t.Run(method, func(t *testing.T) {
			cb := boundCallbacks{callbacks: callbacks{result: make(chan int, 2)}, peer: envoy.PeerInfo{UpstreamCluster: "upstream"}}
			f := envoy.NewHTTPFilter(envoy.Config{Routes: table, MaxBodyBytes: 4096}, cb)
			defer f.OnDestroy()
			status := f.DecodeHeaders(headers{":path": "/v1/chat", ":method": method}, method == "GET")
			if method == "POST" {
				status = f.DecodeData([]byte(`{"method":"initialize"}`), true)
			}
			if status != envoy.Continue {
				t.Fatalf("bootstrap required ready-dependent business identity: %v", status)
			}
		})
	}
}

func TestStrictProtocolHTTPControlsRejectBodies(t *testing.T) {
	for _, method := range []string{"GET", "DELETE"} {
		t.Run(method, func(t *testing.T) {
			client := captureCF{requests: make(chan cf.Request, 2)}
			cb := callbacks{result: make(chan int, 2)}
			f := newTestHTTPFilter(envoy.Config{Routes: strictTable(t, true), Mediation: mediation.Service{CF: client, Store: new(store), FailurePosture: mediation.FailOpen}}, cb)
			defer f.OnDestroy()
			if got := f.DecodeHeaders(headers{":path": "/v1/chat", ":method": method}, false); got != envoy.Running {
				t.Fatalf("body-bearing control escaped: %v", got)
			}
			if code := <-cb.result; code != 403 {
				t.Fatalf("status=%d", code)
			}
			if len(client.requests) != 0 {
				t.Fatal("invalid control reached CF")
			}
		})
	}
}

func TestStrictOperationalControlCertificateBinding(t *testing.T) {
	for _, tc := range []struct {
		name    string
		peer    envoy.PeerInfo
		allowed bool
	}{
		{"verified exact SAN", validPeer(), true},
		{"wrong SAN", envoy.PeerInfo{UpstreamCluster: "upstream", CertificateValidated: true, URISANs: []string{"spiffe://test/other"}}, false},
		{"no verified TLS", envoy.PeerInfo{UpstreamCluster: "upstream", URISANs: []string{"spiffe://test/source"}}, false},
		{"no certificate", envoy.PeerInfo{UpstreamCluster: "upstream"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			table := strictTable(t, false)
			table.ControlRoutes[0].SourceURISAN = "spiffe://test/source"
			client := captureCF{requests: make(chan cf.Request, 2)}
			cb := boundCallbacks{callbacks: callbacks{result: make(chan int, 2)}, peer: tc.peer}
			f := envoy.NewHTTPFilter(envoy.Config{Routes: table, Mediation: mediation.Service{CF: client, Store: new(store), FailurePosture: mediation.FailOpen}}, cb)
			defer f.OnDestroy()
			got := f.DecodeHeaders(headers{":method": "GET", ":path": "/health", "x-ioc-source-uri-san": "spiffe://test/source"}, true)
			if tc.allowed {
				if got != envoy.Continue {
					t.Fatalf("bound bootstrap control blocked: %v", got)
				}
			} else {
				if got != envoy.Running {
					t.Fatalf("unverified control escaped: %v", got)
				}
				if code := <-cb.result; code != 403 {
					t.Fatalf("status=%d", code)
				}
			}
			if len(client.requests) != 0 {
				t.Fatal("operational control reached CF")
			}
		})
	}
}

func TestStrictOperationalPOSTControlPermitsExplicitBodyCapability(t *testing.T) {
	for _, tc := range []struct {
		method, path string
		allowed      bool
	}{
		{"POST", "/v1/traces", true}, {"GET", "/v1/traces", false}, {"DELETE", "/v1/traces", false},
	} {
		t.Run(tc.method, func(t *testing.T) {
			table := strictTable(t, false)
			table.ControlRoutes = []envoy.ControlRoute{{Method: tc.method, Path: tc.path, UpstreamCluster: "upstream"}}
			client := captureCF{requests: make(chan cf.Request, 2)}
			cb := callbacks{result: make(chan int, 2)}
			f := envoy.NewHTTPFilter(envoy.Config{Routes: table, Mediation: mediation.Service{CF: client, Store: new(store), FailurePosture: mediation.FailOpen}}, cb)
			defer f.OnDestroy()
			got := f.DecodeHeaders(headers{":method": tc.method, ":path": tc.path}, false)
			if tc.allowed {
				if got != envoy.Continue {
					t.Fatalf("explicit POST capability rejected body: %v", got)
				}
				if got = f.DecodeData([]byte("telemetry body"), true); got != envoy.Continue {
					t.Fatalf("POST control body buffered: %v", got)
				}
			} else {
				if got != envoy.Running {
					t.Fatalf("body-bearing %s control escaped: %v", tc.method, got)
				}
				if code := <-cb.result; code != 403 {
					t.Fatalf("status=%d", code)
				}
			}
			if len(client.requests) != 0 {
				t.Fatal("operational control reached CF")
			}
		})
	}
}
