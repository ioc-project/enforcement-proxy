//go:build slim

package agentbridge

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConnectionConfigUsesPlaintextOnlyWhenExplicit(t *testing.T) {
	insecure := connectionConfig("http://slim:46357", true)
	if insecure.Endpoint != "http://slim:46357" || !insecure.Tls.Insecure {
		t.Fatalf("insecure config=%+v", insecure)
	}
	secure := connectionConfig("http://slim:46357", false)
	if secure.Endpoint != "http://slim:46357" || secure.Tls.Insecure {
		t.Fatalf("secure config=%+v", secure)
	}
}

func TestSecretFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "secret")
	if _, err := readSecret(file); err == nil {
		t.Fatal("missing secret accepted")
	}
	for _, value := range []string{"", " \n", "short"} {
		if err := os.WriteFile(file, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readSecret(file); err == nil {
			t.Fatal("invalid secret accepted")
		}
	}
	want := "01234567890123456789012345678901"
	if err := os.WriteFile(file, []byte(want+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := readSecret(file)
	if err != nil || got != want {
		t.Fatalf("secret read failed: %v", err)
	}
}
