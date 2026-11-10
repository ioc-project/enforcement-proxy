// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package host_test

import (
	"errors"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/cmd/ioc-sidecar-core/internal/host"
	"testing"

	envoyapi "github.com/envoyproxy/envoy/contrib/golang/common/go/api"
)

type peerTestSSL struct {
	envoyapi.SslConnection
	presented, validated bool
}

func (s peerTestSSL) PeerCertificatePresented() bool  { return s.presented }
func (s peerTestSSL) PeerCertificateValidated() bool  { return s.validated }
func (s peerTestSSL) UriSanPeerCertificate() []string { return []string{"spiffe://test/source"} }

type peerTestStream struct {
	envoyapi.StreamInfo
	ssl     envoyapi.SslConnection
	cluster string
}

func (s *peerTestStream) DownstreamSslConnection() envoyapi.SslConnection { return s.ssl }
func (s *peerTestStream) UpstreamClusterName() (string, bool)             { return s.cluster, s.cluster != "" }

type peerTestCallbacks struct{ info peerTestStream }

func (c *peerTestCallbacks) RefreshRouteCache()              { c.info.cluster = "resolved" }
func (c *peerTestCallbacks) StreamInfo() envoyapi.StreamInfo { return &c.info }

func TestPeerInfoUsesValidatedTLSAndResolvedCluster(t *testing.T) {
	for _, tc := range []struct {
		ssl           envoyapi.SslConnection
		authenticated bool
	}{
		{nil, false}, {peerTestSSL{presented: true}, false},
		{peerTestSSL{validated: true}, false}, {peerTestSSL{presented: true, validated: true}, true},
	} {
		cb := &peerTestCallbacks{info: peerTestStream{ssl: tc.ssl, cluster: "resolved"}}
		got := host.ReadPeerInfo(cb)
		if got.CertificateValidated != tc.authenticated || got.UpstreamCluster != "resolved" {
			t.Fatalf("peer=%+v", got)
		}
		if tc.authenticated && (len(got.URISANs) != 1 || got.URISANs[0] != "spiffe://test/source") {
			t.Fatalf("SANs=%v", got.URISANs)
		}
	}
}

type destroyedPeerSSL struct{ envoyapi.SslConnection }

func (destroyedPeerSSL) PeerCertificatePresented() bool  { return true }
func (destroyedPeerSSL) PeerCertificateValidated() bool  { return true }
func (destroyedPeerSSL) UriSanPeerCertificate() []string { panic("golang filter has been destroyed") }

func TestPeerReadPanicDiscardsPartialIdentityAndDoesNotRefreshRoute(t *testing.T) {
	cb := &peerTestCallbacks{info: peerTestStream{ssl: destroyedPeerSSL{}, cluster: "upstream"}}
	peer := host.ReadPeerInfo(cb)
	if peer.UpstreamCluster != "" || peer.CertificateValidated || len(peer.URISANs) != 0 {
		t.Fatalf("partial identity survived native destruction: %+v", peer)
	}
	// host.ReadPeerInfo must never enqueue asynchronous route mutation.
	if cb.info.cluster != "upstream" {
		t.Fatal("peer read refreshed route asynchronously")
	}
}

type lifecycleClient struct{ closed int }

func (c *lifecycleClient) Close() error { c.closed++; return nil }

func TestConfigResourcesCloseClosesCFAndDeliveryOnce(t *testing.T) {
	client := &lifecycleClient{}
	delivery := &lifecycleClient{}
	resources := &host.Resources{Client: client, AuditDelivery: delivery}

	if err := resources.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if err := resources.Close(); err != nil {
		t.Fatalf("second Close() error = %v", err)
	}

	if client.closed != 1 || delivery.closed != 1 {
		t.Fatalf("client=%d delivery=%d, want 1, 1", client.closed, delivery.closed)
	}
}

func TestConfigResourcesCloseReturnsBothErrors(t *testing.T) {
	clientError := errors.New("client close")
	deliveryError := errors.New("delivery close")
	resources := &host.Resources{Client: errorCloser{clientError}, AuditDelivery: errorCloser{deliveryError}}

	err := resources.Close()
	if !errors.Is(err, clientError) || !errors.Is(err, deliveryError) {
		t.Fatalf("Close() error = %v, want both close errors", err)
	}
}

func TestConfigResourcesDisablesDeliveryMetricsBeforeClosingDelivery(t *testing.T) {
	metrics := &recordingDeliveryMetrics{}
	gate := host.NewDeliveryMetricsGate(metrics)
	resources := &host.Resources{
		BeforeClose: gate.Disable,
		AuditDelivery: closerFunc(func() error {
			gate.QueueDepth(0)
			return nil
		}),
	}

	if err := resources.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if metrics.queueDepthCalls != 0 {
		t.Fatalf("QueueDepth calls = %d, want 0 after metric gate is disabled", metrics.queueDepthCalls)
	}
}

func TestDeliveryMetricsGateReportsMetricsUntilDisabled(t *testing.T) {
	metrics := &recordingDeliveryMetrics{}
	gate := host.NewDeliveryMetricsGate(metrics)
	gate.Dropped(2)
	gate.DeliveryFailure()
	gate.QueueDepth(3)
	gate.QueueCapacity(256)
	gate.Disable()
	gate.Dropped(4)
	gate.DeliveryFailure()
	gate.QueueDepth(5)
	gate.QueueCapacity(512)

	if metrics.dropped != 2 || metrics.deliveryFailures != 1 || metrics.queueDepthCalls != 1 || metrics.queueDepth != 3 || metrics.queueCapacityCalls != 1 || metrics.queueCapacity != 256 {
		t.Fatalf("metrics = %#v", metrics)
	}
}

type recordingDeliveryMetrics struct {
	dropped            int64
	deliveryFailures   int
	queueDepth         int64
	queueDepthCalls    int
	queueCapacity      int64
	queueCapacityCalls int
}

func (m *recordingDeliveryMetrics) Dropped(n int64)  { m.dropped += n }
func (m *recordingDeliveryMetrics) DeliveryFailure() { m.deliveryFailures++ }
func (m *recordingDeliveryMetrics) QueueDepth(n int64) {
	m.queueDepth, m.queueDepthCalls = n, m.queueDepthCalls+1
}
func (m *recordingDeliveryMetrics) QueueCapacity(n int64) {
	m.queueCapacity, m.queueCapacityCalls = n, m.queueCapacityCalls+1
}

type closerFunc func() error

func (f closerFunc) Close() error { return f() }

type errorCloser struct{ err error }

func (c errorCloser) Close() error { return c.err }

type originMetadata struct {
	envoyapi.DynamicMetadata
	value map[string]interface{}
}

func (m originMetadata) Get(namespace string) map[string]interface{} {
	if namespace != "ioc.local_origin" {
		panic("wrong namespace")
	}
	return m.value
}
func TestPhysicalOriginRequiresNativeMetadata(t *testing.T) {
	for _, tc := range []struct {
		value map[string]interface{}
		want  string
	}{{nil, ""}, {map[string]interface{}{"direct_remote": "10.0.0.2:123"}, "10.0.0.2:123"}, {map[string]interface{}{"direct_remote": 123}, ""}} {
		if got := host.PhysicalOrigin(originMetadata{value: tc.value}); got != tc.want {
			t.Fatalf("got %q", got)
		}
	}
}
