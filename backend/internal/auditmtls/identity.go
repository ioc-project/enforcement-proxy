// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package auditmtls configures and authorizes the private audit journal mTLS boundary.
package auditmtls

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

// normalizeIdentity lowercases only the scheme and host of a URI identity,
// leaving the path case-sensitive per RFC 3986 §6.2.2.1.
func normalizeIdentity(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return strings.ToLower(raw)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	return u.String()
}

// AuditServiceInterceptor applies workload identity authorization only to
// AppendAuditRecord. The allowed map is built once at
// construction; scheme and host are normalized to lowercase (case-insensitive
// per RFC 3986 §6.2.2.1); the URI path remains case-sensitive.
func AuditServiceInterceptor(allowedIdentities []string) grpc.UnaryServerInterceptor {
	allowed := make(map[string]struct{}, len(allowedIdentities))
	for _, identity := range allowedIdentities {
		if identity = strings.TrimSpace(identity); identity != "" {
			allowed[normalizeIdentity(identity)] = struct{}{}
		}
	}
	return func(ctx context.Context, request any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if info.FullMethod == AppendAuditRecordFullMethod {
			if err := authorizeAuditService(ctx, allowed); err != nil {
				return nil, err
			}
		}
		return handler(ctx, request)
	}
}

// AuthorizeAppendAuditRecord authorizes the workload identity of a caller of
// the append RPC. Production code goes through AuditServiceInterceptor, which
// pre-computes the allowed set.
func AuthorizeAppendAuditRecord(ctx context.Context, allowedIdentities []string) error {
	allowed := make(map[string]struct{}, len(allowedIdentities))
	for _, identity := range allowedIdentities {
		if identity = strings.TrimSpace(identity); identity != "" {
			allowed[normalizeIdentity(identity)] = struct{}{}
		}
	}
	return authorizeAuditService(ctx, allowed)
}

func authorizeAuditService(ctx context.Context, allowed map[string]struct{}) error {
	p, ok := peer.FromContext(ctx)
	if !ok {
		return status.Error(codes.Unauthenticated, "client certificate is required")
	}
	tlsInfo, ok := p.AuthInfo.(credentials.TLSInfo)
	if !ok || len(tlsInfo.State.PeerCertificates) == 0 {
		return status.Error(codes.Unauthenticated, "client certificate is required")
	}
	if len(allowed) == 0 {
		return status.Error(codes.PermissionDenied, "no audit writer identities are authorized")
	}
	for _, uri := range tlsInfo.State.PeerCertificates[0].URIs {
		if _, ok := allowed[normalizeIdentity(uri.String())]; ok {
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
// the configured CA. Authorization remains a separate AuditService check.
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
	return ServerTLSConfig(caFile, certFile, keyFile)
}

// ServerTLSConfig shares the journal's TLS requirements with private HTTPS adapters.
// Callers must additionally authorize the verified certificate's workload identity.
func ServerTLSConfig(caFile, certFile, keyFile string) (*tls.Config, error) {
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

// AppendAuditRecordFullMethod is retained so callers can reference the method
// name without importing the generated package.
const AppendAuditRecordFullMethod = api.AuditService_AppendAuditRecord_FullMethodName
