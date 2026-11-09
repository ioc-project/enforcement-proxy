// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package auditmtls

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net/url"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

func TestServerConfigRequiresMTLSAndAuthorizedWorkloadByDefault(t *testing.T) {
	env := map[string]string{}
	getenv := func(key string) string { return env[key] }
	if _, err := ServerConfigFromEnv(getenv); err == nil {
		t.Fatal("expected missing mTLS configuration to fail")
	}
	env["BFF_GRPC_ALLOW_INSECURE_LOCAL"] = "true"
	config, err := ServerConfigFromEnv(getenv)
	if err != nil || !config.AllowInsecureLocal {
		t.Fatalf("config=%#v err=%v", config, err)
	}
}

func TestAuthorizeAppendAuditRecordAcceptsConfiguredWorkloadIdentity(t *testing.T) {
	identity := "spiffe://ioc-proxy/sidecar/envoy"
	ctx := peer.NewContext(context.Background(), &peer.Peer{AuthInfo: tlsInfoWithURIs(t, identity)})

	if err := AuthorizeAppendAuditRecord(ctx, []string{identity}); err != nil {
		t.Fatalf("AuthorizeAppendAuditRecord = %v", err)
	}
}

func TestAuditServiceInterceptorInvokesHandlerOnlyForAuthorizedCertificate(t *testing.T) {
	identity := "spiffe://ioc-proxy/sidecar/envoy"
	interceptor := AuditServiceInterceptor([]string{identity})
	ctx := peer.NewContext(context.Background(), &peer.Peer{AuthInfo: tlsInfoWithURIs(t, identity)})
	called := false
	_, err := interceptor(ctx, nil, &grpc.UnaryServerInfo{FullMethod: AppendAuditRecordFullMethod}, func(context.Context, any) (any, error) {
		called = true
		return "appended", nil
	})
	if err != nil || !called {
		t.Fatalf("interceptor err=%v called=%t", err, called)
	}
}

func TestAuditServiceInterceptorAllowsReadMethodsWithoutWriterIdentity(t *testing.T) {
	interceptor := AuditServiceInterceptor([]string{"spiffe://ioc-proxy/sidecar/envoy"})
	ctx := peer.NewContext(context.Background(), &peer.Peer{AuthInfo: tlsInfoWithURIs(t, "spiffe://ioc-proxy/sidecar/untrusted")})
	called := false
	_, err := interceptor(ctx, nil, &grpc.UnaryServerInfo{FullMethod: "/ioc.proxy.v1.AuditService/ListAuditRecords"}, func(context.Context, any) (any, error) {
		called = true
		return nil, nil
	})
	if err != nil || !called {
		t.Fatalf("err=%v called=%t, want read method to bypass writer authorization", err, called)
	}
}

func TestAuthorizeAppendAuditRecordAcceptsCaseDifferentSPIFFEHost(t *testing.T) {
	ctx := peer.NewContext(context.Background(), &peer.Peer{AuthInfo: tlsInfoWithURIs(t, "spiffe://IOC-PROXY/sidecar/envoy")})
	err := AuthorizeAppendAuditRecord(ctx, []string{"spiffe://ioc-proxy/sidecar/envoy"})
	if err != nil {
		t.Fatalf("AuthorizeAppendAuditRecord = %v, want nil (URI host is case-insensitive per RFC 3986)", err)
	}
}

func TestAuthorizeAppendAuditRecordRejectsCaseDifferentSPIFFEPath(t *testing.T) {
	ctx := peer.NewContext(context.Background(), &peer.Peer{AuthInfo: tlsInfoWithURIs(t, "spiffe://ioc-proxy/sidecar/ENVOY")})
	err := AuthorizeAppendAuditRecord(ctx, []string{"spiffe://ioc-proxy/sidecar/envoy"})
	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("code = %s, want %s (URI path is case-sensitive per RFC 3986)", status.Code(err), codes.PermissionDenied)
	}
}

func TestAuthorizeAppendAuditRecordRejectsUnauthorizedWorkloadIdentity(t *testing.T) {
	ctx := peer.NewContext(context.Background(), &peer.Peer{AuthInfo: tlsInfoWithURIs(t, "spiffe://ioc-proxy/sidecar/untrusted")})

	err := AuthorizeAppendAuditRecord(ctx, []string{"spiffe://ioc-proxy/sidecar/envoy"})
	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("code = %s, want %s", status.Code(err), codes.PermissionDenied)
	}
}

func TestAuthorizeAppendAuditRecordRejectsMissingClientCertificate(t *testing.T) {
	err := AuthorizeAppendAuditRecord(context.Background(), []string{"spiffe://ioc-proxy/sidecar/envoy"})
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("code = %s, want %s", status.Code(err), codes.Unauthenticated)
	}
}

func tlsInfoWithURIs(t *testing.T, rawURIs ...string) credentials.TLSInfo {
	t.Helper()
	uris := make([]*url.URL, 0, len(rawURIs))
	for _, raw := range rawURIs {
		uri, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		uris = append(uris, uri)
	}
	return credentials.TLSInfo{State: tls.ConnectionState{PeerCertificates: []*x509.Certificate{{URIs: uris}}}}
}
