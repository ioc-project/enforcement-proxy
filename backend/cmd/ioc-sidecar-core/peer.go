package main

import (
	"log/slog"

	envoyapi "github.com/envoyproxy/envoy/contrib/golang/common/go/api"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/envoy"
)

type peerCallbacks interface {
	StreamInfo() envoyapi.StreamInfo
}

// Read only: route resolution must happen synchronously in DecodeHeaders.
// Envoy's RefreshRouteCache posts asynchronously from a Go worker goroutine.
// Native destruction can precede Go OnDestroy, so no Go mutex can make these
// reads immune to Envoy API panics. Never return partially read identity data.
func readPeerInfo(callbacks peerCallbacks) (result envoy.PeerInfo) {
	defer func() {
		if cause := recover(); cause != nil {
			result = envoy.PeerInfo{}
			slog.Debug("Envoy peer state unavailable", "cause", cause)
		}
	}()
	info := callbacks.StreamInfo()
	cluster, _ := info.UpstreamClusterName()
	peer := envoy.PeerInfo{UpstreamCluster: cluster}
	if ssl := info.DownstreamSslConnection(); ssl != nil {
		peer.CertificateValidated = ssl.PeerCertificatePresented() && ssl.PeerCertificateValidated()
		peer.URISANs = ssl.UriSanPeerCertificate()
	}
	return peer
}
