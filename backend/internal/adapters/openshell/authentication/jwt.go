// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package authentication

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"strings"
	"time"

	"google.golang.org/grpc/metadata"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell/configuration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/protocolcontext"
)

type Authenticator struct {
	key              ed25519.PublicKey
	issuer, audience string
	now              func() time.Time
}

func New(raw []byte, gateway, audience string) (*Authenticator, error) {
	block, rest := pem.Decode(raw)
	if block == nil || block.Type != "PUBLIC KEY" || len(strings.TrimSpace(string(rest))) != 0 {
		return nil, errors.New("gateway Ed25519 public key required")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	key, ok := parsed.(ed25519.PublicKey)
	if err != nil || !ok {
		return nil, errors.New("gateway Ed25519 public key required")
	}
	return &Authenticator{key: key, issuer: "openshell-gateway:" + gateway, audience: audience, now: time.Now}, nil
}

func (a *Authenticator) Verify(ctx context.Context, sandbox string) error {
	md, _ := metadata.FromIncomingContext(ctx)
	values := md.Get("authorization")
	if len(values) != 1 || !strings.HasPrefix(values[0], "Bearer ") || len(values[0]) > 16384 {
		return errors.New("invalid extension credential")
	}
	parts := strings.Split(strings.TrimPrefix(values[0], "Bearer "), ".")
	if len(parts) != 3 {
		return errors.New("invalid extension credential")
	}
	decode := func(value string) (map[string]json.RawMessage, error) {
		raw, err := base64.RawURLEncoding.DecodeString(value)
		if err != nil {
			return nil, err
		}
		return protocolcontext.Object(raw)
	}
	header, err := decode(parts[0])
	read := func(m map[string]json.RawMessage, key string) string {
		var value string
		_ = json.Unmarshal(m[key], &value)
		return value
	}
	if err != nil || read(header, "alg") != "EdDSA" || read(header, "typ") != "openshell-ext+jwt" || read(header, "kid") == "" {
		return errors.New("invalid extension credential")
	}
	if _, present := header["crit"]; present {
		return errors.New("unsupported extension credential headers")
	}
	if _, present := header["b64"]; present {
		return errors.New("unsupported extension credential headers")
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !ed25519.Verify(a.key, []byte(parts[0]+"."+parts[1]), signature) {
		return errors.New("invalid extension credential")
	}
	claims, err := decode(parts[1])
	var exp, issued int64
	if err != nil || string(claims["iat"]) == "null" || json.Unmarshal(claims["iat"], &issued) != nil || issued <= 0 || json.Unmarshal(claims["exp"], &exp) != nil || exp <= issued || exp-issued > 3600 || exp <= a.now().Unix() || read(claims, "jti") == "" || read(claims, "iss") != a.issuer || read(claims, "aud") != a.audience {
		return errors.New("invalid extension credential")
	}
	if value, exists := claims["nbf"]; exists {
		var nbf int64
		if json.Unmarshal(value, &nbf) != nil || nbf > a.now().Unix() {
			return errors.New("invalid extension credential")
		}
	}
	kind := read(claims, "caller_kind")
	boundSandbox := read(claims, "sandbox_id")
	if (kind == "gateway" && (read(claims, "sub") != a.issuer || boundSandbox != "")) || (kind == "supervisor" && (!configuration.BoundedID(boundSandbox) || read(claims, "sub") != "spiffe://openshell/sandbox/"+boundSandbox)) {
		return errors.New("invalid extension credential")
	}
	if sandbox == "" {
		if kind != "gateway" && kind != "supervisor" {
			return errors.New("invalid extension credential")
		}
	} else if kind != "supervisor" || read(claims, "sandbox_id") != sandbox {
		return errors.New("invalid extension credential")
	}
	return nil
}
