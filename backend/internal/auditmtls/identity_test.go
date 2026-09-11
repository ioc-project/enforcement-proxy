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

func TestAuthorizeAppendAuditRecordAcceptsConfiguredWorkloadIdentity(t *testing.T) {
	identity := "spiffe://ioc-proxy/sidecar/envoy"
	ctx := peer.NewContext(context.Background(), &peer.Peer{AuthInfo: tlsInfoWithURIs(t, identity)})

	if err := AuthorizeAppendAuditRecord(ctx, []string{identity}); err != nil {
		t.Fatalf("AuthorizeAppendAuditRecord = %v", err)
	}
}

func TestAppendAuditRecordInterceptorInvokesHandlerOnlyForAuthorizedCertificate(t *testing.T) {
	identity := "spiffe://ioc-proxy/sidecar/envoy"
	interceptor := AppendAuditRecordInterceptor([]string{identity})
	ctx := peer.NewContext(context.Background(), &peer.Peer{AuthInfo: tlsInfoWithURIs(t, identity)})
	called := false
	_, err := interceptor(ctx, nil, &grpc.UnaryServerInfo{FullMethod: AppendAuditRecordMethod}, func(context.Context, any) (any, error) {
		called = true
		return "appended", nil
	})
	if err != nil || !called {
		t.Fatalf("interceptor err=%v called=%t", err, called)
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
