// Package auditmtls configures and authorizes the private audit journal mTLS boundary.
package auditmtls

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

const AppendAuditRecordMethod = "/ioc.proxy.v1.AuditService/AppendAuditRecord"

// AppendAuditRecordInterceptor applies workload authorization only to the
// write RPC; controller read methods retain their separately configured access
// policy at the network boundary.
func AppendAuditRecordInterceptor(allowedIdentities []string) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, request any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if info.FullMethod == AppendAuditRecordMethod {
			if err := AuthorizeAppendAuditRecord(ctx, allowedIdentities); err != nil {
				return nil, err
			}
		}
		return handler(ctx, request)
	}
}

// AuthorizeAppendAuditRecord permits only a verified mTLS client whose leaf
// certificate contains an allowed workload URI SAN. Transport validation is
// performed by the gRPC TLS listener; this check is the controller's method
// authorization policy.
func AuthorizeAppendAuditRecord(ctx context.Context, allowedIdentities []string) error {
	p, ok := peer.FromContext(ctx)
	if !ok {
		return status.Error(codes.Unauthenticated, "client certificate is required")
	}
	tlsInfo, ok := p.AuthInfo.(credentials.TLSInfo)
	if !ok || len(tlsInfo.State.PeerCertificates) == 0 {
		return status.Error(codes.Unauthenticated, "client certificate is required")
	}
	allowed := make(map[string]struct{}, len(allowedIdentities))
	for _, identity := range allowedIdentities {
		if identity = strings.TrimSpace(identity); identity != "" {
			allowed[identity] = struct{}{}
		}
	}
	if len(allowed) == 0 {
		return status.Error(codes.PermissionDenied, "no audit writer identities are authorized")
	}
	for _, uri := range tlsInfo.State.PeerCertificates[0].URIs {
		if _, ok := allowed[uri.String()]; ok {
			return nil
		}
	}
	return status.Error(codes.PermissionDenied, "workload identity is not authorized to append audit records")
}

// ClientCredentials loads the journal client's client certificate and trust
// bundle. The caller must provide all paths; plaintext is only available via
// the explicitly named local-development flag in its configuration.
func ClientCredentials(caFile, certFile, keyFile, serverName string) (credentials.TransportCredentials, error) {
	config, err := clientTLSConfig(caFile, certFile, keyFile, serverName)
	if err != nil {
		return nil, err
	}
	return credentials.NewTLS(config), nil
}

// ServerCredentials loads a server certificate and requires clients chained to
// the configured CA. Authorization remains a separate AppendAuditRecord check.
func ServerCredentials(caFile, certFile, keyFile string) (credentials.TransportCredentials, error) {
	config, err := serverTLSConfig(caFile, certFile, keyFile)
	if err != nil {
		return nil, err
	}
	return credentials.NewTLS(config), nil
}

func clientTLSConfig(caFile, certFile, keyFile, serverName string) (*tls.Config, error) {
	pool, certificate, err := loadMaterial(caFile, certFile, keyFile)
	if err != nil {
		return nil, err
	}
	return &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: pool, Certificates: []tls.Certificate{certificate}, ServerName: serverName}, nil
}

func serverTLSConfig(caFile, certFile, keyFile string) (*tls.Config, error) {
	pool, certificate, err := loadMaterial(caFile, certFile, keyFile)
	if err != nil {
		return nil, err
	}
	return &tls.Config{MinVersion: tls.VersionTLS13, ClientCAs: pool, Certificates: []tls.Certificate{certificate}, ClientAuth: tls.RequireAndVerifyClientCert}, nil
}

func loadMaterial(caFile, certFile, keyFile string) (*x509.CertPool, tls.Certificate, error) {
	if strings.TrimSpace(caFile) == "" || strings.TrimSpace(certFile) == "" || strings.TrimSpace(keyFile) == "" {
		return nil, tls.Certificate{}, errors.New("audit mTLS: CA, certificate, and key files are required")
	}
	caPEM, err := os.ReadFile(caFile)
	if err != nil {
		return nil, tls.Certificate{}, fmt.Errorf("audit mTLS: read CA file: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, tls.Certificate{}, errors.New("audit mTLS: CA file contains no certificates")
	}
	certificate, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, tls.Certificate{}, fmt.Errorf("audit mTLS: load certificate: %w", err)
	}
	return pool, certificate, nil
}
