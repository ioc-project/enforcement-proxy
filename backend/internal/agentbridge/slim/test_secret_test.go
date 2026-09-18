//go:build slim

package slim

import (
	"crypto/rand"
	"encoding/hex"
	"testing"
)

// testSecret creates an ephemeral credential for native-SLIM tests. It must
// never be reused as a runtime credential or committed as a fixture value.
func testSecret(t *testing.T) string {
	t.Helper()
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		t.Fatalf("generate test secret: %v", err)
	}
	return hex.EncodeToString(bytes)
}
