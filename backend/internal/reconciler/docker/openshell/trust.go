// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package openshell

import (
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/artifactfs"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
)

func Trust(o planmodel.OpenShellOptions) (planmodel.OpenShellOptions, error) {
	paths := []string{o.PublicKeyFile, filepath.Join(o.TLSDirectory, "tls.crt"), filepath.Join(o.TLSDirectory, "tls.key"), filepath.Join(o.TLSDirectory, "ca.crt"), filepath.Join(o.ConfigDirectory, "openshell", "gateways", o.Gateway, "mtls", "tls.crt"), filepath.Join(o.ConfigDirectory, "openshell", "gateways", o.Gateway, "mtls", "tls.key"), filepath.Join(o.ConfigDirectory, "openshell", "gateways", o.Gateway, "mtls", "ca.crt")}
	digests := map[string]string{}
	for _, path := range paths {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
			return o, errors.New("OpenShell installation trust unavailable or unsafe")
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return o, errors.New("OpenShell installation trust unavailable")
		}
		digests[path] = artifactfs.Digest(raw)
		if filepath.Base(path) == "tls.crt" {
			block, _ := pem.Decode(raw)
			if block == nil {
				return o, errors.New("OpenShell installation certificate invalid")
			}
			cert, err := x509.ParseCertificate(block.Bytes)
			if err != nil || time.Now().Before(cert.NotBefore) || !time.Now().Before(cert.NotAfter) {
				return o, errors.New("OpenShell installation certificate not valid")
			}
			if o.ExpiresAt.IsZero() || cert.NotAfter.Before(o.ExpiresAt) {
				o.ExpiresAt = cert.NotAfter
			}
		}
	}
	raw, _ := json.Marshal(digests)
	o.TrustDigest = artifactfs.Digest(raw)
	return o, nil
}

// Upstream canonical serialization adds default fields. Compare generated
// values recursively, while forbidding additional network grants/stages/rules.
func PolicyMatches(expected, actual []byte) bool {
	var want, got map[string]any
	if Decode(expected, &want) != nil || Decode(actual, &got) != nil {
		return false
	}
	var matches func(any, any) bool
	matches = func(a, b any) bool {
		switch x := a.(type) {
		case map[string]any:
			if b == nil && len(x) == 0 {
				return true
			}
			y, ok := b.(map[string]any)
			if !ok {
				return false
			}
			for key, extra := range y {
				if _, exists := x[key]; exists {
					continue
				}
				switch value := extra.(type) {
				case nil:
				case string:
					if value != "" {
						return false
					}
				case bool:
					if value {
						return false
					}
				case float64:
					if value != 0 {
						return false
					}
				case []any:
					if len(value) != 0 {
						return false
					}
				case map[string]any:
					if len(value) != 0 {
						return false
					}
				default:
					return false
				}
			}
			for key, value := range x {
				if !matches(value, y[key]) {
					return false
				}
				if (key == "network_policies" || key == "network_middlewares") && len(value.(map[string]any)) > 0 {
					m, ok := y[key].(map[string]any)
					if !ok || len(m) != len(value.(map[string]any)) {
						return false
					}
				}
			}
			return true
		case []any:
			y, ok := b.([]any)
			if !ok || len(x) != len(y) {
				return false
			}
			for i := range x {
				if !matches(x[i], y[i]) {
					return false
				}
			}
			return true
		default:
			return reflect.DeepEqual(a, b)
		}
	}
	return matches(want, got)
}
