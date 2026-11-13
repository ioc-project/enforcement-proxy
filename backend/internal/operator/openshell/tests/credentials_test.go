// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package openshell_test

import (
	"testing"
	"time"

	nativeopenshell "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell"
)

func TestTrustValidatesTLSIdentityAndSigningKeyPairs(t *testing.T) {
	data, err := nativeopenshell.NewTrust("binding", "team")
	if err != nil {
		t.Fatal(err)
	}
	if expiry, err := nativeopenshell.ValidateTrust(data, "binding", "team"); err != nil || !expiry.After(time.Now().Add(24*time.Hour)) {
		t.Fatalf("generated trust invalid: %v", err)
	}
	if _, err = nativeopenshell.ValidateTrust(data, "other-binding", "team"); err == nil {
		t.Fatal("TLS trust accepted for another gateway identity")
	}
	for _, field := range []string{"client.key", "signing.pem", "public.pem", "kid", "credential-kek", "ca.crt"} {
		bad := map[string][]byte{}
		for key, value := range data {
			bad[key] = value
		}
		bad[field] = []byte("corrupt")
		if field == "client.key" {
			bad[field] = data["middleware.key"]
		}
		if _, err = nativeopenshell.ValidateTrust(bad, "binding", "team"); err == nil {
			t.Fatalf("corrupt %s accepted", field)
		}
	}
}
