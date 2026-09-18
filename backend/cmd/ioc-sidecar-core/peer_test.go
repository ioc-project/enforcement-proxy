package main

import (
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
		got := readPeerInfo(cb)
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
	peer := readPeerInfo(cb)
	if peer.UpstreamCluster != "" || peer.CertificateValidated || len(peer.URISANs) != 0 {
		t.Fatalf("partial identity survived native destruction: %+v", peer)
	}
	// readPeerInfo must never enqueue asynchronous route mutation.
	if cb.info.cluster != "upstream" {
		t.Fatal("peer read refreshed route asynchronously")
	}
}
